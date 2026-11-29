//go:build integration

package sheetsync_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
	"github.com/nu-digital/nu_app/services/api/internal/testutil/pgtest"
)

// fakeSheet は台帳の偽物（メモリ上の表。A〜N列）。本物のGoogle Sheetsには接続しない。行1は見出し。
type fakeSheet struct {
	mu     sync.Mutex
	rows   [][]any
	writes int
	raw    bool
}

func newFakeSheet() *fakeSheet {
	return &fakeSheet{rows: [][]any{{"0", "カテゴリ", "購入者", "購入状況", "精算状況", "単価（円）", "数量", "総額（円）", "購入理由", "領収書リンク", "購入日", "支払先", "備考", "申請ID"}}, raw: true}
}

func (f *fakeSheet) Read(_ context.Context, a1 string) ([][]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	if strings.Contains(a1, "!N1:N") { // 申請ID列
		for _, r := range f.rows {
			if len(r) > 13 {
				out = append(out, []string{fmt.Sprint(r[13])})
			} else {
				out = append(out, []string{})
			}
		}
		return out, nil
	}
	if strings.HasSuffix(a1, "!A1:N") { // 表全体（定期チェックの手編集の検知）
		for _, r := range f.rows {
			var line []string
			for _, v := range r {
				line = append(line, fmt.Sprint(v))
			}
			out = append(out, line)
		}
		return out, nil
	}
	var n int
	_, _ = fmt.Sscanf(a1[strings.Index(a1, "!A")+2:], "%d", &n)
	if n < 1 || n > len(f.rows) {
		return nil, nil
	}
	var row []string
	for _, v := range f.rows[n-1] {
		row = append(row, fmt.Sprint(v))
	}
	return [][]string{row}, nil
}
func (f *fakeSheet) Update(_ context.Context, a1 string, row []any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int
	_, _ = fmt.Sscanf(a1[strings.Index(a1, "!A")+2:], "%d", &n)
	f.rows[n-1] = row
	f.writes++
	return nil
}
func (f *fakeSheet) Append(_ context.Context, a1 string, row []any) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, row)
	f.writes++
	return fmt.Sprintf("支出管理!A%d:N%d", len(f.rows), len(f.rows)), nil
}
func (f *fakeSheet) edit(rowNo, col int, v any) { // 人が手でシートを編集する
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[rowNo-1][col] = v
}
func (f *fakeSheet) moveRowToTop(rowNo int) { // 行の並べ替え
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rows[rowNo-1]
	f.rows = append(f.rows[:rowNo-1], f.rows[rowNo:]...)
	f.rows = append([][]any{f.rows[0], r}, f.rows[1:]...)
}

func setup(t *testing.T) (*pgxpool.Pool, string) {
	pool, _ := pgtest.New(t)
	ctx := context.Background()
	var user, year, cat string
	for _, q := range []string{
		`INSERT INTO users (login_id, status, activated_at) VALUES ('alice','active',now())`,
		`INSERT INTO profiles (user_id, display_name) SELECT id, 'alice_name' FROM users`,
		`INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen) VALUES ('2026年度','2026-04-01','2027-03-31',900000)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_ = pool.QueryRow(ctx, `SELECT id::text FROM users`).Scan(&user)
	_ = pool.QueryRow(ctx, `SELECT id::text FROM fiscal_years`).Scan(&year)
	_ = pool.QueryRow(ctx, `SELECT id::text FROM expense_categories WHERE name='物品費'`).Scan(&cat)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO expense_requests (fiscal_year_id, requester_id, category_id, status, title, vendor, reason, receipt_confirmed, quantity, unit_price_yen, planned_total_yen, purchased_on)
	  VALUES ($1,$2,$3,'approved','=HYPERLINK("http://evil.invalid","x")','ショップ','展示の装飾',true,2,1980,3960,NULL) RETURNING id::text`, year, user, cat).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return pool, id
}

func enqueue(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	ctx := context.Background()
	tx, _ := pool.Begin(ctx)
	var v int32
	_ = tx.QueryRow(ctx, `SELECT version FROM expense_requests WHERE id=$1`, id).Scan(&v)
	if err := sheetsync.Enqueue(ctx, tx, id, v); err != nil {
		t.Fatal(err)
	}
	_ = tx.Commit(ctx)
}

func (s2 *syncT) run() {
	for s2.s.RunOnce(context.Background()) {
	}
}

type syncT struct{ s *sheetsync.Syncer }

func newSyncer(pool *pgxpool.Pool, sh *fakeSheet, mode sheetsync.Mode) *syncT {
	return &syncT{s: &sheetsync.Syncer{Pool: pool, Sheet: sh, SpreadsheetID: "SHEET1", Tab: "支出管理", Mode: mode, AppBaseURL: "https://app.example.invalid"}}
}

func count(t *testing.T, pool *pgxpool.Pool, q string, a ...any) int {
	var n int
	if err := pool.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 承認済みの申請が台帳の末尾に1行追加され、再実行しても重複しない。数式のような文字列も、そのまま文字列として渡る（RAW）。
func TestAppendOnceAndNoDuplicates(t *testing.T) {
	pool, id := setup(t)
	sh := newFakeSheet()
	s := newSyncer(pool, sh, sheetsync.ModeOn)
	enqueue(t, pool, id)
	s.run()
	if len(sh.rows) != 2 || sh.writes != 1 {
		t.Fatalf("追加: 行 %d・書き込み %d", len(sh.rows), sh.writes)
	}
	row := sh.rows[1]
	if row[0] != `=HYPERLINK("http://evil.invalid","x")` || row[3] != "未購入" || row[4] != "未精算" || row[7] != float64(3960) || row[13] != "E-00001" {
		t.Errorf("行の内容: %v", row)
	}
	if _, ok := row[5].(float64); !ok {
		t.Errorf("単価が数値で送られていない: %T", row[5])
	}
	enqueue(t, pool, id) // 同じ版を再度積んでも、変更が無ければ何も書かない
	s.run()
	if len(sh.rows) != 2 || sh.writes != 1 {
		t.Errorf("重複した: 行 %d・書き込み %d", len(sh.rows), sh.writes)
	}
}

// 状態が進めば同じ行を更新する。行が並べ替えられても、申請IDで見つけて更新する。
func TestUpdateFollowsRowAfterReorder(t *testing.T) {
	pool, id := setup(t)
	sh := newFakeSheet()
	// 別の（人が入力した）行を先に置く
	sh.rows = append(sh.rows, []any{"手入力の行", "物品", "x", "購入済", "精算済", 100.0, 1.0, 100.0, "", "", "", "", ""})
	s := newSyncer(pool, sh, sheetsync.ModeOn)
	enqueue(t, pool, id)
	s.run()
	if len(sh.rows) != 3 {
		t.Fatalf("追加: %d", len(sh.rows))
	}
	sh.moveRowToTop(3) // 申請の行を、手入力の行より上に移動（行番号が変わる）
	pool.Exec(context.Background(), `UPDATE expense_requests SET status='purchased', actual_total_yen=3960, purchased_on='2026-11-02', version=version+1 WHERE id=$1`, id)
	enqueue(t, pool, id)
	s.run()
	if sh.rows[1][3] != "購入済" || sh.rows[1][4] != "未精算" || sh.rows[1][10] != float64(46328) {
		t.Errorf("更新（行が移動していても申請IDで見つける）: %v", sh.rows[1])
	}
	if sh.rows[2][0] != "手入力の行" {
		t.Error("手入力の行に触れた")
	}
	if len(sh.rows) != 3 {
		t.Errorf("行が増えた: %d", len(sh.rows))
	}
	if count(t, pool, `SELECT count(*) FROM sheet_sync_log WHERE action='update'`) != 1 {
		t.Error("履歴にupdateが無い")
	}
}

// 手で編集された行は上書きしない（競合）。再試行しても同じ。通知が積まれる。
func TestManualEditIsNeverOverwritten(t *testing.T) {
	pool, id := setup(t)
	sh := newFakeSheet()
	s := newSyncer(pool, sh, sheetsync.ModeOn)
	enqueue(t, pool, id)
	s.run()
	sh.edit(2, 8, "人が書き換えた理由")
	pool.Exec(context.Background(), `UPDATE expense_requests SET status='purchased', actual_total_yen=3960, version=version+1 WHERE id=$1`, id)
	enqueue(t, pool, id)
	s.run()
	if sh.rows[1][8] != "人が書き換えた理由" || sh.writes != 1 {
		t.Errorf("手編集を上書きした: %v（書き込み %d）", sh.rows[1], sh.writes)
	}
	var st string
	_ = pool.QueryRow(context.Background(), `SELECT status FROM sheet_sync_jobs WHERE request_id=$1`, id).Scan(&st)
	if st != "conflict" {
		t.Errorf("競合になっていない: %s", st)
	}
	if count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='expense.sync_failed'`) != 1 {
		t.Error("管理者への通知が積まれていない")
	}
	var payload string
	_ = pool.QueryRow(context.Background(), `SELECT payload_json::text FROM notification_outbox WHERE event_type='expense.sync_failed'`).Scan(&payload)
	if strings.Contains(payload, "3960") || strings.Contains(payload, "HYPERLINK") {
		t.Errorf("通知に内容が入っている: %s", payload)
	}
	// 競合のまま同じ版を積み直しても、競合のまま（勝手に直さない）
	enqueue(t, pool, id)
	s.run()
	if sh.rows[1][8] != "人が書き換えた理由" {
		t.Error("競合のまま上書きされた")
	}
}

// 行が削除された・申請IDが書き換えられた場合も競合。下書き・申請中・取り込み行は台帳に書かない。dry-runは書かない。
func TestMissingRowDryRunAndNonSyncable(t *testing.T) {
	pool, id := setup(t)
	sh := newFakeSheet()
	dry := newSyncer(pool, sh, sheetsync.ModeDryRun)
	enqueue(t, pool, id)
	dry.run()
	if len(sh.rows) != 1 || sh.writes != 0 {
		t.Errorf("dry-runで書き込んだ: %d行・%d回", len(sh.rows), sh.writes)
	}
	if count(t, pool, `SELECT count(*) FROM sheet_sync_log WHERE mode='dry-run' AND action='append'`) != 1 {
		t.Error("dry-runの履歴が無い")
	}
	pool.Exec(context.Background(), `DELETE FROM sheet_rows; UPDATE sheet_sync_jobs SET status='pending'`)
	on := newSyncer(pool, sh, sheetsync.ModeOn)
	on.run()
	if len(sh.rows) != 2 {
		t.Fatalf("追加: %d", len(sh.rows))
	}
	sh.rows = sh.rows[:1] // 人が行を削除した
	pool.Exec(context.Background(), `UPDATE expense_requests SET status='purchased', actual_total_yen=3960, version=version+1 WHERE id=$1`, id)
	enqueue(t, pool, id)
	on.run()
	var st string
	_ = pool.QueryRow(context.Background(), `SELECT status FROM sheet_sync_jobs WHERE request_id=$1`, id).Scan(&st)
	if st != "conflict" || len(sh.rows) != 1 {
		t.Errorf("削除された行を勝手に追加した: %s・%d行", st, len(sh.rows))
	}
	// 申請中・既存台帳から取り込んだ行は書かない
	pool.Exec(context.Background(), `UPDATE expense_requests SET status='submitted', version=version+1 WHERE id=$1`, id)
	pool.Exec(context.Background(), `DELETE FROM sheet_rows`)
	pool.Exec(context.Background(), `UPDATE sheet_sync_jobs SET status='pending' WHERE request_id=$1`, id)
	on.run()
	if len(sh.rows) != 1 {
		t.Error("申請中の申請を台帳に書いた")
	}
	pool.Exec(context.Background(), `UPDATE expense_requests SET status='purchased', legacy_row_key='sheet:x', actual_total_yen=1 WHERE id=$1`, id)
	pool.Exec(context.Background(), `UPDATE sheet_sync_jobs SET status='pending' WHERE request_id=$1`, id)
	on.run()
	if len(sh.rows) != 1 {
		t.Error("既存台帳から取り込んだ行を、台帳に二重に書いた")
	}
}

// 失敗は再試行され（バックオフ）、上限でdeadになり、通知が積まれる。
func TestRetryBackoffThenDead(t *testing.T) {
	pool, id := setup(t)
	now := time.Now()
	s := newSyncer(pool, newFakeSheet(), sheetsync.ModeOn)
	s.s.Sheet = failingSheet{}
	s.s.Now = func() time.Time { return now }
	enqueue(t, pool, id)
	for i := 0; i < 8; i++ {
		now = now.Add(6 * time.Hour)
		s.run()
	}
	var st string
	var attempts int
	_ = pool.QueryRow(context.Background(), `SELECT status, attempts FROM sheet_sync_jobs WHERE request_id=$1`, id).Scan(&st, &attempts)
	if st != "dead" || attempts != 8 {
		t.Errorf("上限でdeadにならない: %s %d", st, attempts)
	}
	if count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='expense.sync_failed'`) != 1 {
		t.Error("失敗の通知が積まれていない")
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM sheet_sync_log`); err == nil {
		t.Error("履歴を削除できた")
	}
}

type failingSheet struct{}

func (failingSheet) Read(context.Context, string) ([][]string, error) { return nil, fmt.Errorf("boom") }
func (failingSheet) Update(context.Context, string, []any) error      { return fmt.Errorf("boom") }
func (failingSheet) Append(context.Context, string, []any) (string, error) {
	return "", fmt.Errorf("boom")
}

// 台帳の手編集・行の削除・申請IDの重複を、読み取りだけで検出する（書き込まない）。
func TestDetectDriftReadOnly(t *testing.T) {
	pool, id := setup(t)
	sh := newFakeSheet()
	s := newSyncer(pool, sh, sheetsync.ModeOn)
	enqueue(t, pool, id)
	s.run()
	ctx := context.Background()
	drift := func() []sheetsync.DriftIssue {
		d, err := sheetsync.DetectDrift(ctx, pool, sh, "SHEET1", "支出管理")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	writes := sh.writes
	if d := drift(); len(d) != 0 {
		t.Fatalf("変更なしなのに検出: %v", d)
	}
	sh.edit(2, 7, 9999.0) // 人が総額を書き換えた
	if d := drift(); len(d) != 1 || d[0].Kind != "sheet_manual_edit" || strings.Contains(d[0].Detail, "9999") {
		t.Fatalf("手編集: %v", d)
	}
	// 申請IDの重複
	sh.rows = append(sh.rows, append([]any{}, sh.rows[1]...))
	if d := drift(); len(d) != 1 || d[0].Kind != "sheet_row_duplicate" {
		t.Fatalf("重複: %v", d)
	}
	// 行が消された
	sh.rows = sh.rows[:1]
	if d := drift(); len(d) != 1 || d[0].Kind != "sheet_row_missing" {
		t.Fatalf("欠落: %v", d)
	}
	if sh.writes != writes {
		t.Errorf("検出が台帳に書き込んだ: %d → %d", writes, sh.writes)
	}
	// 競合として止まっているものは、別の問題（sync_stuck）として扱うので数えない
	pool.Exec(ctx, `INSERT INTO sheet_sync_jobs (request_id, version, status) VALUES ($1, 1, 'conflict') ON CONFLICT (request_id) DO UPDATE SET status='conflict'`, id)
	if d := drift(); len(d) != 0 {
		t.Errorf("競合中のものを数えた: %v", d)
	}
}
