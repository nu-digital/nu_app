//go:build integration

package api_test

import (
	"fmt"
	"strings"
	"testing"
)

// 作品・イベントの詳細（#251）: 紐付いた下書き・制作メンバー・使っているアセット・購入した物品、
// 金額・申請の一覧は管理者と関係者だけ、記事・作品への紐付けは自分のものだけ、公開サイトには一切出ない。
func TestProjectDetailVisibilityAndLinks(t *testing.T) {
	e, alice, bob, root, _, cat, _ := exSetup(t)
	// aliceが作品の下書きを作り、その場で作品として登録（紐付け）
	rec := e.as(alice, "POST", "/contents", `{"type":"project","section":"project","slug":"autumn-work","title":"秋の新作アニメ","markdown":""}`)
	if rec.Code != 201 {
		t.Fatalf("下書き: %d %s", rec.Code, rec.Body)
	}
	var c struct{ ID string }
	decode(t, rec, &c)
	code, pr := e.post(alice, "/expense/projects", fmt.Sprintf(`{"name":"秋の新作アニメ","kind":"work","contentId":"%s"}`, c.ID))
	if code != 201 {
		t.Fatalf("作品の登録: %d %v", code, pr)
	}
	pid := pr["id"].(string)
	// 他人の記事・作品には紐付けられない
	if code, _ := e.post(bob, "/expense/projects", fmt.Sprintf(`{"name":"横取り","kind":"work","contentId":"%s"}`, c.ID)); code != 422 {
		t.Errorf("他人の下書きへの紐付け: %d", code)
	}
	// 購入申請 → 購入報告 → アセットとして登録 → 作品での利用者に設定
	_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"work","categoryId":"%s","projectId":"%s","title":"背景素材パック","vendor":"BOOTH","quantity":1,"unitPriceYen":4000,"reason":"背景","receiptConfirmed":true}`, cat, pid))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":3800,"purchasedOn":"2026-11-05"}`)
	_, a := e.post(root, "/expense/requests/"+r.ID+"/register-asset", `{"received":true}`)
	aid := a["id"].(string)
	if rec := e.as(root, "PUT", "/assets/"+aid+"/users", fmt.Sprintf(`{"users":[{"userId":"%s","projectId":"%s"}]}`, e.userID("alice").String(), pid)); rec.Code != 200 {
		t.Fatalf("利用者: %d", rec.Code)
	}
	// 申請中（金額が未確定）の申請も1件
	_, r2 := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"work","categoryId":"%s","projectId":"%s","title":"小道具","quantity":2,"unitPriceYen":1000,"reason":"撮影","receiptConfirmed":true}`, cat, pid))
	e.exTransition(alice, r2.ID, `{"to":"submitted"}`)

	type detail struct {
		Name           string
		CanSeeSpending bool
		Content        *struct {
			Title       string
			IsPublished bool
		}
		Members  []struct{ DisplayName, Role string }
		Assets   []struct{ Name string }
		Requests []struct {
			Title     string
			AmountYen int64
		}
		Spending *struct{ PendingOrApprovedYen, PurchasedYen int64 }
	}
	get := func(who actor) (detail, string) {
		rec := e.as(who, "GET", "/expense/projects/"+pid, "")
		if rec.Code != 200 {
			t.Fatalf("詳細: %d %s", rec.Code, rec.Body)
		}
		var d detail
		decode(t, rec, &d)
		return d, rec.Body.String()
	}
	// 関係者（alice）と管理者: 金額・申請が見える
	for name, who := range map[string]actor{"登録者": alice, "管理者": root} {
		d, _ := get(who)
		if !d.CanSeeSpending || d.Spending == nil || d.Spending.PurchasedYen != 3800 || d.Spending.PendingOrApprovedYen != 2000 || len(d.Requests) != 2 {
			t.Errorf("%s: %+v", name, d)
		}
		if d.Content == nil || d.Content.Title != "秋の新作アニメ" || d.Content.IsPublished || len(d.Members) == 0 || len(d.Assets) != 1 {
			t.Errorf("%s の詳細: %+v", name, d)
		}
	}
	// 無関係のメンバー: 基本情報・アセットは見えるが、金額・申請は見えない
	d, body := get(bob)
	if d.CanSeeSpending || d.Spending != nil || len(d.Requests) != 0 || strings.Contains(body, "3800") || strings.Contains(body, "小道具") || strings.Contains(body, "unitPriceYen") {
		t.Errorf("無関係のメンバーに金額・申請が見える: %s", body)
	}
	if len(d.Assets) != 1 {
		t.Errorf("アセットは見える: %+v", d.Assets)
	}
	if rec := e.do("GET", "/expense/projects/"+pid, ""); rec.Code != 401 {
		t.Errorf("匿名: %d", rec.Code)
	}
	if rec := e.as(bob, "GET", "/expense/projects/00000000-0000-0000-0000-000000000000", ""); rec.Code != 404 {
		t.Errorf("存在しない: %d", rec.Code)
	}
	// 名前・状態だけを変えても、記事・作品への紐付けは消えない（送らなかった項目は保持する）
	if rec := e.as(root, "PATCH", "/expense/projects/"+pid, `{"name":"秋の新作アニメ（改）","status":"done"}`); rec.Code != 200 {
		t.Fatalf("編集: %d %s", rec.Code, rec.Body)
	}
	if d, _ := get(root); d.Name != "秋の新作アニメ（改）" || d.Content == nil {
		t.Errorf("編集で紐付けが消えた: %+v", d)
	}
	// 公開サイトのAPIには、下書きも会計情報も出ない
	for _, p := range []string{"/public/contents", "/public/contents/project/autumn-work"} {
		rec := e.do("GET", p, "")
		b := rec.Body.String()
		if strings.Contains(b, "秋の新作アニメ") || strings.Contains(b, "3800") || strings.Contains(b, "背景素材パック") {
			t.Errorf("公開APIに下書き・会計情報が出た %s: %d %s", p, rec.Code, b)
		}
	}
}
