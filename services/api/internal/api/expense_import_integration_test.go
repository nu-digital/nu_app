//go:build integration

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/nu-digital/nu_app/services/api/internal/assist"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
)

const ledgerCSV = "0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考\n" +
	"DiscordNitro,物品,ゆらら,購入済,精算済,1050,1,1050,サーバー機能,,,,\n" +
	"traP TechBook 3,物品,ゆらら,購入済,未精算,500,1,500,参考,,,,\n" +
	"配布資料印刷費,印刷,たこ,購入済,未精算,1000,1,1000,説明,,,,\n"

func importBody(kind, mode, csv string, extra string) string {
	b, _ := json.Marshal(csv)
	return fmt.Sprintf(`{"kind":"%s","mode":"%s","csv":%s,"year":"2026年度"%s}`, kind, mode, string(b), extra)
}

// runJob はジョブを開始して、終わる（running以外になる）まで待つ。
func runJob(t *testing.T, e *env, a actor, body string) (int, map[string]any) {
	t.Helper()
	rec := e.as(a, "POST", "/expense/imports", body)
	var start map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &start)
	if rec.Code != 202 {
		return rec.Code, start
	}
	id := start["id"].(string)
	for i := 0; i < 600; i++ {
		r := e.as(a, "GET", "/expense/imports/"+id, "")
		var j map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &j)
		if j["status"] != "running" {
			return 202, j
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("ジョブが終わらない")
	return 0, nil
}

func countReq(t *testing.T, e *env) int {
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_requests`).Scan(&n)
	return n
}

// 台帳の取り込みジョブ: dry-runは書かない・applyはdry-run済みの入力だけ・autoは問題が無ければ反映／あれば保留・再実行しても重複しない・権限。
func TestLedgerImportJobModes(t *testing.T) {
	e, alice, _, root, _, _, _ := exSetup(t)
	// メンバーは使えない
	if code, _ := runJob(t, e, alice, importBody("ledger", "dry_run", ledgerCSV, "")); code != 403 {
		t.Errorf("メンバーが取り込める: %d", code)
	}
	code, j := runJob(t, e, root, importBody("ledger", "dry_run", ledgerCSV, ""))
	rep, _ := j["report"].(map[string]any)
	if code != 202 || j["status"] != "done" || rep["created"] != float64(3) || rep["purchasedYen"] != float64(2550) || rep["unsettledYen"] != float64(1500) || countReq(t, e) != 0 {
		t.Fatalf("dry-run: %d %v（申請 %d）", code, j, countReq(t, e))
	}
	// dry-runしていない入力のapplyは拒否。dry-run済みの入力ならapplyできる
	if code, _ := runJob(t, e, root, importBody("ledger", "apply", ledgerCSV+"x,物品,ゆらら,購入済,精算済,1,1,1,,,,,\n", "")); code != 409 {
		t.Errorf("dry-runしていない入力のapply: %d", code)
	}
	code, j = runJob(t, e, root, importBody("ledger", "apply", ledgerCSV, ""))
	rep, _ = j["report"].(map[string]any)
	if code != 202 || j["status"] != "done" || rep["applied"] != true || countReq(t, e) != 3 {
		t.Fatalf("apply: %d %v", code, j)
	}
	// 再実行しても重複しない（auto）
	code, j = runJob(t, e, root, importBody("ledger", "auto", ledgerCSV, ""))
	rep, _ = j["report"].(map[string]any)
	if j["status"] != "done" || rep["created"] != float64(0) || rep["skipped"] != float64(3) || countReq(t, e) != 3 {
		t.Errorf("再実行で重複: %v", j)
	}
	// 期待する購入済額と違えば、反映せず保留（金額の不整合）
	bad := ledgerCSV + "別の品,物品,ゆらら,購入済,精算済,100,1,100,,,,,\n"
	code, j = runJob(t, e, root, importBody("ledger", "auto", bad, `,"expectPurchasedYen":1`))
	rep, _ = j["report"].(map[string]any)
	if j["status"] != "held" || rep["problems"] == float64(0) || countReq(t, e) != 3 {
		t.Errorf("不整合は保留: %v（申請 %d）", j, countReq(t, e))
	}
	// 入力途中の行（購入状況が空）は、除外しない設定だと保留。除外する設定なら取り込める
	partial := ledgerCSV + "入力途中,印刷,,,,,,,理由だけ,,,,\n"
	_, j = runJob(t, e, root, importBody("ledger", "auto", partial, ""))
	if j["status"] != "held" || countReq(t, e) != 3 {
		t.Errorf("入力途中の行で保留にならない: %v", j)
	}
	_, j = runJob(t, e, root, importBody("ledger", "auto", partial, `,"skipBlankStatus":true`))
	rep, _ = j["report"].(map[string]any)
	if j["status"] != "done" || fmt.Sprint(rep["blankStatusLines"]) != "[5]" {
		t.Errorf("除外して取り込み: %v", j)
	}
}

// 未登録の購入者は名前のまま取り込み、集計に含まれる。あとから一括で紐付け・解除できる。次の取り込みは別名を使う。停止したアカウントでも未精算が追える。
func TestLegacyBuyersLinkingLifecycle(t *testing.T) {
	e, alice, bob, root, _, _, _ := exSetup(t)
	if _, j := runJob(t, e, root, importBody("ledger", "auto", ledgerCSV, "")); j["status"] != "done" {
		t.Fatalf("取り込み: %v", j)
	}
	// 未紐付けでも、予算・支出・未精算の集計に含まれる
	sumOf := func() (int64, int64) {
		var s struct{ PurchasedYen, UnsettledYen int64 }
		decode(t, e.as(root, "GET", "/expense/summary", ""), &s)
		return s.PurchasedYen, s.UnsettledYen
	}
	if p, u := sumOf(); p != 2550 || u != 1500 {
		t.Fatalf("未紐付けの集計: %d %d", p, u)
	}
	var list struct {
		Buyers []struct {
			Name                              string
			Linked                            bool
			Count, PurchasedYen, UnsettledYen int64
			Candidates                        []struct{ LoginID string }
		}
		Members []struct{ ID, LoginID string }
	}
	decode(t, e.as(root, "GET", "/expense/legacy-buyers", ""), &list)
	if len(list.Buyers) != 2 || list.Buyers[0].Name != "たこ" && list.Buyers[0].Name != "ゆらら" {
		t.Fatalf("購入者の一覧: %+v", list.Buyers)
	}
	var aliceID string
	for _, m := range list.Members {
		if m.LoginID == "alice" {
			aliceID = m.ID
		}
	}
	if code, _ := e.post(bob, "/expense/legacy-buyers/link", fmt.Sprintf(`{"name":"ゆらら","userId":"%s"}`, aliceID)); code != 403 {
		t.Errorf("メンバーが紐付けできた: %d", code)
	}
	// 一括で紐付け（2件）。aliceは自分の購入履歴として見える。集計は変わらない
	if code, out := e.post(root, "/expense/legacy-buyers/link", fmt.Sprintf(`{"name":"ゆらら","userId":"%s"}`, aliceID)); code != 200 || out["linked"] != float64(2) {
		t.Fatalf("一括の紐付け: %d %v", code, out)
	}
	var mine struct{ Items []struct{ Title string } }
	decode(t, e.as(alice, "GET", "/expense/requests", ""), &mine)
	if len(mine.Items) != 2 {
		t.Errorf("紐付け後に自分の購入履歴が見えない: %+v", mine)
	}
	if p, u := sumOf(); p != 2550 || u != 1500 {
		t.Errorf("紐付けで集計が変わった: %d %d", p, u)
	}
	// 次の取り込みは別名を使う: 同じ購入者の新しい行が、自動で紐付く
	more := ledgerCSV + "新しい物,物品,ゆらら,購入済,精算済,300,1,300,,,,,\n"
	if _, j := runJob(t, e, root, importBody("ledger", "auto", more, "")); j["status"] != "done" {
		t.Fatalf("追加の取り込み: %v", j)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_requests WHERE title='新しい物' AND requester_id IS NOT NULL`).Scan(&n)
	if n != 1 {
		t.Error("別名が次の取り込みで使われない")
	}
	// 卒業・退団（アカウントの停止）しても、未精算の購入者別の一覧で追える
	e.pool.Exec(context.Background(), `UPDATE users SET status='disabled', disabled_at=now() WHERE id=$1`, aliceID)
	var un struct {
		Items []struct {
			UserStatus, LegacyName string
			UnsettledYen           int64
		}
		TotalUnsettledYen int64
	}
	decode(t, e.as(root, "GET", "/expense/unsettled", ""), &un)
	if un.TotalUnsettledYen != 1500 || len(un.Items) != 2 {
		t.Fatalf("未精算の購入者別: %+v", un)
	}
	foundDisabled, foundUnlinked := false, false
	for _, it := range un.Items {
		if it.UserStatus == "disabled" && it.UnsettledYen == 500 {
			foundDisabled = true
		}
		if it.UserStatus == "" && it.LegacyName == "たこ" && it.UnsettledYen == 1000 {
			foundUnlinked = true
		}
	}
	if !foundDisabled || !foundUnlinked {
		t.Errorf("停止中のアカウント・未紐付けが一覧に出ない: %+v", un.Items)
	}
	// 紐付けの解除（取り違えの訂正）。購入履歴は購入者名のまま残る
	if code, out := e.post(root, "/expense/legacy-buyers/unlink", `{"name":"ゆらら"}`); code != 200 || out["unlinked"] != float64(3) {
		t.Errorf("解除: %d %v", code, out)
	}
	if p, u := sumOf(); p != 2850 || u != 1500 {
		t.Errorf("解除で集計が変わった: %d %d", p, u)
	}
	var hist int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_history WHERE action IN ('link_buyer','unlink_buyer')`).Scan(&hist)
	if hist != 2+3 {
		t.Errorf("履歴: %d", hist)
	}
}

// 商品情報の取り込みジョブ: 同梱の調査結果を、取り込み済みの申請に反映する（dry-run→apply）。画像は偽の取得先。
func TestEnrichmentImportJob(t *testing.T) {
	e, _, _, root, _, _, _ := exSetup(t)
	st, err := media.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e.media = st
	im := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for x := 0; x < 20; x++ {
		for y := 0; y < 20; y++ {
			im.Set(x, y, color.RGBA{uint8(x * 12), uint8(y * 12), 70, 255})
		}
	}
	var pngb bytes.Buffer
	_ = png.Encode(&pngb, im)
	e.fetcher = &fakeFetcher{res: safefetch.Result{FinalURL: "https://x.example/a.png", ContentType: "image/png", Body: pngb.Bytes()}}
	e.h = e.build()
	if _, j := runJob(t, e, root, importBody("ledger", "auto", ledgerCSV, "")); j["status"] != "done" {
		t.Fatalf("取り込み: %v", j)
	}
	// applyはdry-runの後だけ
	if code, _ := runJob(t, e, root, `{"kind":"enrichment","mode":"apply"}`); code != 409 {
		t.Errorf("dry-runの前のapply: %d", code)
	}
	_, j := runJob(t, e, root, `{"kind":"enrichment","mode":"dry_run"}`)
	rep, _ := j["report"].(map[string]any)
	if j["status"] != "done" || rep["entries"] != float64(63) || rep["requestsUpdated"] == float64(0) {
		t.Fatalf("dry-run: %v", j)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM inventory_items`).Scan(&n)
	if n != 0 {
		t.Fatal("dry-runで物品が作られた")
	}
	_, j = runJob(t, e, root, `{"kind":"enrichment","mode":"auto"}`)
	rep, _ = j["report"].(map[string]any)
	if j["status"] != "done" || rep["applied"] != true {
		t.Fatalf("auto: %v", j)
	}
	var assets, imgs int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM digital_assets`).Scan(&assets)
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_requests WHERE image_media_id IS NOT NULL`).Scan(&imgs)
	if assets != 1 || imgs == 0 {
		t.Errorf("反映の結果: アセット %d・画像つき申請 %d", assets, imgs)
	}
	// 再実行しても二重に登録しない
	before := assets
	runJob(t, e, root, `{"kind":"enrichment","mode":"auto"}`)
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM digital_assets`).Scan(&assets)
	if assets != before {
		t.Errorf("二重に登録された: %d → %d", before, assets)
	}
	if !strings.Contains(fmt.Sprint(rep), "entries") {
		t.Error("報告にentriesがない")
	}
}

type fakeFinder struct {
	calls int
	found map[string]string // 商品名 → 画像URL（無ければ見つからない）
}

func (f *fakeFinder) Complete(context.Context, assist.Request) (assist.Response, error) {
	return assist.Response{}, nil
}
func (f *fakeFinder) FindProductImage(_ context.Context, name, _ string) (assist.ImageCandidate, assist.Usage, string, error) {
	f.calls++
	u := assist.Usage{InputTokens: 1000, OutputTokens: 100, WebSearches: 1}
	if url, ok := f.found[name]; ok {
		return assist.ImageCandidate{ImageURL: url, PageURL: "https://shop.example/p", Note: "公式の商品画像"}, u, "claude-sonnet-5-5", nil
	}
	return assist.ImageCandidate{}, u, "claude-sonnet-5-5", nil
}

// 画像補完ジョブ: 画像の無い物品・アセットだけに保存し、メンバーの写真は上書きしない。予算が足りなければ止まる。dry-runはAIを呼ばない。
func TestItemImagesJob(t *testing.T) {
	e, alice, _, root, _, _, _ := exSetup(t)
	st, err := media.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e.media = st
	im := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for x := 0; x < 20; x++ {
		for y := 0; y < 20; y++ {
			im.Set(x, y, color.RGBA{uint8(x * 12), uint8(y * 12), 90, 255})
		}
	}
	var pngb bytes.Buffer
	_ = png.Encode(&pngb, im)
	e.fetcher = &fakeFetcher{res: safefetch.Result{FinalURL: "https://x.example/a.png", ContentType: "image/png", Body: pngb.Bytes()}}
	ff := &fakeFinder{found: map[string]string{"画像なしの物品": "https://x.example/a.png", "アセットX": "https://x.example/a.png"}}
	e.assist = ff
	e.h = e.build()
	ctx := context.Background()
	// 画像なしの物品・メンバーの写真つきの物品・画像なしのアセット
	var noImg, withImg string
	_ = e.pool.QueryRow(ctx, `INSERT INTO inventory_items (name, category, location, mode, total_quantity) VALUES ('画像なしの物品','その他','','quantity',1) RETURNING id::text`).Scan(&noImg)
	_ = e.pool.QueryRow(ctx, `INSERT INTO inventory_items (name, category, location, mode, total_quantity) VALUES ('メンバーの写真つき','その他','','quantity',1) RETURNING id::text`).Scan(&withImg)
	var mid string
	_ = e.pool.QueryRow(ctx, `INSERT INTO media_assets (public_id, storage_key, mime_type, byte_size, width, height, sha256, purpose, uploaded_by) VALUES ('aaaaaaaaaaaaaaaaaaaaaa','ab/12345678-1234-1234-1234-123456789012.png','image/png',10,2,2,repeat('0',64),'inventory',(SELECT id FROM users LIMIT 1)) RETURNING id::text`).Scan(&mid)
	e.pool.Exec(ctx, `UPDATE inventory_items SET cover_media_id=$1::uuid WHERE id=$2::uuid`, mid, withImg)
	e.pool.Exec(ctx, `INSERT INTO digital_assets (name, kind, license_type, created_by) VALUES ('アセットX','asset','unknown',(SELECT id FROM users LIMIT 1))`)
	if code, _ := runJob(t, e, alice, `{"kind":"item_images","mode":"auto"}`); code != 403 {
		t.Errorf("メンバーが実行できた: %d", code)
	}
	// dry-run: AIを呼ばず、対象の数だけ返す
	_, j := runJob(t, e, root, `{"kind":"item_images","mode":"dry_run"}`)
	rep, _ := j["report"].(map[string]any)
	if j["status"] != "done" || rep["itemsWithoutImage"] != float64(1) || rep["assetsWithoutImage"] != float64(1) || ff.calls != 0 {
		t.Fatalf("dry-run: %v（AI呼び出し %d）", j, ff.calls)
	}
	_, j = runJob(t, e, root, `{"kind":"item_images","mode":"auto"}`)
	rep, _ = j["report"].(map[string]any)
	if j["status"] != "done" || rep["stored"] != float64(2) || ff.calls != 2 {
		t.Fatalf("実行: %v（AI呼び出し %d）", j, ff.calls)
	}
	var cover string
	_ = e.pool.QueryRow(ctx, `SELECT COALESCE(cover_media_id::text,'') FROM inventory_items WHERE id=$1::uuid`, noImg).Scan(&cover)
	var kept string
	_ = e.pool.QueryRow(ctx, `SELECT cover_media_id::text FROM inventory_items WHERE id=$1::uuid`, withImg).Scan(&kept)
	var assetImg bool
	_ = e.pool.QueryRow(ctx, `SELECT image_media_id IS NOT NULL FROM digital_assets WHERE name='アセットX'`).Scan(&assetImg)
	if cover == "" || kept != mid || !assetImg {
		t.Errorf("保存の結果: 物品 %q・メンバーの写真 %q（元 %q）・アセット %v", cover, kept, mid, assetImg)
	}
	// 使用量は合算の台帳に残る
	var n int
	var cost int64
	_ = e.pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(cost_micro_usd),0) FROM agent.api_usage WHERE purpose='expense_assist'`).Scan(&n, &cost)
	if n != 2 || cost < 20_000 {
		t.Errorf("使用量の記録: %d件 %d", n, cost)
	}
	// 再実行しても、画像があるものはAIを呼ばない
	runJob(t, e, root, `{"kind":"item_images","mode":"auto"}`)
	if ff.calls != 2 {
		t.Errorf("再実行でAIを呼んだ: %d", ff.calls)
	}
	// 予算が足りなければ止まる（合算が90%超）
	e.pool.Exec(ctx, `INSERT INTO inventory_items (name, category, location, mode, total_quantity) VALUES ('もう1つ','その他','','quantity',1)`)
	e.pool.Exec(ctx, `INSERT INTO agent.api_usage (model, purpose, input_tokens, output_tokens, cost_micro_usd) VALUES ('claude-sonnet-5-5','nul_chat',1,1,59000000)`)
	_, j = runJob(t, e, root, `{"kind":"item_images","mode":"auto"}`)
	rep, _ = j["report"].(map[string]any)
	if rep["stopped"] == nil || ff.calls != 2 {
		t.Errorf("予算超過で止まらない: %v（AI呼び出し %d）", j, ff.calls)
	}
}
