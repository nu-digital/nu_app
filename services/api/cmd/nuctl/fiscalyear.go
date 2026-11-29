package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// nuctl init-fiscal-year: 年度と、カテゴリ別の予算枠（当初予算）を作る。既定はdry-run。同じ名前の年度が既にあれば、**何も変えずに**差分を表示して終了する（上書きしない）。
//
//	nuctl init-fiscal-year --label 2026年度 --starts 2026-04-01 --ends 2027-03-31 --alloc 物品費=689000,印刷費=115000,交通費=80000,通信運搬費=16000 [--budget 900000] [--transfer-limit-pct 30] [--apply]
//
// --budget を省略すると、予算枠の合計を使用可能額にする。指定した場合は、合計と一致しなければ失敗する（入力ミスの防止）。
func runInitFiscalYear(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init-fiscal-year", flag.ContinueOnError)
	fs.SetOutput(stderr)
	label := fs.String("label", "", "年度の名前（例: 2026年度）")
	starts := fs.String("starts", "", "開始日 YYYY-MM-DD")
	ends := fs.String("ends", "", "終了日 YYYY-MM-DD")
	alloc := fs.String("alloc", "", "カテゴリ=金額 のカンマ区切り（例: 物品費=689000,印刷費=115000）")
	budget := fs.Int64("budget", -1, "使用可能額（任意。予算枠の合計と一致する必要がある）")
	pct := fs.Int("transfer-limit-pct", 30, "予算振替の上限（％。暫定。docs/design/phase3-accounting.md §21）")
	apply := fs.Bool("apply", false, "実際に書き込む（指定しなければdry-run）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dsn := getenv("DATABASE_URL")
	st, e1 := time.Parse("2006-01-02", *starts)
	en, e2 := time.Parse("2006-01-02", *ends)
	if dsn == "" || *label == "" || e1 != nil || e2 != nil || !en.After(st) || *alloc == "" {
		fmt.Fprintln(stderr, "DATABASE_URL、--label、--starts、--ends（開始<終了）、--alloc が必要です")
		return 2
	}
	allocs := map[string]int64{}
	var total int64
	for _, part := range strings.Split(*alloc, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		n, err := strconv.ParseInt(strings.TrimSpace(kvOr(kv, 1)), 10, 64)
		if len(kv) != 2 || strings.TrimSpace(kv[0]) == "" || err != nil || n < 0 {
			fmt.Fprintf(stderr, "--alloc の形式が正しくありません: %q\n", part)
			return 2
		}
		if _, dup := allocs[strings.TrimSpace(kv[0])]; dup {
			fmt.Fprintf(stderr, "カテゴリが重複しています: %s\n", kv[0])
			return 2
		}
		allocs[strings.TrimSpace(kv[0])] = n
		total += n
	}
	if *budget >= 0 && *budget != total {
		fmt.Fprintf(stderr, "使用可能額（%d円）と予算枠の合計（%d円）が一致しません\n", *budget, total)
		return 3
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(stderr, "DB設定が不正です")
		return 1
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "DBに接続できません")
		return 1
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var existing int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM fiscal_years WHERE label = $1`, *label).Scan(&existing)
	if existing > 0 {
		fmt.Fprintf(stderr, "年度 %q は既にあります。何も変えていません（予算の変更は管理画面で行ってください）\n", *label)
		return 3
	}
	names := make([]string, 0, len(allocs))
	catIDs := map[string]string{}
	for n := range allocs {
		names = append(names, n)
		var id string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM expense_categories WHERE name = $1`, n).Scan(&id); err != nil {
			fmt.Fprintf(stderr, "カテゴリ %q がありません（管理画面で先に追加してください）\n", n)
			return 3
		}
		catIDs[n] = id
	}
	sort.Strings(names)
	var yid string
	if err := tx.QueryRow(ctx, `INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen, transfer_limit_pct) VALUES ($1,$2,$3,$4,$5) RETURNING id::text`, *label, st, en, total, *pct).Scan(&yid); err != nil {
		fmt.Fprintln(stderr, "年度を作れませんでした:", err)
		return 1
	}
	for _, n := range names {
		if _, err := tx.Exec(ctx, `INSERT INTO budget_allocations (fiscal_year_id, category_id, amount_yen, initial_yen) VALUES ($1,$2,$3,$3)`, yid, catIDs[n], allocs[n]); err != nil {
			fmt.Fprintln(stderr, "予算枠を作れませんでした:", err)
			return 1
		}
	}
	mode := "dry-run（何も書き込んでいません。--applyで書き込みます）"
	if *apply {
		if err := tx.Commit(ctx); err != nil {
			fmt.Fprintln(stderr, "書き込みに失敗しました")
			return 1
		}
		mode = "作成しました"
	}
	fmt.Fprintf(stdout, "%s\n年度 %s（%s〜%s）使用可能額 %d円・振替の上限 %d%%\n", mode, *label, *starts, *ends, total, *pct)
	for _, n := range names {
		fmt.Fprintf(stdout, "  %s: %d円\n", n, allocs[n])
	}
	return 0
}

func kvOr(kv []string, i int) string {
	if i < len(kv) {
		return kv[i]
	}
	return ""
}
