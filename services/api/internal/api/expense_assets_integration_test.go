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

	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
)

func (e *env) post(a actor, path, body string) (int, map[string]any) {
	rec := e.as(a, "POST", path, body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// 分類の提案・登録の準備→受領後に物品管理へ登録。重複登録の防止・既存の物品への数量追加・受領の確認。
func TestRegisterInventoryFromExpense(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	// 既存の物品（重複の候補になる）
	var invCat string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM inventory_categories WHERE name='機材'`).Scan(&invCat)
	if rec := e.as(root, "POST", "/inventory/items", `{"name":"27インチ モニター","description":"","categoryId":"`+invCat+`","location":"部室","mode":"quantity","totalQuantity":2}`); rec.Code != 201 {
		t.Fatalf("既存の物品: %d %s", rec.Code, rec.Body)
	}
	var existing string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM inventory_items WHERE name='27インチ モニター'`).Scan(&existing)
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"27インチ モニター","quantity":3,"unitPriceYen":20000,"reason":"展示用","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	// 管理者の画面に、分類の提案と重複の候補が出る（メンバーには出ない）
	rec := e.as(root, "GET", "/expense/requests/"+r.ID, "")
	var d struct {
		Classification struct {
			Suggestion struct{ Kind string }
			Duplicates []struct{ ItemID, Name string }
		}
	}
	decode(t, rec, &d)
	if d.Classification.Suggestion.Kind != "inventory" || len(d.Classification.Duplicates) != 1 || d.Classification.Duplicates[0].ItemID != existing {
		t.Errorf("提案・重複の候補: %+v", d.Classification)
	}
	if rec := e.as(alice, "GET", "/expense/requests/"+r.ID, ""); strings.Contains(rec.Body.String(), "duplicates") {
		t.Error("メンバーに分類の情報が出ている")
	}
	// 承認時に「登録の準備」を決める。メンバーは分類できない
	if code, _ := e.post(bob, "/expense/requests/"+r.ID+"/classify", `{"kind":"inventory"}`); code != 403 {
		t.Errorf("メンバーが分類できた: %d", code)
	}
	if code, out := e.post(root, "/expense/requests/"+r.ID+"/classify", `{"kind":"inventory","plan":{"name":"27インチ モニター","categoryId":"`+invCat+`","quantity":3,"location":"部室"}}`); code != 200 {
		t.Fatalf("分類: %d %v", code, out)
	}
	// 購入報告の前、または受領の確認なしでは登録できない（貸出可能になるのは受領の確認後）
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/register-inventory", `{"received":true}`); code != 409 {
		t.Errorf("購入報告の前に登録できた: %d", code)
	}
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":60000,"purchasedOn":"2026-11-02"}`)
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/register-inventory", `{"received":false}`); code != 422 {
		t.Errorf("受領の確認なしで登録できた: %d", code)
	}
	// 既存の物品へ数量を追加（新規作成と区別）。総数2→5、調整の履歴が残る
	code, out := e.post(root, "/expense/requests/"+r.ID+"/register-inventory", `{"received":true,"existingItemId":"`+existing+`"}`)
	if code != 201 || out["kind"] != "added" || out["quantity"] != float64(3) {
		t.Fatalf("追加: %d %v", code, out)
	}
	var total int
	_ = e.pool.QueryRow(context.Background(), `SELECT total_quantity FROM inventory_items WHERE id=$1`, existing).Scan(&total)
	var adj int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM inventory_adjustments WHERE item_id=$1 AND reason LIKE '購入申請 E-%'`, existing).Scan(&adj)
	if total != 5 || adj != 1 {
		t.Errorf("総数 %d・調整履歴 %d", total, adj)
	}
	// 二重に登録できない（数量が重ねて増えない）
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/register-inventory", `{"received":true}`); code != 409 {
		t.Errorf("二重登録: %d", code)
	}
	_ = e.pool.QueryRow(context.Background(), `SELECT total_quantity FROM inventory_items WHERE id=$1`, existing).Scan(&total)
	if total != 5 {
		t.Errorf("二重登録で数量が増えた: %d", total)
	}
	// 新しい物品の作成（準備の内容が既定になる）
	_, r2 := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"HDMIケーブル 2m","quantity":4,"unitPriceYen":800,"reason":"展示","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, r2.ID, `{"to":"submitted"}`)
	e.exTransition(root, r2.ID, `{"to":"approved"}`)
	e.post(root, "/expense/requests/"+r2.ID+"/classify", `{"kind":"inventory","plan":{"name":"HDMIケーブル 2m","categoryId":"`+invCat+`","quantity":4,"location":"棚A"}}`)
	e.exTransition(alice, r2.ID, `{"to":"purchased","actualYen":3200,"purchasedOn":"2026-11-03"}`)
	code, out = e.post(root, "/expense/requests/"+r2.ID+"/register-inventory", `{"received":true}`)
	if code != 201 || out["kind"] != "created" {
		t.Fatalf("新規: %d %v", code, out)
	}
	var name, loc string
	var qty int
	_ = e.pool.QueryRow(context.Background(), `SELECT name, location, total_quantity FROM inventory_items WHERE id=$1`, out["itemId"]).Scan(&name, &loc, &qty)
	if name != "HDMIケーブル 2m" || loc != "棚A" || qty != 4 {
		t.Errorf("新規の物品: %q %q %d", name, loc, qty)
	}
	// 個体管理の物品には追加できない
	e.as(root, "POST", "/inventory/items", `{"name":"カメラ","categoryId":"`+invCat+`","mode":"individual","totalQuantity":0}`)
	var indiv string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM inventory_items WHERE name='カメラ'`).Scan(&indiv)
	_, r3 := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"カメラ","quantity":1,"unitPriceYen":9000,"reason":"展示","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, r3.ID, `{"to":"submitted"}`)
	e.exTransition(root, r3.ID, `{"to":"approved"}`)
	e.exTransition(alice, r3.ID, `{"to":"purchased","actualYen":9000,"purchasedOn":"2026-11-04"}`)
	if code, _ := e.post(root, "/expense/requests/"+r3.ID+"/register-inventory", `{"received":true,"existingItemId":"`+indiv+`"}`); code != 409 {
		t.Errorf("個体管理への追加: %d", code)
	}
	// 登録済みの申請の分類は変えられない
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/classify", `{"kind":"digital_asset"}`); code != 409 {
		t.Errorf("登録済みの分類変更: %d", code)
	}
}

// デジタルアセット: 申請からの登録（二重登録なし・ライセンス形態は確認できなければunknown）・一覧はメンバーも見られる・利用可能人数を超える登録は拒否。
func TestDigitalAssets(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"work","categoryId":"%s","projectId":"%s","title":"Low Poly Rocks","vendor":"Unity Asset Store","url":"https://assetstore.example.invalid/x","quantity":1,"unitPriceYen":3000,"reason":"背景用","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/register-asset", `{"received":true}`); code != 409 {
		t.Errorf("購入報告の前に登録できた: %d", code)
	}
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":2800,"purchasedOn":"2026-11-05"}`)
	if code, _ := e.post(bob, "/expense/requests/"+r.ID+"/register-asset", `{"received":true}`); code != 403 {
		t.Errorf("メンバーが登録できた: %d", code)
	}
	code, out := e.post(root, "/expense/requests/"+r.ID+"/register-asset", `{"received":true,"seats":2}`)
	if code != 201 || out["licenseType"] != "unknown" || out["priceYen"] != float64(2800) || out["name"] != "Low Poly Rocks" || out["purchasedOn"] != "2026-11-05" || out["kind"] != "asset" {
		t.Fatalf("登録: %d %v", code, out)
	}
	if code, _ := e.post(root, "/expense/requests/"+r.ID+"/register-asset", `{"received":true}`); code != 409 {
		t.Errorf("二重登録: %d", code)
	}
	assetID := out["id"].(string)
	// メンバーも一覧を見られる（秘密は保存していない）。管理者は編集・利用者の設定ができ、利用可能人数を超えると拒否
	rec := e.as(bob, "GET", "/assets", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Low Poly Rocks") || strings.Contains(strings.ToLower(rec.Body.String()), "licensekey") {
		t.Errorf("一覧: %d %s", rec.Code, rec.Body)
	}
	var aliceID, bobID, rootID string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM users WHERE login_id='alice'`).Scan(&aliceID)
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM users WHERE login_id='bob'`).Scan(&bobID)
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM users WHERE login_id='root'`).Scan(&rootID)
	put := func(a actor, body string) int {
		return e.as(a, "PUT", "/assets/"+assetID+"/users", body).Code
	}
	if put(bob, `{"users":[]}`) != 403 {
		t.Error("メンバーが利用者を設定できた")
	}
	if c := put(root, fmt.Sprintf(`{"users":[{"userId":"%s","projectId":"%s"},{"userId":"%s"},{"userId":"%s"}]}`, aliceID, proj, bobID, rootID)); c != 422 {
		t.Errorf("利用可能人数（2）を超える登録: %d", c)
	}
	if c := put(root, fmt.Sprintf(`{"users":[{"userId":"%s","projectId":"%s"},{"userId":"%s"}]}`, aliceID, proj, bobID)); c != 200 {
		t.Errorf("利用者の設定: %d", c)
	}
	rec = e.as(bob, "GET", "/assets/"+assetID, "")
	var d struct {
		UserCount int
		Users     []struct{ DisplayName, ProjectName string }
	}
	decode(t, rec, &d)
	if rec.Code != 200 || d.UserCount != 2 || len(d.Users) != 2 {
		t.Errorf("詳細: %d %+v", rec.Code, d)
	}
	// 管理者による編集（ライセンス形態の確定・契約期限）。不正な値は拒否
	patch := e.as(root, "PATCH", "/assets/"+assetID, `{"name":"Low Poly Rocks","kind":"asset","licenseType":"personal","seats":1,"expiresOn":"2027-11-05","autoRenew":false}`)
	if patch.Code != 200 {
		t.Errorf("編集: %d %s", patch.Code, patch.Body)
	}
	for name, body := range map[string]string{"形態": `{"name":"x","kind":"asset","licenseType":"free-for-all"}`, "URL": `{"name":"x","kind":"asset","licenseType":"unknown","url":"javascript:1"}`, "人数": `{"name":"x","kind":"asset","licenseType":"seat","seats":0}`} {
		if rec := e.as(root, "POST", "/assets", body); rec.Code != 422 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := e.as(root, "POST", "/assets", `{"name":"Adobe Creative Cloud","kind":"subscription","vendor":"Adobe","licenseType":"subscription","seats":3,"expiresOn":"2027-04-01","autoRenew":true}`); rec.Code != 201 {
		t.Errorf("手動の登録: %d %s", rec.Code, rec.Body)
	}
}

// 購入申請の商品画像: サーバーがSSRF対策つきで取得して保存し、出典を記録する。申請者と管理者だけ。差し替え・削除できる。
func TestRequestProductImage(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	st, err := media.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e.media = st
	im := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for x := 0; x < 32; x++ {
		for y := 0; y < 32; y++ {
			im.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 8), 90, 255})
		}
	}
	var pngb bytes.Buffer
	_ = png.Encode(&pngb, im)
	e.fetcher = &fakeFetcher{res: safefetch.Result{FinalURL: "https://maker.example/a.png", ContentType: "image/png", Body: pngb.Bytes()}}
	e.h = e.build()
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"ケーブル","quantity":1,"unitPriceYen":900,"reason":"展示","receiptConfirmed":true}`, cat, proj))
	put := func(a actor, body string) (int, map[string]any) {
		rec := e.as(a, "PUT", "/expense/requests/"+r.ID+"/image", body)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, _ := put(bob, `{"sourceUrl":"https://maker.example/a.png"}`); code != 403 {
		t.Errorf("他人が保存できた: %d", code)
	}
	if code, _ := put(alice, `{"sourceUrl":"http://169.254.169.254/x.png"}`); code != 422 {
		t.Errorf("内部URL: %d", code)
	}
	if code, _ := put(alice, `{"sourceUrl":"javascript:1"}`); code != 422 {
		t.Errorf("不正なURL: %d", code)
	}
	code, out := put(alice, `{"sourceUrl":"https://maker.example/a.png","pageUrl":"https://maker.example/p/1","note":"メーカー公式の画像。利用条件は未確認"}`)
	if code != 200 || out["imageMediaId"] == "" || out["imageSourceUrl"] != "https://maker.example/p/1" || !strings.Contains(fmt.Sprint(out["imageNote"]), "利用条件") {
		t.Fatalf("保存: %d %v", code, out)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM media_assets WHERE id=$1 AND purpose='inventory'`, out["imageMediaId"]).Scan(&n)
	if n != 1 {
		t.Error("画像が保存されていない")
	}
	// 管理者も差し替え・削除できる
	if code, _ := put(root, `{"sourceUrl":"https://maker.example/b.png"}`); code != 200 {
		t.Errorf("管理者の差し替え: %d", code)
	}
	if rec := e.as(root, "DELETE", "/expense/requests/"+r.ID+"/image", ""); rec.Code != 200 || strings.Contains(rec.Body.String(), `"imageMediaId":"0`) {
		t.Errorf("削除: %d %s", rec.Code, rec.Body)
	}
	var mid *string
	_ = e.pool.QueryRow(context.Background(), `SELECT image_media_id::text FROM expense_requests WHERE id=$1`, r.ID).Scan(&mid)
	if mid != nil {
		t.Errorf("紐付けが残っている: %v", *mid)
	}
}

// 申請に保存した商品画像は、新しい物品の写真に引き継がれる。デジタルアセットの画像・補完状態がAPIで返る。
func TestRegisterCarriesImageAndAssetViewShowsImage(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	st, err := media.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e.media = st
	im := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for x := 0; x < 24; x++ {
		for y := 0; y < 24; y++ {
			im.Set(x, y, color.RGBA{uint8(x * 10), uint8(y * 10), 60, 255})
		}
	}
	var pngb bytes.Buffer
	_ = png.Encode(&pngb, im)
	e.fetcher = &fakeFetcher{res: safefetch.Result{FinalURL: "https://maker.example/a.png", ContentType: "image/png", Body: pngb.Bytes()}}
	e.h = e.build()
	var invCat string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM inventory_categories WHERE name='機材'`).Scan(&invCat)
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"モニター","quantity":1,"unitPriceYen":9000,"reason":"展示","receiptConfirmed":true}`, cat, proj))
	rec := e.as(alice, "PUT", "/expense/requests/"+r.ID+"/image", `{"sourceUrl":"https://maker.example/a.png","pageUrl":"https://maker.example/p","note":"公式画像"}`)
	if rec.Code != 200 {
		t.Fatalf("画像の保存: %d %s", rec.Code, rec.Body)
	}
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":9000,"purchasedOn":"2026-11-05"}`)
	e.post(root, "/expense/requests/"+r.ID+"/classify", `{"kind":"inventory","plan":{"name":"モニター","categoryId":"`+invCat+`","quantity":1}}`)
	code, out := e.post(root, "/expense/requests/"+r.ID+"/register-inventory", `{"received":true}`)
	if code != 201 {
		t.Fatalf("登録: %d %v", code, out)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM inventory_items i JOIN inventory_item_images x ON x.item_id=i.id WHERE i.id=$1 AND i.cover_media_id = x.media_id`, out["itemId"]).Scan(&n)
	if n != 1 {
		t.Errorf("申請の画像が物品の写真に引き継がれていない: %d", n)
	}
	// 物品の写真は、メンバーも表示できる（既存の仕組み: 物品のメイン画像）
	var mid string
	_ = e.pool.QueryRow(context.Background(), `SELECT cover_media_id::text FROM inventory_items WHERE id=$1`, out["itemId"]).Scan(&mid)
	if rec := e.as(bob, "GET", "/media/"+mid, ""); rec.Code != 200 {
		t.Errorf("メンバーが物品の写真を表示できない: %d", rec.Code)
	}
	// デジタルアセット: 画像・補完状態が返り、メンバーも画像を表示できる
	var uid string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM users WHERE login_id='alice'`).Scan(&uid)
	_, e2 := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"work","categoryId":"%s","projectId":"%s","title":"素材","quantity":1,"unitPriceYen":500,"reason":"制作","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, e2.ID, `{"to":"submitted"}`)
	e.exTransition(root, e2.ID, `{"to":"approved"}`)
	e.exTransition(alice, e2.ID, `{"to":"purchased","actualYen":500,"purchasedOn":"2026-11-06"}`)
	_, a := e.post(root, "/expense/requests/"+e2.ID+"/register-asset", `{"received":true}`)
	aid := a["id"].(string)
	e.pool.Exec(context.Background(), `UPDATE media_assets SET purpose='inventory' WHERE id=$1`, mid)
	e.pool.Exec(context.Background(), `UPDATE digital_assets SET image_media_id=$2::uuid, image_source_url='https://maker.example/p', image_note='公式', enrichment_status='provisional' WHERE id=$1`, aid, mid)
	rec = e.as(bob, "GET", "/assets/"+aid, "")
	var d struct{ ImageMediaID, ImageSourceURL, EnrichmentStatus string }
	decode(t, rec, &d)
	if rec.Code != 200 || d.ImageMediaID != mid || d.ImageSourceURL != "https://maker.example/p" || d.EnrichmentStatus != "provisional" {
		t.Errorf("アセットの画像・補完状態: %d %+v", rec.Code, d)
	}
	if !strings.Contains(e.as(bob, "GET", "/assets", "").Body.String(), `"enrichmentStatus":"provisional"`) {
		t.Error("一覧に補完状態が出ない")
	}
	_ = uid
}
