package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/enrichapply"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
)

// nuctl apply-enrichment: 調査済みの商品情報（services/api/internal/enrichdata/ledger-2026.json）を、取り込み済みの台帳の購入申請に反映し、物品管理・デジタルアセット管理へ登録する。
//
//	nuctl apply-enrichment --file enrichment.json --as <Adminのログインid> [--apply]
//
// 既定はdry-run（最後まで実行してロールバック。保存した画像のファイルも消す）。**会計上の事実（金額・数量・購入日・購入者）は変えない**。再実行しても二重に登録しない。
// 画像は MEDIA_DIR（画像の永続領域）が必要で、SSRF対策つきで取得する。手順は docs/design/phase3-accounting.md §24。
func runApplyEnrichment(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("apply-enrichment", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "調査結果のJSON（entries配列を持つ）")
	as := fs.String("as", "", "記録に残す、有効なAdmin/Ownerのログインid")
	apply := fs.Bool("apply", false, "実際に書き込む（指定しなければdry-run）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dsn, dir := getenv("DATABASE_URL"), getenv("MEDIA_DIR")
	if dsn == "" || dir == "" || *file == "" || *as == "" {
		fmt.Fprintln(stderr, "DATABASE_URL、MEDIA_DIR、--file、--as が必要です")
		return 2
	}
	b, err := os.ReadFile(*file)
	if err != nil {
		fmt.Fprintln(stderr, "ファイルを開けません")
		return 2
	}
	var doc struct {
		Entries []enrichapply.Entry `json:"entries"`
	}
	if err := json.Unmarshal(b, &doc); err != nil || len(doc.Entries) == 0 {
		fmt.Fprintln(stderr, "JSONを読めません（entries配列が必要です）")
		return 3
	}
	ms, err := media.OpenStore(dir)
	if err != nil {
		fmt.Fprintln(stderr, "画像の保存先を開けません")
		return 1
	}
	defer ms.Close()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(stderr, "DB設定が不正です")
		return 1
	}
	defer pool.Close()
	rep, err := enrichapply.Run(ctx, pool, ms, safefetch.New(), doc.Entries, enrichapply.Options{AsLoginID: *as, Apply: *apply})
	if err != nil {
		fmt.Fprintln(stderr, "失敗しました（何も書き込んでいません）: "+err.Error())
		return 1
	}
	mode := "dry-run（何も書き込んでいません。--applyで書き込みます）"
	if rep.Applied {
		mode = "反映しました"
	}
	fmt.Fprintf(stdout, "%s\n品目 %d（反映しない %d・台帳に該当なし %d）／購入申請を更新 %d 件／物品: 新規 %d・既存へ数量追加 %d／デジタルアセット: %d 件／画像: 保存 %d・取得できず %d\n",
		mode, rep.Entries, rep.Skipped, rep.NoMatch, rep.RequestsUpdated, rep.InventoryCreated, rep.InventoryAdded, rep.AssetsCreated, rep.ImagesStored, rep.ImagesFailed)
	for _, n := range rep.Notes {
		fmt.Fprintln(stdout, "  注: "+n)
	}
	for _, p := range rep.Problems {
		fmt.Fprintln(stdout, "  問題: "+p)
	}
	return 0
}
