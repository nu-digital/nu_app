package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/expense"
	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 領収書（会計P5。docs/design/phase3-accounting.md §11.4・§17）。
// 原本はGoogle Driveに**そのまま**保存する（圧縮・変換なし）。VPSには恒久保存せず、受け取ったデータはメモリ上でDriveへ渡すだけ。
// **Driveへの保存に成功した場合にだけ「提出済み」にする**。失敗したら何も変えずに502（再試行できる）。
// 領収書は削除できない（差し替えは旧ファイルを残す）。閲覧は申請者本人と管理者だけで、APIがDriveから取得して中継する（Driveのリンクは渡さない）。

const maxReceiptBytes = 10 << 20 // 10MiB

// receiptType は先頭のバイト列（マジックバイト）で形式を判定する。送られたContent-Typeやファイル名は信用しない。
func receiptType(b []byte) (mime, ext string) {
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return "application/pdf", "pdf"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg", "jpg"
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png", "png"
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp", "webp"
	case len(b) >= 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "heic" || string(b[8:12]) == "heix" || string(b[8:12]) == "mif1" || string(b[8:12]) == "heif"):
		return "image/heic", "heic"
	}
	return "", ""
}

// cleanFileName は表示用のファイル名（制御文字・パス区切りを除き、100文字まで）。
func cleanFileName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsControl(r), r == '/', r == '\\':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if r := []rune(out); len(r) > 100 {
		out = string(r[:100])
	}
	return out
}

type receiptView struct {
	ID           string     `json:"id"`
	Seq          int32      `json:"seq"`
	OriginalName string     `json:"originalName"`
	Mime         string     `json:"mime"`
	SizeBytes    int64      `json:"sizeBytes"`
	Status       string     `json:"status"`
	UploadedAt   time.Time  `json:"uploadedAt"`
	DecidedAt    *time.Time `json:"decidedAt"`
	Note         string     `json:"note"`
}

func toReceiptView(r store.ExpenseReceipt) receiptView {
	return receiptView{ID: r.ID.String(), Seq: r.Seq, OriginalName: r.OriginalName, Mime: r.Mime, SizeBytes: r.SizeBytes, Status: r.Status, UploadedAt: r.UploadedAt.Time, DecidedAt: tsPtr(r.DecidedAt), Note: r.Note}
}

func (s *server) driveOrFail(w http.ResponseWriter, r *http.Request) (gdrive.Store, bool) {
	if s.Drive == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "GOOGLE_NOT_CONFIGURED", "領収書の保存先（Google Drive）がまだ設定されていません。管理者に連絡してください")
		return nil, false
	}
	return s.Drive, true
}

func (s *server) driveFailed(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("Google Driveの操作に失敗しました", "requestId", httpx.RequestID(r.Context()), "revoked", errors.Is(err, gdrive.ErrAuthRevoked)) // 本文・トークンは出さない
	msg := "Google Driveに保存できませんでした。時間をおいて、もう一度お試しください（内容は保存されていません）"
	if errors.Is(err, gdrive.ErrAuthRevoked) {
		msg = "Googleとの連携が失効しています。管理者に再認可を依頼してください（内容は保存されていません）"
	}
	httpx.Error(w, r, http.StatusBadGateway, "DRIVE_FAILED", msg)
}

// loadRequestFor は {id} の申請を読み、操作者との関係でauthorizeする。存在しない・見えない場合は404。
func (s *server) authorizeRequest(w http.ResponseWriter, r *http.Request, action string, id pgtype.UUID, q *store.Queries) (store.ExpenseRequest, authCtx, bool) {
	row, err := q.GetExpenseRequest(r.Context(), id)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.internal(w, r)
		return row, authCtx{}, false
	}
	a0, _ := authFrom(r.Context())
	a, ok := s.authorize(w, r, action, authz.Resource{IsRequester: found && row.RequesterID == a0.Identity.UserID})
	if !ok {
		return row, a, false
	}
	if !found {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return row, a, false
	}
	return row, a, true
}

// uploadReceipt は POST /expense/requests/{id}/receipts（multipart: file、任意で replaces=<領収書ID>）。
func (s *server) uploadReceipt(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q0 := store.New(s.Pool)
	req, a, ok := s.authorizeRequest(w, r, "expense.receipts.upload", id, q0)
	if !ok {
		return
	}
	drive, ok := s.driveOrFail(w, r)
	if !ok {
		return
	}
	switch expense.Status(req.Status) {
	case expense.Purchased, expense.ReceiptSubmitted, expense.ReceiptVerified:
	default:
		httpx.Error(w, r, http.StatusConflict, "INVALID_STATE", "購入報告の後に領収書を提出できます")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReceiptBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "ファイルが大きすぎます（10MiBまで）")
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, hdr, err := r.FormFile("file")
	if err != nil {
		s.writeTxErr(w, r, invalid("領収書のファイルを選んでください"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReceiptBytes+1))
	if err != nil || len(data) == 0 || int64(len(data)) > maxReceiptBytes {
		httpx.Error(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "ファイルが空か、大きすぎます（10MiBまで）")
		return
	}
	mime, ext := receiptType(data)
	if mime == "" {
		s.writeTxErr(w, r, invalid("PDF・JPEG・PNG・WebP・HEICのファイルだけ提出できます"))
		return
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	var replaces pgtype.UUID
	if v := r.FormValue("replaces"); v != "" {
		if replaces, err = parseOptUUID(v); err != nil {
			s.writeTxErr(w, r, err)
			return
		}
	}
	if n, err := q0.ActiveReceiptWithHash(r.Context(), store.ActiveReceiptWithHashParams{RequestID: id, Sha256: hash}); err != nil {
		s.internal(w, r)
		return
	} else if n > 0 {
		httpx.Error(w, r, http.StatusConflict, "DUPLICATE", "同じ内容の領収書が、すでに提出されています")
		return
	}

	// Driveへ保存（年度/月/カテゴリのフォルダ。ファイル名に氏名・商品名を入れない）。成功してから、DBに記録する
	year, _ := q0.GetFiscalYear(r.Context(), req.FiscalYearID)
	catName := "その他"
	if req.CategoryID.Valid {
		cats, _ := q0.ListExpenseCategories(r.Context())
		for _, c := range cats {
			if c.ID == req.CategoryID {
				catName = c.Name
			}
		}
	}
	when := time.Now().In(jstTZ())
	if req.PurchasedOn.Valid {
		when = req.PurchasedOn.Time
	}
	s.driveMu.Lock()
	var parent string
	var ferr error
	for _, name := range []string{year.Label, when.Format("2006-01"), catName} {
		if parent, ferr = drive.EnsureFolder(r.Context(), parent, name); ferr != nil {
			break
		}
	}
	s.driveMu.Unlock()
	if ferr != nil {
		s.driveFailed(w, r, ferr)
		return
	}
	var out store.ExpenseReceipt
	var fileID string
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if err != nil {
			return err
		}
		st := expense.Status(cur.Status)
		if st != expense.Purchased && st != expense.ReceiptSubmitted && st != expense.ReceiptVerified {
			return &errTx{http.StatusConflict, "INVALID_STATE", "購入報告の後に領収書を提出できます"}
		}
		seq, err := q.NextReceiptSeq(r.Context(), id)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("%s_%s_%d.%s", when.Format("2006-01-02"), requestNumber(cur.Seq), seq, ext)
		if fileID, err = drive.Upload(r.Context(), parent, name, mime, data); err != nil { // 成功しなければ提出済みにしない（ここで失敗すれば巻き戻る）
			return &driveErr{err}
		}
		out, err = q.InsertReceipt(r.Context(), store.InsertReceiptParams{RequestID: id, Seq: seq, DriveFileID: fileID, FileName: name, OriginalName: cleanFileName(hdr.Filename),
			Mime: mime, SizeBytes: int64(len(data)), Sha256: hash, UploadedBy: a.Identity.UserID})
		if err != nil {
			return err
		}
		kind := "submitted"
		if replaces.Valid {
			n, err := q.SupersedeReceipt(r.Context(), store.SupersedeReceiptParams{ID: replaces, RequestID: id, DecidedBy: a.Identity.UserID})
			if err != nil {
				return err
			}
			if n == 0 {
				return invalid("差し替え対象の領収書が見つかりません")
			}
			kind = "replaced"
		}
		row := cur
		if st != expense.ReceiptSubmitted { // 購入済み・確認済みからは、確認待ちに進める（差し替えは再確認が必要）
			if row, err = q.SetRequestStatusSimple(r.Context(), store.SetRequestStatusSimpleParams{ID: id, Status: string(expense.ReceiptSubmitted)}); err != nil {
				return err
			}
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "receipt_" + kind,
			FromStatus: pgtype.Text{String: cur.Status, Valid: true}, ToStatus: pgtype.Text{String: row.Status, Valid: true}, Diff: []byte(`{}`), Note: fmt.Sprintf("領収書%d（%s）", seq, mime)}); err != nil {
			return err
		}
		if err := sheetsync.Enqueue(r.Context(), tx, id.String(), row.Version); err != nil {
			return err
		}
		if err := s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.receipt_"+kind, map[string]any{"number": requestNumber(cur.Seq), "seq": seq}); err != nil {
			return err
		}
		return s.enqueueNotification(r.Context(), q, EventReceiptSubmitted, fmt.Sprintf("receipt:%s:%d", out.ID.String(), 1), NotificationPayload{ItemName: cur.Title, Number: requestNumber(cur.Seq), Kind: kind,
			Link: strings.TrimRight(s.Cfg.AppBaseURL, "/") + "/expense/requests/" + id.String(), Actor: s.displayName(r.Context(), q, a.Identity.UserID)})
	})
	if err != nil {
		var de *driveErr
		if errors.As(err, &de) {
			s.driveFailed(w, r, de.err)
			return
		}
		if fileID != "" {
			// DBに記録できなかったが、Driveにはファイルがある（孤立）。整合性チェックで検出できるよう、IDだけログに残す
			s.Log.Error("領収書をDriveに保存しましたが、記録に失敗しました", "driveFileId", fileID, "requestId", httpx.RequestID(r.Context()))
		}
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, toReceiptView(out))
}

type driveErr struct{ err error }

func (e *driveErr) Error() string { return "drive" }

func (s *server) listReceipts(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q := store.New(s.Pool)
	if _, _, ok := s.authorizeRequest(w, r, "expense.receipts.list", id, q); !ok {
		return
	}
	rows, err := q.ListReceipts(r.Context(), id)
	if err != nil {
		s.internal(w, r)
		return
	}
	items := make([]receiptView, 0, len(rows))
	for _, x := range rows {
		items = append(items, toReceiptView(x))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// receiptFile は GET /expense/receipts/{id}/file。申請者本人と管理者だけ。Driveから取得して中継する（Driveのリンクは渡さない）。
func (s *server) receiptFile(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q := store.New(s.Pool)
	rc, err := q.GetReceipt(r.Context(), id)
	found := err == nil
	var reqRow store.ExpenseRequest
	if found {
		reqRow, err = q.GetExpenseRequest(r.Context(), rc.RequestID)
		found = err == nil
	}
	a0, _ := authFrom(r.Context())
	if _, ok := s.authorize(w, r, "expense.receipts.file", authz.Resource{IsRequester: found && reqRow.RequesterID == a0.Identity.UserID}); !ok {
		return
	}
	if !found {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	drive, ok := s.driveOrFail(w, r)
	if !ok {
		return
	}
	data, err := drive.Download(r.Context(), rc.DriveFileID, maxReceiptBytes*2)
	if err != nil {
		s.driveFailed(w, r, err)
		return
	}
	w.Header().Set("Content-Type", rc.Mime)
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(rc.FileName, `"`, "")+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(data)
}

// decideReceipts は POST /expense/requests/{id}/receipts/decision（Admin）。自分の申請の領収書は確認できない（職務分掌）。
func (s *server) decideReceipts(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.receipts.decision", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	note, err := checkText(in.Note, "メモ", 0, 1000)
	if err == nil && in.Decision != "verified" && in.Decision != "rejected" {
		err = invalid("decisionはverifiedまたはrejectedです")
	}
	if err == nil && in.Decision == "rejected" && note == "" {
		err = invalid("差し戻しの理由（不備の内容）を入力してください")
	}
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.ExpenseRequest
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		to := expense.ReceiptVerified
		recStatus := "verified"
		if in.Decision == "rejected" {
			to, recStatus = expense.Purchased, "rejected"
		}
		actor := expense.Actor{IsRequester: cur.RequesterID == a.Identity.UserID, IsAdmin: true}
		if err := expense.CanTransition(expense.Status(cur.Status), to, actor); err != nil {
			status, code := http.StatusConflict, "INVALID_TRANSITION"
			if actor.IsRequester {
				status, code = http.StatusForbidden, "FORBIDDEN"
			}
			return &errTx{status, code, err.Error()}
		}
		recs, err := q.ListReceipts(r.Context(), id)
		if err != nil {
			return err
		}
		n := 0
		for _, rc := range recs {
			if rc.Status == "submitted" {
				if err := q.SetReceiptStatus(r.Context(), store.SetReceiptStatusParams{ID: rc.ID, Status: recStatus, DecidedBy: a.Identity.UserID, Note: note}); err != nil {
					return err
				}
				n++
			}
		}
		if n == 0 && cur.PaperReceipt.String != "received" {
			return &errTx{http.StatusConflict, "NO_RECEIPT", "確認待ちの領収書がありません"}
		}
		if n == 0 && recStatus == "rejected" {
			if err := q.RejectPaperReceipt(r.Context(), id); err != nil { // 紙の原本に不備: 再提出（申請者が改めて管理者へ渡す）を求める
				return err
			}
		}
		if out, err = q.SetRequestStatusSimple(r.Context(), store.SetRequestStatusSimpleParams{ID: id, Status: string(to)}); err != nil {
			return err
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "receipt_" + recStatus,
			FromStatus: pgtype.Text{String: cur.Status, Valid: true}, ToStatus: pgtype.Text{String: out.Status, Valid: true}, Diff: []byte(`{}`), Note: note}); err != nil {
			return err
		}
		if err := sheetsync.Enqueue(r.Context(), tx, id.String(), out.Version); err != nil {
			return err
		}
		if err := s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.receipt_"+recStatus, map[string]any{"number": requestNumber(cur.Seq), "count": n}); err != nil {
			return err
		}
		return s.enqueueNotification(r.Context(), q, EventReceiptDecided, fmt.Sprintf("receipt-decision:%s:v%d", id.String(), out.Version), NotificationPayload{ItemName: cur.Title, Number: requestNumber(cur.Seq), Outcome: recStatus,
			Link: strings.TrimRight(s.Cfg.AppBaseURL, "/") + "/expense/requests/" + id.String(), Actor: s.displayName(r.Context(), q, a.Identity.UserID)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: out.RequesterID == a.Identity.UserID, IsAdmin: true}))
}
