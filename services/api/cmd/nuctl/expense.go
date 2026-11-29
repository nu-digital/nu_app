package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/expenseimport"
)

// nuctl import-expense-sheet: 既存スプレッドシート（支出管理シート）の行を会計機能へ取り込む。運用者がサーバー上で手動で実行する。
//
//	nuctl import-expense-sheet --csv 支出管理.csv --as <Adminのログインid> [--buyers 購入者.csv] [--year 2026年度] [--expect-purchased 436416] [--apply]
//
// 既定はdry-run（最後まで実行してROLLBACK）。**元のスプレッドシートには書き込まない**。再実行しても取り込み済みの行は重複しない（上書きもしない）。
// 不明な項目は「未確認」のフラグとして持つ。手順は docs/design/phase3-accounting.md §15。
func runImportExpenseSheet(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("import-expense-sheet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	csvPath := fs.String("csv", "", "支出管理シートをCSVで書き出したファイル（A〜M列）")
	buyers := fs.String("buyers", "", "購入者名,ログインID のCSV（任意。無い購入者は「未割当」で取り込み、後から対応付ける）")
	as := fs.String("as", "", "履歴・監査ログに記録する、有効なAdmin/Ownerのログインid")
	year := fs.String("year", "", "購入日が無い行に使う年度の名前（任意）")
	expect := fs.Int64("expect-purchased", -1, "購入済額の合計の期待値（任意。違えば何も書かない）")
	skipBlank := fs.Bool("skip-blank-status", false, "購入状況が空の行（入力途中）を取り込まずに除外する（除外した行番号を表示する）")
	apply := fs.Bool("apply", false, "実際に書き込む（指定しなければdry-run）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dsn := getenv("DATABASE_URL")
	if dsn == "" || *csvPath == "" || *as == "" {
		fmt.Fprintln(stderr, "DATABASE_URL、--csv、--as が必要です")
		return 2
	}
	f, err := os.Open(*csvPath)
	if err != nil {
		fmt.Fprintln(stderr, "CSVを開けません")
		return 2
	}
	defer f.Close()
	rows, err := expenseimport.ParseCSV(f)
	if err != nil {
		fmt.Fprintln(stderr, "失敗（何も書き込んでいません）: "+err.Error())
		return 3
	}
	items, problems, skipped := expenseimport.PlanWith(rows, *skipBlank)
	opts := expenseimport.Options{AsLoginID: *as, YearLabel: *year, Apply: *apply}
	if *expect >= 0 {
		opts.Expect = expect
	}
	if *buyers != "" {
		bf, err := os.Open(*buyers)
		if err != nil {
			fmt.Fprintln(stderr, "購入者のCSVを開けません")
			return 2
		}
		defer bf.Close()
		if opts.BuyerMap, err = expenseimport.ParseBuyerMap(bf); err != nil {
			fmt.Fprintln(stderr, "購入者のCSVを読めません")
			return 2
		}
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(stderr, "DB設定が不正です")
		return 1
	}
	defer pool.Close()
	rep, err := expenseimport.Run(ctx, pool, items, problems, opts)
	if err != nil {
		fmt.Fprintln(stderr, "取り込みに失敗しました（何も書き込んでいません）: "+err.Error())
		return 1
	}
	if len(rep.Problems) > 0 {
		fmt.Fprintf(stderr, "入力に問題があります（何も書き込んでいません）: %d件\n", len(rep.Problems))
		for _, p := range rep.Problems {
			fmt.Fprintln(stderr, "  "+p)
		}
		return 3
	}
	mode := "dry-run（何も書き込んでいません。--applyで書き込みます）"
	if rep.Applied {
		mode = "取り込みました"
	}
	t := rep.Totals
	fmt.Fprintf(stdout, "%s\n候補 %d 件（新規 %d・取り込み済みでスキップ %d）。状態: 精算済 %d・購入済（未精算）%d・購入予定 %d\n購入済額の合計 %d 円・購入予定 %d 円・未精算 %d 円（シートの集計と突き合わせてください）\n未確認フラグのある行: %d 件\n",
		mode, t.Count, rep.Created, rep.Skipped, t.ByStatus["settled"], t.ByStatus["purchased"], t.ByStatus["approved"], t.PurchasedYen, t.ScheduledYen, t.UnsettledYen, t.Flagged)
	flags := make([]string, 0, len(rep.FlagCounts))
	for k := range rep.FlagCounts {
		flags = append(flags, k)
	}
	sort.Strings(flags)
	for _, k := range flags {
		fmt.Fprintf(stdout, "  %s: %d\n", k, rep.FlagCounts[k])
	}
	if len(skipped) > 0 {
		fmt.Fprintf(stdout, "購入状況が空のため取り込まなかった行（シートの行番号）: %v\n", skipped)
	}
	if len(rep.UnmappedBuyers) > 0 {
		sort.Strings(rep.UnmappedBuyers)
		fmt.Fprintf(stdout, "購入者が未割当（--buyers で対応付けてください）: %d 名\n", len(rep.UnmappedBuyers))
	}
	return 0
}

// nuctl suggest-buyer-map: 台帳の購入者名ごとに、メンバー（ログインID・表示名）との対応の**候補**をCSVで出す（読み取りだけ。DBにも台帳にも書かない）。
//
//	nuctl suggest-buyer-map --csv 支出管理.csv [--skip-blank-status] > 購入者の候補.csv
//
// 出力: 購入者名,件数,金額,候補のlogin_id,候補の表示名,一致度（100＝一致・70＝部分一致・0＝候補なし）。管理者が確認して、`購入者名,login_id`のCSV（`--buyers`）を作る。
func runSuggestBuyerMap(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("suggest-buyer-map", flag.ContinueOnError)
	fs.SetOutput(stderr)
	csvPath := fs.String("csv", "", "支出管理シートをCSVで書き出したファイル")
	skipBlank := fs.Bool("skip-blank-status", false, "購入状況が空の行を除外する")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dsn := getenv("DATABASE_URL")
	if dsn == "" || *csvPath == "" {
		fmt.Fprintln(stderr, "DATABASE_URL と --csv が必要です")
		return 2
	}
	f, err := os.Open(*csvPath)
	if err != nil {
		fmt.Fprintln(stderr, "CSVを開けません")
		return 2
	}
	defer f.Close()
	rows, err := expenseimport.ParseCSV(f)
	if err != nil {
		fmt.Fprintln(stderr, "失敗: "+err.Error())
		return 3
	}
	items, _, _ := expenseimport.PlanWith(rows, *skipBlank)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(stderr, "DB設定が不正です")
		return 1
	}
	defer pool.Close()
	rs, err := pool.Query(ctx, `SELECT u.login_id, COALESCE(p.display_name, '') FROM users u LEFT JOIN profiles p ON p.user_id = u.id WHERE u.status = 'active' ORDER BY u.login_id`)
	if err != nil {
		fmt.Fprintln(stderr, "メンバーを読めません")
		return 1
	}
	var members []expenseimport.Member
	for rs.Next() {
		var m expenseimport.Member
		if err := rs.Scan(&m.LoginID, &m.DisplayName); err != nil {
			rs.Close()
			return 1
		}
		members = append(members, m)
	}
	rs.Close()
	w := csv.NewWriter(stdout)
	_ = w.Write([]string{"購入者名", "件数", "金額", "候補のlogin_id", "候補の表示名", "一致度"})
	for _, c := range expenseimport.SuggestBuyers(items, members) {
		_ = w.Write([]string{c.Buyer, strconv.Itoa(c.Count), strconv.FormatInt(c.AmountYen, 10), c.LoginID, c.DisplayName, strconv.Itoa(c.Score)})
	}
	w.Flush()
	return 0
}
