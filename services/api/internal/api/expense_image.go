package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/expense"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/mediaingest"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 購入申請の商品画像の保存。画像は**サーバーがSSRF対策つきで取得**し、既存の画像処理（検査・縮小・再エンコード）を通した**コピー**を保存する
// （画面が外部サイトへ直接接続しない・元のサイトが消えても残る）。**出典のページと利用条件の扱いを記録**し、申請者または管理者が後から差し替え・削除できる。

// setRequestImage は PUT /expense/requests/{id}/image `{sourceUrl, pageUrl?, note?}`。
func (s *server) setRequestImage(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q0 := store.New(s.Pool)
	req, a, ok := s.authorizeRequest(w, r, "expense.image.set", id, q0)
	if !ok {
		return
	}
	if s.Media == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "MEDIA_DISABLED", "画像の保存先が設定されていません")
		return
	}
	var in struct {
		SourceURL string `json:"sourceUrl"` // 画像の直接URL
		PageURL   string `json:"pageUrl"`   // 画像が載っているページ（出典。省略時は画像のURL）
		Note      string `json:"note"`      // 利用条件の扱いなど
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	note, err := checkText(in.Note, "メモ", 0, 500)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	page, err := checkURL(firstNonEmptyStr(in.PageURL, in.SourceURL))
	if err != nil || page == "" {
		s.writeTxErr(w, r, invalid("出典のURLが正しくありません"))
		return
	}
	if !s.productLim.allow(a.Identity.UserID.String()+"|img", time.Now()) {
		httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "画像の取得が多すぎます")
		return
	}
	if _, err := safefetch.CheckURL(in.SourceURL); err != nil {
		s.fetchErr(w, r, err)
		return
	}
	res, err := s.fetcher().Fetch(r.Context(), in.SourceURL, "image/jpeg", "image/png", "image/webp", "image/gif")
	if err != nil {
		s.fetchErr(w, r, err)
		return
	}
	var out store.ExpenseRequest
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if err != nil {
			return err
		}
		if cur.Status == string(expense.Cancelled) {
			return &errTx{http.StatusConflict, "INVALID_STATE", "取り消した申請には保存できません"}
		}
		m, err := mediaingest.Ingest(r.Context(), q, s.Media, res.Body, media.Inventory, a.Identity.UserID)
		if err != nil {
			return invalid("画像として読み込めませんでした（JPEG・PNG・WebP・GIFのみ）")
		}
		if out, err = q.SetRequestImage(r.Context(), store.SetRequestImageParams{ID: id, ImageMediaID: m.ID, ImageSourceUrl: pgtype.Text{String: page, Valid: true}, ImageNote: pgtype.Text{String: note, Valid: true}}); err != nil {
			_ = s.Media.Remove(m.StorageKey)
			return err
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "update", FromStatus: pgtype.Text{String: cur.Status, Valid: true},
			ToStatus: pgtype.Text{String: cur.Status, Valid: true}, Diff: []byte(`{}`), Note: "商品画像を保存（出典: " + trunc(page, 200) + "）"}); err != nil {
			return err
		}
		return nil
	})
	_ = req
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: out.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}))
}

// clearRequestImage は DELETE /expense/requests/{id}/image。画像の紐付けを外す（保存したファイルは、他に使われなければ運用の掃除で消える）。
func (s *server) clearRequestImage(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q0 := store.New(s.Pool)
	_, a, ok := s.authorizeRequest(w, r, "expense.image.clear", id, q0)
	if !ok {
		return
	}
	out, err := q0.SetRequestImage(r.Context(), store.SetRequestImageParams{ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: out.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}))
}

func firstNonEmptyStr(a ...string) string {
	for _, s := range a {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
