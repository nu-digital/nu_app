// Package sheetsync は、nu_appの支出申請を、既存の会計台帳（Google Sheetsの「支出管理」）へ片方向に反映する。
// 設計: docs/design/phase3-accounting.md §19。**正本はnu_appのDB**。シートの既存の列（A〜M）の構成・数式・入力規則・書式は変えない。
//   - 反映するのは承認以降の申請だけ（承認済み＝未購入、購入報告以降＝購入済、精算済み）。下書き・申請中・差し戻し・却下は反映しない。
//   - 行は右端の列N（申請ID）で探す（行の移動・並べ替えに強い）。無ければ表の末尾に追加（RAW・INSERT_ROWS）。
//   - **手編集との競合**: 最後に書いた内容のハッシュと、いまのシートの内容が違えば、**上書きせず**競合として止め、管理者に知らせる。
//   - 同じ申請を二重に追加しない（申請IDで探してから追加・追加後に記録・記録できなかった場合は次回に「引き取り」）。
//   - 失敗は指数バックオフで再試行（上限8回でdead）。履歴を`sheet_sync_log`に残す（内容は入れない）。
//   - 既定はオフ。`dry-run`は読み取りだけで、書き込まずに履歴へ「やるはずだった操作」を残す。
package sheetsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/gsheets"
)

type Mode string

const (
	ModeOff    Mode = "off"
	ModeDryRun Mode = "dry-run"
	ModeOn     Mode = "on"
)

// ParseMode は環境変数の値を読む（不明な値はoff。安全側）。
func ParseMode(s string) Mode {
	switch Mode(strings.TrimSpace(s)) {
	case ModeOn:
		return ModeOn
	case ModeDryRun:
		return ModeDryRun
	}
	return ModeOff
}

const maxAttempts = 8

// 台帳の列（A〜M）＋N（申請ID）。
const lastCol = "N"

// Syncer は同期の実行。
type Syncer struct {
	Pool          *pgxpool.Pool
	Sheet         gsheets.Sheet
	SpreadsheetID string
	Tab           string // 例: 支出管理
	Mode          Mode
	Now           func() time.Time
	Log           *slog.Logger
	// AppBaseURL は通知に入れるリンクの元（例: https://app.nu-digital.jp）。
	AppBaseURL string
}

// Row は台帳に書く1行（A〜M）と申請ID（N）。
type Row struct {
	Cells [13]string
	ID    string // 申請番号（E-00001）
}

// values は書き込む値。数値の列（F単価・G数量・H総額・K購入日）は数値として送る（文字列だとシートの集計式が数えない）。それ以外は文字列（RAW＝数式として解釈されない）。
func (r Row) values() []any {
	out := make([]any, 0, 14)
	for i, c := range r.Cells {
		if (i == 5 || i == 6 || i == 7 || i == 10) && c != "" {
			if f, err := strconv.ParseFloat(c, 64); err == nil {
				out = append(out, f)
				continue
			}
		}
		out = append(out, c)
	}
	return append(out, r.ID)
}

// serial はGoogleスプレッドシートの日付の通し番号（1899-12-30からの日数）。
func serial(t time.Time) string {
	return strconv.Itoa(int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)) / (24 * time.Hour)))
}

// Hash は行の内容のハッシュ（手編集の検出用）。申請IDも含む。
func (r Row) Hash() string {
	parts := make([]string, 0, 14)
	for _, v := range r.values() {
		parts = append(parts, fmt.Sprint(v))
	}
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(h[:])
}

type reqData struct {
	Seq                       int64
	Status, Title, Vendor     string
	Reason                    string
	Qty                       int32
	Unit, Planned             int64
	Actual                    *int64
	PurchasedOn               *time.Time
	Category, Buyer, Receipts string
	Paper                     string // 紙の領収書: ""・promised・received
	Legacy                    bool   // 既存の台帳から取り込んだ行（もともとシートにある。追記しない）
}

// Syncable は台帳に反映する状態か。
func Syncable(status string) bool {
	switch status {
	case "approved", "purchased", "receipt_submitted", "receipt_verified", "settled":
		return true
	}
	return false
}

// BuildRow は申請から台帳の行を作る。金額は整数（RAW。数式にしない）。購入済み以降は実額、承認済みは予定額。
func BuildRow(d reqData) Row {
	var r Row
	buy, settle := "未購入", "未精算"
	total := d.Planned
	if d.Status != "approved" {
		buy = "購入済"
		if d.Actual != nil {
			total = *d.Actual
		}
	}
	if d.Status == "settled" {
		settle = "精算済"
	}
	unit := d.Unit
	if d.Qty > 0 && d.Status != "approved" && d.Actual != nil && int64(d.Qty)*d.Unit != *d.Actual {
		unit = *d.Actual / int64(d.Qty) // 実額が予定と違うとき、単価×数量が総額と合うように（割り切れない場合は総額を優先して数量1）
		if unit*int64(d.Qty) != *d.Actual {
			unit = *d.Actual
			r.Cells[6] = "1"
		}
	}
	if d.Receipts == "" && d.Paper == "received" {
		d.Receipts = "紙（原本は管理者が受領）"
	}
	if d.Receipts == "" && d.Paper == "promised" {
		d.Receipts = "紙（提出予定・原本は未受領）" // 紙で出すと申告済みだが、まだ受け取っていない
	}
	date := ""
	if d.PurchasedOn != nil {
		date = serial(*d.PurchasedOn)
	}
	qty := fmt.Sprint(d.Qty)
	if r.Cells[6] != "" {
		qty = r.Cells[6]
	}
	r.Cells = [13]string{d.Title, sheetCategory(d.Category), d.Buyer, buy, settle, fmt.Sprint(unit), qty, fmt.Sprint(total), d.Reason, d.Receipts, date, d.Vendor, ""}
	r.ID = fmt.Sprintf("E-%05d", d.Seq)
	return r
}

// Enqueue は申請の最新の版をジョブにする（業務のトランザクションの中で呼ぶ。申請ごとに1件へ合体）。
func Enqueue(ctx context.Context, tx pgx.Tx, requestID string, version int32) error {
	_, err := tx.Exec(ctx, `INSERT INTO sheet_sync_jobs (request_id, version) VALUES ($1, $2)
	  ON CONFLICT (request_id) DO UPDATE SET version = EXCLUDED.version, status = 'pending', attempts = 0, next_attempt_at = now(), last_error = NULL, updated_at = now()
	  WHERE sheet_sync_jobs.status <> 'conflict' OR sheet_sync_jobs.version < EXCLUDED.version`, requestID, version)
	return err
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Run は一定間隔で RunOnce を呼ぶ。Mode が off なら何もしない。
func (s *Syncer) Run(ctx context.Context) {
	if s.Mode == ModeOff {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		for i := 0; i < 10; i++ { // 1回に最大10件（APIの利用制限への配慮）
			if ok := s.RunOnce(ctx); !ok {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Syncer) logf(ctx context.Context, tx pgx.Tx, id, action, detail string) {
	_, _ = tx.Exec(ctx, `INSERT INTO sheet_sync_log (request_id, mode, action, detail) VALUES ($1,$2,$3,$4)`, id, string(s.Mode), action, trunc(detail, 500))
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// RunOnce は、期限の来たジョブを1件処理する。処理したら true（続けて呼べる）。
func (s *Syncer) RunOnce(ctx context.Context) bool {
	if s.Mode == ModeOff {
		return false
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	var version int32
	var attempts int
	err = tx.QueryRow(ctx, `SELECT request_id::text, version, attempts FROM sheet_sync_jobs WHERE status = 'pending' AND next_attempt_at <= $1
	  ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED`, s.now()).Scan(&id, &version, &attempts)
	if err != nil {
		return false
	}
	res, perr := s.process(ctx, tx, id)
	switch {
	case perr == nil && res == "conflict":
		_, _ = tx.Exec(ctx, `UPDATE sheet_sync_jobs SET status='conflict', updated_at=now() WHERE request_id=$1`, id)
		_ = s.notifyAdmin(ctx, tx, id, "conflict")
	case perr == nil:
		_, _ = tx.Exec(ctx, `UPDATE sheet_sync_jobs SET status='done', last_error=NULL, updated_at=now() WHERE request_id=$1`, id)
	default:
		attempts++
		msg := perr.Error()
		if attempts >= maxAttempts {
			_, _ = tx.Exec(ctx, `UPDATE sheet_sync_jobs SET status='dead', attempts=$2, last_error=$3, updated_at=now() WHERE request_id=$1`, id, attempts, trunc(msg, 500))
			s.logf(ctx, tx, id, "error", "再試行の上限に達しました: "+msg)
			_ = s.notifyAdmin(ctx, tx, id, "failed")
		} else {
			wait := time.Duration(1<<uint(attempts)) * time.Minute // 2・4・8…分
			if errors.Is(perr, gsheets.ErrRateLimited) {
				wait = 2 * time.Minute
			}
			_, _ = tx.Exec(ctx, `UPDATE sheet_sync_jobs SET attempts=$2, next_attempt_at=$3, last_error=$4, updated_at=now() WHERE request_id=$1`, id, attempts, s.now().Add(wait), trunc(msg, 500))
			s.logf(ctx, tx, id, "error", msg)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false
	}
	return true
}

func (s *Syncer) load(ctx context.Context, tx pgx.Tx, id string) (reqData, int32, error) {
	var d reqData
	var version int32
	var actual *int64
	var on *time.Time
	err := tx.QueryRow(ctx, `SELECT r.seq, r.status, r.title, r.vendor, r.reason, r.quantity, r.unit_price_yen, r.planned_total_yen, r.actual_total_yen, r.purchased_on::timestamptz,
	    COALESCE(c.name, ''), COALESCE(p.display_name, r.legacy_buyer_name, ''), r.version, r.legacy_row_key IS NOT NULL, COALESCE(r.paper_receipt, ''),
	    COALESCE((SELECT string_agg('https://drive.google.com/file/d/' || x.drive_file_id || '/view', E'\n' ORDER BY x.seq) FROM expense_receipts x WHERE x.request_id = r.id AND x.status IN ('submitted','verified')), '')
	  FROM expense_requests r LEFT JOIN expense_categories c ON c.id = r.category_id LEFT JOIN profiles p ON p.user_id = r.requester_id WHERE r.id = $1`, id).Scan(
		&d.Seq, &d.Status, &d.Title, &d.Vendor, &d.Reason, &d.Qty, &d.Unit, &d.Planned, &actual, &on, &d.Category, &d.Buyer, &version, &d.Legacy, &d.Paper, &d.Receipts)
	d.Actual, d.PurchasedOn = actual, on
	return d, version, err
}

// process は1件を台帳へ反映する。戻り値: "done"・"skip"・"conflict"。
func (s *Syncer) process(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	d, version, err := s.load(ctx, tx, id)
	if err != nil {
		return "", errors.New("申請を読めません")
	}
	if d.Legacy {
		s.logf(ctx, tx, id, "skip", "既存の台帳から取り込んだ行のため、台帳には書きません")
		return "skip", nil
	}
	if !Syncable(d.Status) {
		s.logf(ctx, tx, id, "skip", "台帳に反映する状態ではありません（"+d.Status+"）")
		return "skip", nil
	}
	row := BuildRow(d)
	hash := row.Hash()
	var lastHash string
	var recorded bool
	if err := tx.QueryRow(ctx, `SELECT row_hash FROM sheet_rows WHERE request_id=$1 AND spreadsheet_id=$2`, id, s.SpreadsheetID).Scan(&lastHash); err == nil {
		recorded = true
	}
	if recorded && lastHash == hash {
		s.logf(ctx, tx, id, "skip", "変更なし")
		return "skip", nil
	}
	// 申請IDの列で行を探す（行の移動・並べ替えに対応）
	col, err := s.Sheet.Read(ctx, fmt.Sprintf("%s!%s1:%s", s.Tab, lastCol, lastCol))
	if err != nil {
		return "", err
	}
	rowNo := 0
	for i, c := range col {
		if len(c) > 0 && strings.TrimSpace(c[0]) == row.ID {
			if rowNo != 0 {
				s.logf(ctx, tx, id, "conflict", "申請IDが台帳に複数あります")
				return "conflict", nil
			}
			rowNo = i + 1
		}
	}
	write := func(action string, err error) error {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO sheet_rows (request_id, spreadsheet_id, row_hash, synced_version) VALUES ($1,$2,$3,$4)
			  ON CONFLICT (request_id) DO UPDATE SET spreadsheet_id=EXCLUDED.spreadsheet_id, row_hash=EXCLUDED.row_hash, synced_version=EXCLUDED.synced_version, synced_at=now()`, id, s.SpreadsheetID, hash, version)
		}
		if err == nil {
			s.logf(ctx, tx, id, action, "")
		}
		return err
	}
	switch {
	case rowNo == 0 && !recorded:
		if s.Mode == ModeDryRun {
			s.logf(ctx, tx, id, "append", "dry-run: 末尾に追加するはずでした")
			return "done", nil
		}
		_, err := s.Sheet.Append(ctx, fmt.Sprintf("%s!A:%s", s.Tab, lastCol), row.values())
		return "done", write("append", err)
	case rowNo == 0 && recorded:
		s.logf(ctx, tx, id, "conflict", "以前に書いた行が台帳に見つかりません（削除・申請IDの書き換え）")
		return "conflict", nil
	}
	// 既存の行: 現在の内容を読み、最後に書いた内容と違えば（手編集）上書きしない
	cur, err := s.Sheet.Read(ctx, fmt.Sprintf("%s!A%d:%s%d", s.Tab, rowNo, lastCol, rowNo))
	if err != nil {
		return "", err
	}
	var now Row
	if len(cur) > 0 {
		for i := 0; i < 13 && i < len(cur[0]); i++ {
			now.Cells[i] = cur[0][i]
		}
		if len(cur[0]) > 13 {
			now.ID = cur[0][13]
		}
	}
	if !recorded {
		// 記録が無いのに行がある: 前回の追加は成功したが記録できなかった（引き取り）。内容が一致するときだけ記録する
		if now.Hash() == hash {
			return "done", write("adopt", nil)
		}
		s.logf(ctx, tx, id, "conflict", "台帳に同じ申請IDの行がありますが、内容が違います")
		return "conflict", nil
	}
	if now.Hash() != lastHash {
		s.logf(ctx, tx, id, "conflict", "台帳の行が、最後に反映した内容から手で変更されています（上書きしません）")
		return "conflict", nil
	}
	if s.Mode == ModeDryRun {
		s.logf(ctx, tx, id, "update", fmt.Sprintf("dry-run: %d行目を更新するはずでした", rowNo))
		return "done", nil
	}
	return "done", write("update", s.Sheet.Update(ctx, fmt.Sprintf("%s!A%d:%s%d", s.Tab, rowNo, lastCol, rowNo), row.values()))
}

// notifyAdmin は、競合・失敗を管理者へ通知する（通知のoutboxへ。内容は申請番号・種類・リンクだけ。金額・件名は入れない）。
// 同じ申請・同じ種類は1日1回まで。通知先は管理者の通知設定（未設定の間は待機）。
func (s *Syncer) notifyAdmin(ctx context.Context, tx pgx.Tx, id, kind string) error {
	day := s.now().In(time.FixedZone("JST", 9*3600)).Format("2006-01-02")
	_, err := tx.Exec(ctx, `INSERT INTO notification_outbox (event_type, dedupe_key, payload_json)
	  SELECT 'expense.sync_failed', $2, jsonb_build_object('v', 1, 'number', 'E-' || lpad(r.seq::text, 5, '0'), 'kind', $3::text, 'link', $4::text)
	  FROM expense_requests r, notification_settings st WHERE r.id = $1 AND st.event_type = 'expense.sync_failed' AND st.enabled
	  ON CONFLICT (dedupe_key) DO NOTHING`, id, "sheet:"+id+":"+kind+":"+day, kind, strings.TrimRight(s.AppBaseURL, "/")+"/expense/admin")
	return err
}

// sheetCategory は、nu_appの費目名を、既存の台帳の入力規則の選択肢（物品・印刷・通信費・交通費）に直す。選択肢に無いものはそのまま。
func sheetCategory(name string) string {
	switch name {
	case "物品費":
		return "物品"
	case "印刷費":
		return "印刷"
	case "通信運搬費":
		return "通信費"
	}
	return name
}

// DriftIssue は、台帳の状態が、nu_appが最後に書いた内容と食い違っていることの検出結果。
type DriftIssue struct{ Kind, Ref, Detail string }

// DetectDrift は、台帳を**読み取るだけ**で、手編集（最後に書いた内容とのハッシュの違い）・行の欠落・申請IDの重複を検出する。書き込まない。
// すでに競合として止まっているもの（sheet_sync_jobs が conflict/dead）は、別の問題（sync_stuck）として扱うのでここでは数えない。
// 台帳を一度に読む（A〜N列）。呼び出しは定期チェックから（Sheets APIの利用制限への配慮）。
func DetectDrift(ctx context.Context, pool *pgxpool.Pool, sheet gsheets.Sheet, spreadsheetID, tab string) ([]DriftIssue, error) {
	vals, err := sheet.Read(ctx, fmt.Sprintf("%s!A1:%s", tab, lastCol))
	if err != nil {
		return nil, err
	}
	type found struct {
		n   int
		row Row
	}
	byID := map[string]*found{}
	for _, line := range vals {
		if len(line) <= 13 {
			continue
		}
		id := strings.TrimSpace(line[13])
		if id == "" {
			continue
		}
		f := byID[id]
		if f == nil {
			f = &found{}
			byID[id] = f
			for i := 0; i < 13 && i < len(line); i++ {
				f.row.Cells[i] = line[i]
			}
			f.row.ID = id
		}
		f.n++
	}
	rows, err := pool.Query(ctx, `SELECT r.request_id::text, q.seq, r.row_hash FROM sheet_rows r JOIN expense_requests q ON q.id = r.request_id
	  WHERE r.spreadsheet_id = $1 AND NOT EXISTS (SELECT 1 FROM sheet_sync_jobs j WHERE j.request_id = r.request_id AND j.status IN ('conflict', 'dead'))`, spreadsheetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DriftIssue
	for rows.Next() {
		var reqID, hash string
		var seq int64
		if err := rows.Scan(&reqID, &seq, &hash); err != nil {
			return nil, err
		}
		number := fmt.Sprintf("E-%05d", seq)
		f := byID[number]
		switch {
		case f == nil:
			out = append(out, DriftIssue{"sheet_row_missing", reqID, "申請 " + number + " の行が台帳に見つかりません（削除・申請IDの書き換え）"})
		case f.n > 1:
			out = append(out, DriftIssue{"sheet_row_duplicate", reqID, "申請 " + number + " の申請IDが台帳に複数あります"})
		case f.row.Hash() != hash:
			out = append(out, DriftIssue{"sheet_manual_edit", reqID, "申請 " + number + " の台帳の行が、nu_appが最後に反映した内容から手で変更されています（次の更新では上書きせず競合として止まります）"})
		}
	}
	return out, rows.Err()
}
