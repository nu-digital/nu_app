//go:build integration

package jobs_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/jobs"
	"github.com/nu-digital/nu_app/services/api/internal/testutil/pgtest"
)

type fakeDrive struct {
	present map[string]bool
	err     error
}

func (f *fakeDrive) Root() string                                                 { return "ROOT" }
func (f *fakeDrive) EnsureFolder(context.Context, string, string) (string, error) { return "x", nil }
func (f *fakeDrive) Upload(context.Context, string, string, string, []byte) (string, error) {
	return "x", nil
}
func (f *fakeDrive) Download(context.Context, string, int64) ([]byte, error) { return nil, nil }
func (f *fakeDrive) Exists(_ context.Context, id string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.present[id], nil
}

func setup(t *testing.T) (*pgxpool.Pool, string, string) {
	pool, _ := pgtest.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (login_id, status, activated_at) VALUES ('alice','active',now())`,
		`INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen) VALUES ('2026年度','2026-04-01','2027-03-31',900000)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var req, rcpt string
	if err := pool.QueryRow(ctx, `INSERT INTO expense_requests (fiscal_year_id, requester_id, category_id, status, title, reason, receipt_confirmed, quantity, unit_price_yen, planned_total_yen, actual_total_yen)
	  SELECT f.id, u.id, c.id, 'receipt_verified', 'テスト', '理由', true, 1, 1000, 1000, 1000 FROM fiscal_years f, users u, expense_categories c WHERE c.name='物品費' RETURNING id::text`).Scan(&req); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO expense_receipts (request_id, seq, drive_file_id, file_name, mime, size_bytes, sha256, uploaded_by, status)
	  SELECT $1::uuid, 1, 'FILE-1', 'a.pdf', 'application/pdf', 10, repeat('a',64), u.id, 'verified' FROM users u RETURNING id::text`, req).Scan(&rcpt); err != nil {
		t.Fatal(err)
	}
	return pool, req, rcpt
}

func count(t *testing.T, pool *pgxpool.Pool, q string, a ...any) int {
	var n int
	if err := pool.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Driveから消えた領収書・領収書の無い確認済み申請を検出して通知し、解消したら閉じる。Driveへの問い合わせが失敗した回は誤検知しない。
func TestIntegrityCheck(t *testing.T) {
	pool, req, rcpt := setup(t)
	ctx := context.Background()
	dr := &fakeDrive{present: map[string]bool{"FILE-1": true}}
	r := &jobs.Runner{Pool: pool, Drive: dr, AppBaseURL: "https://app.example.invalid"}
	res, err := r.CheckIntegrity(ctx)
	if err != nil || res.NewIssues != 0 || res.ReceiptsChecked != 1 {
		t.Fatalf("問題なし: %+v %v", res, err)
	}
	// Driveから領収書が消えた → 問題を検出・通知（1回だけ）
	dr.present["FILE-1"] = false
	if res, _ = r.CheckIntegrity(ctx); res.NewIssues != 1 || res.OpenIssues != 1 {
		t.Fatalf("消失: %+v", res)
	}
	if res, _ = r.CheckIntegrity(ctx); res.NewIssues != 0 || res.OpenIssues != 1 {
		t.Errorf("同じ問題を重ねて新規にした: %+v", res)
	}
	if n := count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='expense.integrity'`); n != 1 {
		t.Errorf("通知: %d", n)
	}
	var payload string
	_ = pool.QueryRow(ctx, `SELECT payload_json::text FROM notification_outbox WHERE event_type='expense.integrity'`).Scan(&payload)
	if strings.Contains(payload, "1000") || strings.Contains(payload, "テスト") {
		t.Errorf("通知に金額・件名が入っている: %s", payload)
	}
	// Driveへの問い合わせが失敗した回は、問題を解消扱いにしない・新しく作らない
	dr.err = errors.New("network")
	if res, _ = r.CheckIntegrity(ctx); res.NewIssues != 0 || res.OpenIssues != 1 {
		t.Errorf("接続の失敗で状態が変わった: %+v", res)
	}
	dr.err = nil
	// 領収書が復活したら閉じる
	dr.present["FILE-1"] = true
	if res, _ = r.CheckIntegrity(ctx); res.OpenIssues != 0 {
		t.Errorf("解消しても閉じない: %+v", res)
	}
	// 確認済みなのに有効な領収書が無い
	pool.Exec(ctx, `UPDATE expense_receipts SET status='superseded' WHERE id=$1`, rcpt)
	if res, _ = r.CheckIntegrity(ctx); res.NewIssues != 1 {
		t.Errorf("領収書の無い確認済み: %+v", res)
	}
	// 紙の領収書を受領していれば問題なし・既存の台帳から取り込んだ行も対象外
	pool.Exec(ctx, `UPDATE expense_requests SET paper_receipt='received', paper_received_at=now(), paper_received_by=(SELECT id FROM users LIMIT 1) WHERE id=$1`, req)
	if res, _ = r.CheckIntegrity(ctx); res.OpenIssues != 0 {
		t.Errorf("紙を受領済みなのに問題: %+v", res)
	}
	// Driveが未設定でも、Drive以外のチェックは動く（Drive由来の問題は閉じない）
	r2 := &jobs.Runner{Pool: pool, AppBaseURL: "https://app.example.invalid"}
	if _, err := r2.CheckIntegrity(ctx); err != nil {
		t.Errorf("Drive未設定: %v", err)
	}
	// 台帳の同期が止まっている
	pool.Exec(ctx, `INSERT INTO sheet_sync_jobs (request_id, version, status) VALUES ($1, 1, 'conflict')`, req)
	if res, _ = r.CheckIntegrity(ctx); res.NewIssues != 1 {
		t.Errorf("同期の停止: %+v", res)
	}
}

// 契約期限の通知: 30日・14日・7日以内と期限切れで、段階ごとに1回。通知先が未設定でも積む。
func TestAssetExpiryNotifications(t *testing.T) {
	pool, _, _ := setup(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC) // JST 12:00
	pool.Exec(ctx, `INSERT INTO digital_assets (name, kind, license_type, expires_on, created_by) SELECT 'ツールA','software','subscription','2026-12-20',id FROM users`)
	pool.Exec(ctx, `INSERT INTO digital_assets (name, kind, license_type, expires_on, created_by) SELECT 'ツールB','software','subscription','2027-03-01',id FROM users`) // まだ先
	r := &jobs.Runner{Pool: pool, AppBaseURL: "https://app.example.invalid", Now: func() time.Time { return now }}
	if err := r.NotifyExpiringAssets(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='asset.expiring'`); n != 1 {
		t.Fatalf("30日以内の1件: %d", n)
	}
	r.NotifyExpiringAssets(ctx) // 同じ段階では重ねない
	if n := count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='asset.expiring'`); n != 1 {
		t.Errorf("重複: %d", n)
	}
	now = now.AddDate(0, 0, 8) // 12/9: あと11日 → 14日の段階
	r.NotifyExpiringAssets(ctx)
	now = now.AddDate(0, 0, 8) // 12/17: あと3日 → 7日の段階
	r.NotifyExpiringAssets(ctx)
	now = now.AddDate(0, 0, 10) // 12/27: 期限切れ
	r.NotifyExpiringAssets(ctx)
	if n := count(t, pool, `SELECT count(*) FROM notification_outbox WHERE event_type='asset.expiring'`); n != 4 {
		t.Errorf("30・14・7日・期限切れの4段階: %d", n)
	}
	var p string
	_ = pool.QueryRow(ctx, `SELECT payload_json->>'kind' FROM notification_outbox WHERE event_type='asset.expiring' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&p)
	if !strings.Contains(p, "過ぎて") {
		t.Errorf("期限切れの文言: %q", p)
	}
}
