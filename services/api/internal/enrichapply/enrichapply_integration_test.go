//go:build integration

package enrichapply_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/enrichapply"
	"github.com/nu-digital/nu_app/services/api/internal/expenseimport"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
	"github.com/nu-digital/nu_app/services/api/internal/testutil/pgtest"
)

type fakeFetcher struct {
	png  []byte
	fail map[string]bool
	urls []string
}

func (f *fakeFetcher) Fetch(_ context.Context, u string, _ ...string) (safefetch.Result, error) {
	f.urls = append(f.urls, u)
	if f.fail[u] {
		return safefetch.Result{}, safefetch.ErrFetch
	}
	return safefetch.Result{FinalURL: u, ContentType: "image/png", Body: f.png}, nil
}

func tinyPNG() []byte {
	im := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		for y := 0; y < 30; y++ {
			im.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 8), 120, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, im)
	return b.Bytes()
}

const csvIn = `0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考
27インチ モニター,物品,buyer_a,購入済,精算済,14800,2,29600,展示,,,,
27インチ モニター,物品,buyer_b,購入済,精算済,14800,1,14800,展示,,,,
Low Poly Rocks,物品,buyer_a,購入済,精算済,649,1,649,背景,,,,
よく分からない箱,物品,buyer_a,購入済,精算済,1000,1,1000,,,,,
HDMIケーブル,物品,buyer_a,購入済,精算済,966,1,966,,,,,
配布資料印刷費,印刷,buyer_a,購入済,精算済,1000,1,1000,,,,,
`

func setup(t *testing.T) (*pgxpool.Pool, *media.Store, string) {
	pool, _ := pgtest.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (login_id, status, activated_at) VALUES ('root','active',now()),('member','active',now())`,
		`INSERT INTO user_roles (user_id, role) SELECT id, 'admin' FROM users WHERE login_id='root'`,
		`INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen) VALUES ('2026年度','2026-04-01','2027-03-31',900000)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := expenseimport.ParseCSV(strings.NewReader(csvIn))
	if err != nil {
		t.Fatal(err)
	}
	items, problems := expenseimport.Plan(rows)
	if rep, err := expenseimport.Run(ctx, pool, items, problems, expenseimport.Options{AsLoginID: "root", YearLabel: "2026年度", Apply: true}); err != nil || len(rep.Problems) > 0 {
		t.Fatalf("取り込み: %+v %v", rep, err)
	}
	dir := t.TempDir()
	ms, err := media.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ms.Close() })
	return pool, ms, dir
}

func count(t *testing.T, pool *pgxpool.Pool, q string) int {
	var n int
	if err := pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var entries = []enrichapply.Entry{
	{Title: "27インチ モニター", Status: "identified", OfficialName: "テストモニター 27型", Maker: "テスト社", Description: "27型のモニター。", ProductURL: "https://maker.example/p/1", ImageURL: "https://maker.example/p/1.png",
		ImagePageURL: "https://maker.example/p/1", ImageLicenseNote: "メーカー公式の商品画像。利用条件は未確認のため出典を記録", Classification: "inventory", InventoryCat: "機材"},
	{Title: "Low Poly Rocks", Status: "provisional", OfficialName: "Low Poly Rocks Pack", Maker: "Studio", ProductURL: "https://store.example/rocks", ImageURL: "https://store.example/rocks.png", Classification: "digital_asset", AssetKind: "asset", LicenseType: "seat"},
	{Title: "よく分からない箱", Status: "unset", Classification: ""},
	{Title: "HDMIケーブル", Status: "unset", Classification: "inventory", InventoryCat: "機材"}, // 特定できなくても分類が決まっているものは台帳の品名のまま登録
	{Title: "配布資料印刷費", Status: "identified", Classification: "expense_only", ProductURL: "https://print.example/"},
	{Title: "台帳に無い品名", Status: "identified", Classification: "inventory", InventoryCat: "機材"},
}

// dry-runは何も書かず、画像のファイルも残さない。applyで反映し、再実行しても二重に登録しない。会計上の事実は変わらない。
func TestApplyEnrichment(t *testing.T) {
	pool, ms, dir := setup(t)
	ctx := context.Background()
	ff := &fakeFetcher{png: tinyPNG(), fail: map[string]bool{}}
	before := count(t, pool, `SELECT sum(planned_total_yen)::int FROM expense_requests`)

	rep, err := enrichapply.Run(ctx, pool, ms, ff, entries, enrichapply.Options{AsLoginID: "root"}) // dry-run
	if err != nil || rep.Applied || rep.InventoryCreated == 0 {
		t.Fatalf("dry-run: %+v %v", rep, err)
	}
	if count(t, pool, `SELECT count(*) FROM inventory_items`) != 0 || count(t, pool, `SELECT count(*) FROM digital_assets`) != 0 || count(t, pool, `SELECT count(*) FROM media_assets`) != 0 {
		t.Fatal("dry-runで書き込まれた")
	}
	if files, _ := os.ReadDir(dir); len(files) > 0 {
		keys, _, _ := ms.Keys()
		if len(keys) != 0 {
			t.Errorf("dry-runで画像のファイルが残った: %v", keys)
		}
	}

	rep, err = enrichapply.Run(ctx, pool, ms, ff, entries, enrichapply.Options{AsLoginID: "root", Apply: true})
	if err != nil || !rep.Applied {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	// モニター2行（数量2と1）→ 物品1つ（総数3）。同じ品名の複数の購入は1つの物品に数量を足す。HDMIは台帳の品名のまま
	if n := count(t, pool, `SELECT count(*) FROM inventory_items`); n != 2 {
		t.Errorf("物品の数: %d", n)
	}
	var name, desc, cat string
	var total int
	if err := pool.QueryRow(ctx, `SELECT name, description, category, total_quantity FROM inventory_items WHERE name='テストモニター 27型'`).Scan(&name, &desc, &cat, &total); err != nil {
		t.Fatal(err)
	}
	if total != 3 || cat != "機材" || !strings.Contains(desc, "https://maker.example/p/1") || !strings.Contains(desc, "未確認") {
		t.Errorf("物品: %d %q %q", total, cat, desc)
	}
	if count(t, pool, `SELECT count(*) FROM inventory_items WHERE name='HDMIケーブル' AND total_quantity=1`) != 1 {
		t.Error("特定できないが分類済みのものを台帳の品名で登録していない")
	}
	if count(t, pool, `SELECT count(*) FROM expense_inventory_links`) != 3 || count(t, pool, `SELECT count(*) FROM inventory_adjustments`) != 3 {
		t.Error("申請と物品の対応・数量の調整の履歴")
	}
	// 画像は保存され、物品のメイン画像になり、申請にも出典つきで紐付く。デジタルアセットにも
	if count(t, pool, `SELECT count(*) FROM inventory_item_images`) != 1 || count(t, pool, `SELECT count(*) FROM inventory_items WHERE cover_media_id IS NOT NULL`) != 1 {
		t.Error("物品の画像")
	}
	if count(t, pool, `SELECT count(*) FROM expense_requests WHERE title='27インチ モニター' AND image_media_id IS NOT NULL AND image_source_url='https://maker.example/p/1' AND image_note LIKE '%利用条件%'`) != 2 {
		t.Error("申請の画像と出典")
	}
	if count(t, pool, `SELECT count(*) FROM digital_assets WHERE name='Low Poly Rocks Pack' AND vendor='Studio' AND license_type='seat' AND enrichment_status='provisional' AND image_media_id IS NOT NULL AND price_yen=649`) != 1 {
		t.Error("デジタルアセット")
	}
	// 会計上の事実は変わらない。分類・補完の状態・履歴
	if after := count(t, pool, `SELECT sum(planned_total_yen)::int FROM expense_requests`); after != before {
		t.Errorf("金額が変わった: %d → %d", before, after)
	}
	if count(t, pool, `SELECT count(*) FROM expense_requests WHERE title='配布資料印刷費' AND classification='expense_only' AND url='https://print.example/'`) != 1 || count(t, pool, `SELECT count(*) FROM expense_requests WHERE title='よく分からない箱' AND classification IS NULL AND enrichment_status IS NULL`) != 1 {
		t.Error("分類・未設定の扱い")
	}
	if count(t, pool, `SELECT count(*) FROM expense_history WHERE action='enrich'`) != 5 {
		t.Errorf("履歴: %d", count(t, pool, `SELECT count(*) FROM expense_history WHERE action='enrich'`))
	}
	// 再実行しても二重に登録しない（物品の総数・アセットの数が変わらない）
	rep, err = enrichapply.Run(ctx, pool, ms, ff, entries, enrichapply.Options{AsLoginID: "root", Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM inventory_items`) != 2 || count(t, pool, `SELECT sum(total_quantity)::int FROM inventory_items`) != 4 || count(t, pool, `SELECT count(*) FROM digital_assets`) != 1 {
		t.Errorf("二重に登録された: %+v", rep)
	}
}

// 画像を取得できなくても登録は止まらない。管理者でないユーザーでは実行できない。既存の物品と名前が似ていれば、そこへ数量を足す。
func TestApplyEnrichmentFailuresAndExistingItem(t *testing.T) {
	pool, ms, _ := setup(t)
	ctx := context.Background()
	ff := &fakeFetcher{png: tinyPNG(), fail: map[string]bool{"https://maker.example/p/1.png": true}}
	if _, err := enrichapply.Run(ctx, pool, ms, ff, entries, enrichapply.Options{AsLoginID: "member", Apply: true}); err == nil {
		t.Error("管理者でないユーザーで反映できた")
	}
	var invCat string
	_ = pool.QueryRow(ctx, `SELECT id::text FROM inventory_categories WHERE name='機材'`).Scan(&invCat)
	if _, err := pool.Exec(ctx, `INSERT INTO inventory_items (name, description, category, category_id, location, mode, total_quantity) VALUES ('テストモニター 27型 （予備）', '', '機材', $1::uuid, '部室', 'quantity', 5)`, invCat); err != nil {
		t.Fatal(err)
	}
	rep, err := enrichapply.Run(ctx, pool, ms, ff, entries, enrichapply.Options{AsLoginID: "root", Apply: true})
	if err != nil || !rep.Applied || rep.ImagesFailed != 1 {
		t.Fatalf("画像の失敗: %+v %v", rep, err)
	}
	var total int
	_ = pool.QueryRow(ctx, `SELECT total_quantity FROM inventory_items WHERE name LIKE 'テストモニター 27型%' ORDER BY created_at LIMIT 1`).Scan(&total)
	if total != 8 { // 既存5 + 2 + 1
		t.Errorf("既存の物品へ数量が足されていない: %d", total)
	}
	if count(t, pool, `SELECT count(*) FROM inventory_items WHERE name='テストモニター 27型'`) != 0 {
		t.Error("既存の物品があるのに新規作成した")
	}
	if !errors.Is(safefetch.ErrFetch, safefetch.ErrFetch) {
		t.Fatal()
	}
}
