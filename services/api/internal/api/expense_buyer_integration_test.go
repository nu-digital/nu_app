//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// ライセンスの利用形態・一括割り当て・席数・購入者と管理担当者の変更履歴（#250）。
func TestAssetLicenseScopeAndBulkAssign(t *testing.T) {
	e, _, bob, root, _, _, proj := exSetup(t)
	code, out := e.post(root, "/assets", `{"name":"Toon Shader","kind":"asset","vendor":"Unity Asset Store","licenseType":"unknown"}`)
	if code != 201 || out["usageScope"] != "unconfirmed" {
		t.Fatalf("作成（既定は未確認）: %d %v", code, out)
	}
	id := out["id"].(string)
	// 未確認のアセットには一括割り当てできない
	if c, _ := e.post(root, "/assets/"+id+"/assign-members", `{"all":true}`); c != 409 {
		t.Errorf("未確認への一括割り当て: %d", c)
	}
	if c, _ := e.post(bob, "/assets/"+id+"/assign-members", `{"all":true}`); c != 403 {
		t.Errorf("メンバーの一括割り当て: %d", c)
	}
	// 不正な組み合わせ: 席数制限は人数が必須、作品限定は作品が必須
	for name, body := range map[string]string{
		"席数なし":  `{"name":"Toon Shader","kind":"asset","licenseType":"seat","usageScope":"seat_limited"}`,
		"作品なし":  `{"name":"Toon Shader","kind":"asset","licenseType":"team","usageScope":"project_only"}`,
		"不明な形態": `{"name":"Toon Shader","kind":"asset","licenseType":"team","usageScope":"everyone"}`,
	} {
		if rec := e.as(root, "PATCH", "/assets/"+id, body); rec.Code != 422 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	// 席数3の人数制限 → 有効なメンバー（alice・bob・root の3人）なら一括で入る。席が足りなければ何も変えず422
	if rec := e.as(root, "PATCH", "/assets/"+id, `{"name":"Toon Shader","kind":"asset","licenseType":"seat","seats":2,"usageScope":"seat_limited"}`); rec.Code != 200 {
		t.Fatalf("利用形態の設定: %d %s", rec.Code, rec.Body)
	}
	if c, o := e.post(root, "/assets/"+id+"/assign-members", `{"all":true}`); c != 422 {
		t.Errorf("席数を超える一括割り当て: %d %v", c, o)
	}
	if n := e.count(`SELECT count(*) FROM digital_asset_users WHERE asset_id=$1`, id); n != 0 {
		t.Fatalf("拒否したのに割り当てられた: %d", n)
	}
	if rec := e.as(root, "PATCH", "/assets/"+id, `{"name":"Toon Shader","kind":"asset","licenseType":"team","seats":10,"usageScope":"org_shared"}`); rec.Code != 200 {
		t.Fatalf("団体共有へ: %d", rec.Code)
	}
	code, out = e.post(root, "/assets/"+id+"/assign-members", `{"all":true}`)
	if code != 200 || out["added"].(float64) < 3 {
		t.Fatalf("一括割り当て: %d %v", code, out)
	}
	first := out["total"].(float64)
	// 二度目は追加なし（冪等）
	if code, out = e.post(root, "/assets/"+id+"/assign-members", `{"all":true}`); code != 200 || out["added"].(float64) != 0 || out["total"].(float64) != first {
		t.Errorf("二度目: %d %v", code, out)
	}
	var d struct {
		UsageScope     string
		SeatsRemaining *int
		UserCount      int
		History        []struct{ Field, Before, After string }
	}
	decode(t, e.as(root, "GET", "/assets/"+id, ""), &d)
	if d.UsageScope != "org_shared" || d.SeatsRemaining == nil || *d.SeatsRemaining != 10-d.UserCount || len(d.History) < 2 {
		t.Errorf("詳細: %+v", d)
	}
	// メンバーには変更履歴を見せない
	var dm struct{ History []any }
	decode(t, e.as(bob, "GET", "/assets/"+id, ""), &dm)
	if len(dm.History) != 0 {
		t.Errorf("メンバーに履歴が見える: %v", dm.History)
	}
	// 作品限定: 割り当ては対象の作品に固定される
	if rec := e.as(root, "PATCH", "/assets/"+id, fmt.Sprintf(`{"name":"Toon Shader","kind":"asset","licenseType":"team","seats":10,"usageScope":"project_only","scopeProjectId":"%s"}`, proj)); rec.Code != 200 {
		t.Fatalf("作品限定: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as(root, "PUT", "/assets/"+id+"/users", fmt.Sprintf(`{"users":[{"userId":"%s"}]}`, e.userID("bob").String())); rec.Code != 200 {
		t.Fatalf("利用者の設定: %d", rec.Code)
	}
	if n := e.count(`SELECT count(*) FROM digital_asset_users WHERE asset_id=$1 AND project_id=$2`, id, proj); n != 1 {
		t.Errorf("作品に固定されていない: %d", n)
	}
	// 一覧のカード用の情報（メンバー・作品名・席数）
	rec := e.as(bob, "GET", "/assets", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"usageScope":"project_only"`) || !strings.Contains(rec.Body.String(), `"projects":[`) {
		t.Errorf("一覧: %d %s", rec.Code, rec.Body)
	}
}

func TestChangeBuyerKeepsHistoryAndSyncsAsset(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"work","categoryId":"%s","projectId":"%s","title":"Rock Pack","vendor":"BOOTH","quantity":1,"unitPriceYen":1000,"reason":"背景","receiptConfirmed":true}`, cat, proj))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":1000,"purchasedOn":"2026-11-05"}`)
	_, a := e.post(root, "/expense/requests/"+r.ID+"/register-asset", `{"received":true}`)
	assetID := a["id"].(string)
	aliceID, bobID, rootID := e.userID("alice").String(), e.userID("bob").String(), e.userID("root").String()
	// 権限・理由必須・変更なし
	if c, _ := e.patch(bob, "/expense/requests/"+r.ID+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s","note":"x"}`, bobID)); c != 403 {
		t.Errorf("メンバーの変更: %d", c)
	}
	if c, _ := e.patch(root, "/expense/requests/"+r.ID+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s"}`, bobID)); c != 422 {
		t.Errorf("理由なし: %d", c)
	}
	if c, _ := e.patch(root, "/expense/requests/"+r.ID+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s","note":"同じ"}`, aliceID)); c != 409 {
		t.Errorf("変更なし: %d", c)
	}
	// 実際の購入者を変更し、管理担当者を別に設定 → 申請の履歴・紐付いたアセットの履歴・アセットの購入者に反映
	if c, o := e.patch(root, "/expense/requests/"+r.ID+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s","managerUserId":"%s","note":"立替えたのは別の人だった"}`, bobID, rootID)); c != 200 {
		t.Fatalf("変更: %d %v", c, o)
	}
	var reqBuyer, reqMgr string
	_ = e.pool.QueryRow(context.Background(), `SELECT requester_id::text, manager_id::text FROM expense_requests WHERE id=$1`, r.ID).Scan(&reqBuyer, &reqMgr)
	if reqBuyer != bobID || reqMgr != rootID {
		t.Errorf("申請: %s %s", reqBuyer, reqMgr)
	}
	if n := e.count(`SELECT count(*) FROM expense_history WHERE request_id=$1 AND action='change_buyer' AND note <> ''`, r.ID); n != 1 {
		t.Errorf("申請の履歴: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM asset_change_history WHERE asset_id=$1 AND field IN ('buyer','manager')`, assetID); n != 2 {
		t.Errorf("アセットの履歴: %d", n)
	}
	var detail struct {
		Buyer, Manager struct{ UserID, DisplayName string }
	}
	decode(t, e.as(root, "GET", "/assets/"+assetID, ""), &detail)
	if detail.Buyer.UserID != bobID || detail.Manager.UserID != rootID || detail.Buyer.DisplayName == "" {
		t.Errorf("アセットの購入者・管理担当者: %+v", detail)
	}
	// 申請に紐付いたアセット側から変更しても、申請と食い違わない
	if c, o := e.patch(root, "/assets/"+assetID+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s","note":"取り違え訂正"}`, aliceID)); c != 200 {
		t.Fatalf("アセット側の変更: %d %v", c, o)
	}
	_ = e.pool.QueryRow(context.Background(), `SELECT requester_id::text FROM expense_requests WHERE id=$1`, r.ID).Scan(&reqBuyer)
	if reqBuyer != aliceID {
		t.Errorf("申請が食い違った: %s", reqBuyer)
	}
	// 履歴は追記専用
	if _, err := e.pool.Exec(context.Background(), `UPDATE asset_change_history SET note='改ざん'`); err == nil {
		t.Error("アセットの変更履歴を更新できた")
	}
	// 通常の申請は購入者をアカウントなしにできない（購入者は必ずメンバー）
	if c, _ := e.patch(root, "/expense/requests/"+r.ID+"/buyer", `{"buyerUserId":"","buyerName":"田中","note":"x"}`); c != 422 {
		t.Errorf("通常の申請の未紐付け: %d", c)
	}
	// 申請に紐付かないアセットは、購入者を未紐付け（台帳の表記）にでき、あとでアカウントに紐付けられる
	_, free := e.post(root, "/assets", `{"name":"Free Font","kind":"asset","licenseType":"unknown"}`)
	fid := free["id"].(string)
	if c, o := e.patch(root, "/assets/"+fid+"/buyer", `{"buyerUserId":"","buyerName":"元部員の佐藤","note":"台帳の表記"}`); c != 200 {
		t.Fatalf("未紐付け: %d %v", c, o)
	}
	var fd struct {
		Buyer struct {
			DisplayName string
			Linked      bool
		}
	}
	decode(t, e.as(bob, "GET", "/assets/"+fid, ""), &fd)
	if fd.Buyer.DisplayName != "元部員の佐藤" || fd.Buyer.Linked {
		t.Errorf("未紐付けの表示: %+v", fd)
	}
	if c, _ := e.patch(root, "/assets/"+fid+"/buyer", fmt.Sprintf(`{"buyerUserId":"%s","note":"アカウントを紐付け"}`, bobID)); c != 200 {
		t.Errorf("あとから紐付け: %d", c)
	}
	if n := e.count(`SELECT count(*) FROM asset_change_history WHERE asset_id=$1 AND field='buyer'`, fid); n != 2 {
		t.Errorf("履歴: %d", n)
	}
}

func (e *env) patch(a actor, path, body string) (int, map[string]any) {
	rec := e.as(a, "PATCH", path, body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// 台帳から取り込んだ（購入者が未紐付けの）申請に紐付くアセットでも、購入者（台帳の表記）が表示され、
// 管理画面で紐付けると、アセット側にも自動で反映される（申請を正とする）。
func TestAssetBuyerFollowsLegacyRequest(t *testing.T) {
	e, _, bob, root, yearID, _, _ := exSetup(t)
	ctx := context.Background()
	var reqID, assetID string
	if err := e.pool.QueryRow(ctx, `INSERT INTO expense_requests (fiscal_year_id, requester_id, status, title, quantity, unit_price_yen, planned_total_yen, actual_total_yen, legacy_row_key, legacy_buyer_name)
	  VALUES ($1, NULL, 'settled', 'Toon Shader', 1, 3000, 3000, 3000, 'row-1', 'シート上の山田') RETURNING id::text`, yearID).Scan(&reqID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO digital_assets (name, kind, license_type, request_id, created_by) SELECT 'Toon Shader','asset','unknown',$1::uuid,id FROM users WHERE login_id='root' RETURNING id::text`, reqID).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	type view struct {
		Buyer *struct {
			DisplayName string
			Linked      bool
		}
		Purchaser string
	}
	find := func(path string) view {
		rec := e.as(bob, "GET", path, "")
		if rec.Code != 200 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		if path == "/assets" {
			var l struct {
				Items []struct {
					ID string
					view
				}
			}
			decode(t, rec, &l)
			for _, it := range l.Items {
				if it.ID == assetID {
					return it.view
				}
			}
			t.Fatal("一覧にアセットが無い")
		}
		var v view
		decode(t, rec, &v)
		return v
	}
	for _, p := range []string{"/assets", "/assets/" + assetID} {
		if v := find(p); v.Buyer == nil || v.Buyer.DisplayName != "シート上の山田" || v.Buyer.Linked || v.Purchaser != "シート上の山田" {
			t.Errorf("%s: 未紐付けの購入者が出ない: %+v", p, v)
		}
	}
	// 管理画面で購入者名をメンバーに紐付けると、アセットの購入者もそのメンバー（アイコン・名前）になる
	if c, o := e.post(root, "/expense/legacy-buyers/link", fmt.Sprintf(`{"name":"シート上の山田","userId":"%s"}`, e.userID("alice").String())); c != 200 {
		t.Fatalf("紐付け: %d %v", c, o)
	}
	for _, p := range []string{"/assets", "/assets/" + assetID} {
		if v := find(p); v.Buyer == nil || !v.Buyer.Linked || v.Buyer.DisplayName == "シート上の山田" || v.Purchaser == "シート上の山田" {
			t.Errorf("%s: 紐付け後に反映されない: %+v", p, v)
		}
	}
}
