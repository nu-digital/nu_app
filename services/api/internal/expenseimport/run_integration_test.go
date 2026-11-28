//go:build integration

package expenseimport_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/expenseimport"
	"github.com/nu-digital/nu_app/services/api/internal/testutil/pgtest"
)

const csvIn = `0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考
技術書A,物品,buyer_a,購入済,精算済,4378,1,4378,学習のため,6月19日.pdf,2026/06/19,書店,
テーブルクロス,物品,buyer_b,購入済,未精算,1980,2,3960,展示装飾,4月24日.pdf,2026/04/24,ショップ,
テーブルクロス,物品,buyer_b,購入済,未精算,1980,2,3960,展示装飾,4月24日.pdf,2026/04/24,ショップ,
予定のもの,物品,buyer_a,未購入,未精算,5000,1,5000,制作のため,,2026/12/01,,
`

func setup(t *testing.T) *pgxpool.Pool {
	pool, _ := pgtest.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (login_id, status, activated_at) VALUES ('root','active',now()),('alice','active',now())`,
		`INSERT INTO user_roles (user_id, role) SELECT id, 'admin' FROM users WHERE login_id='root'`,
		`INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen) VALUES ('2026年度','2026-04-01','2027-03-31',900000)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, q string) int64 {
	var n int64
	if err := pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// dry-runは何も書かない。applyで取り込み、再実行しても重複しない（同じ内容の2行は2件として取り込まれる）。購入者は対応付けた分だけ割り当たる。
func TestImportDryRunApplyIdempotent(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	rows, err := expenseimport.ParseCSV(strings.NewReader(csvIn))
	if err != nil {
		t.Fatal(err)
	}
	items, problems := expenseimport.Plan(rows)
	o := expenseimport.Options{AsLoginID: "root", BuyerMap: map[string]string{"buyer_a": "alice"}}

	rep, err := expenseimport.Run(ctx, pool, items, problems, o) // dry-run
	if err != nil || rep.Created != 4 || rep.Applied {
		t.Fatalf("dry-run: %+v %v", rep, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM expense_requests`); n != 0 {
		t.Fatalf("dry-runで書き込まれた: %d", n)
	}
	o.Apply = true
	rep, err = expenseimport.Run(ctx, pool, items, problems, o)
	if err != nil || rep.Created != 4 || !rep.Applied {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM expense_requests`); n != 4 {
		t.Fatalf("件数: %d", n)
	}
	rep, err = expenseimport.Run(ctx, pool, items, problems, o) // 再実行
	if err != nil || rep.Created != 0 || rep.Skipped != 4 {
		t.Fatalf("再実行: %+v %v", rep, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM expense_requests`); n != 4 {
		t.Fatalf("再実行で重複した: %d", n)
	}
	// 購入者: buyer_a だけが対応付き、buyer_b は未割当（名前は保持）
	if n := count(t, pool, `SELECT count(*) FROM expense_requests WHERE requester_id IS NULL AND legacy_buyer_name='buyer_b' AND 'buyer_unmapped' = ANY(legacy_flags)`); n != 2 {
		t.Errorf("未割当の購入者: %d", n)
	}
	// 集計の突き合わせ: 購入済の実額 4378+3960+3960、予定 5000、二重計上なし
	if n := count(t, pool, `SELECT COALESCE(sum(actual_total_yen),0) FROM expense_requests WHERE status IN ('settled','purchased')`); n != 4378+3960*2 {
		t.Errorf("購入済額: %d", n)
	}
	if n := count(t, pool, `SELECT sum(planned_total_yen) FROM expense_requests WHERE status='approved'`); n != 5000 {
		t.Errorf("購入予定: %d", n)
	}
	// 履歴と監査ログが残る。領収書の確認は未確認のまま（リンク欄の原文を保持）
	if n := count(t, pool, `SELECT count(*) FROM expense_history WHERE action='legacy_import'`); n != 4 {
		t.Errorf("履歴: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM expense_requests WHERE legacy_receipt_note='6月19日.pdf' AND 'receipt_unverified' = ANY(legacy_flags)`); n != 1 {
		t.Errorf("領収書欄の原文・未確認: %d", n)
	}
}

// 期待する購入済額と違う・年度が無い・カテゴリが無い・権限の無い --as のときは、何も書かない。
func TestImportRefusesBadInputs(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	rows, _ := expenseimport.ParseCSV(strings.NewReader(csvIn))
	items, problems := expenseimport.Plan(rows)
	wrong := int64(1)
	if rep, _ := expenseimport.Run(ctx, pool, items, problems, expenseimport.Options{AsLoginID: "root", Apply: true, Expect: &wrong}); len(rep.Problems) == 0 {
		t.Error("期待値の不一致を許した")
	}
	if _, err := expenseimport.Run(ctx, pool, items, problems, expenseimport.Options{AsLoginID: "alice", Apply: true}); err == nil {
		t.Error("管理者でないユーザーで取り込めた")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM fiscal_years`); err != nil {
		t.Fatal(err)
	}
	if rep, _ := expenseimport.Run(ctx, pool, items, problems, expenseimport.Options{AsLoginID: "root", Apply: true}); len(rep.Problems) == 0 {
		t.Error("年度が無いのに取り込もうとした")
	}
	if n := count(t, pool, `SELECT count(*) FROM expense_requests`); n != 0 {
		t.Errorf("書き込まれた: %d", n)
	}
}
