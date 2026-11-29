//go:build integration

package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
)

type exReq struct {
	ID, Number, Status, NextAction string
	PlannedTotalYen                int64
	ActualTotalYen                 *int64
	ReapprovalNeeded               bool
	Title                          string
}

func exSetup(t *testing.T) (*env, actor, actor, actor, string, string, string) {
	t.Helper()
	e := newEnv(t, opts{})
	e.addUser("alice", "active", goodPass)
	e.addUser("bob", "active", goodPass)
	e.addUser("root", "active", goodPass, "admin")
	alice, bob, root := e.signIn("alice"), e.signIn("bob"), e.signIn("root")
	rec := e.as(root, "POST", "/expense/years", `{"label":"2026年度","startsOn":"2026-04-01","endsOn":"2027-03-31","budgetYen":900000}`)
	if rec.Code != 201 {
		t.Fatalf("年度の作成: %d %s", rec.Code, rec.Body)
	}
	var y struct{ ID string }
	decode(t, rec, &y)
	var cat, proj string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM expense_categories WHERE name='物品費'`).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	rec = e.as(alice, "POST", "/expense/projects", `{"name":"秋の展示","kind":"event"}`)
	if rec.Code != 201 {
		t.Fatalf("作品・イベントの登録: %d %s", rec.Code, rec.Body)
	}
	var p struct{ ID string }
	decode(t, rec, &p)
	proj = p.ID
	return e, alice, bob, root, y.ID, cat, proj
}

func (e *env) exCreate(a actor, body string) (int, exReq) {
	rec := e.as(a, "POST", "/expense/requests", body)
	var r exReq
	if rec.Code == 201 {
		decode(e.t, rec, &r)
	}
	return rec.Code, r
}

func (e *env) exTransition(a actor, id, body string) (int, exReq, string) {
	rec := e.as(a, "POST", "/expense/requests/"+id+"/transition", body)
	var r exReq
	if rec.Code == 200 {
		decode(e.t, rec, &r)
	}
	return rec.Code, r, rec.Body.String()
}

func reqBody(cat, proj string, extra string) string {
	return fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"テーブルクロス","vendor":"ショップ","url":"https://shop.example.invalid/p/1","quantity":2,"unitPriceYen":1980,"shippingYen":500,"discountYen":100,"reason":"展示の装飾のため","receiptConfirmed":true%s}`, cat, proj, extra)
}

// 申請から精算までの一連の流れ・職務分掌・金額はサーバーが計算する。
func TestExpenseFlowFromRequestToSettlement(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	code, r := e.exCreate(alice, reqBody(cat, proj, ""))
	if code != 201 || r.Status != "draft" || r.PlannedTotalYen != 2*1980+500-100 {
		t.Fatalf("下書き: %d %+v", code, r)
	}
	// 合計をクライアントが指定しても受け付けない（未知の項目）
	if code, _ := e.exCreate(alice, reqBody(cat, proj, `,"plannedTotalYen":1`)); code != 400 {
		t.Errorf("合計の指定を受け付けた: %d", code)
	}
	// 他人は見られない・編集できない。管理者は見られるが編集できない
	if rec := e.as(bob, "GET", "/expense/requests/"+r.ID, ""); rec.Code != 403 {
		t.Errorf("他人が見られた: %d", rec.Code)
	}
	if rec := e.as(root, "GET", "/expense/requests/"+r.ID, ""); rec.Code != 200 {
		t.Errorf("管理者が見られない: %d", rec.Code)
	}
	if rec := e.as(root, "PATCH", "/expense/requests/"+r.ID, reqBody(cat, proj, "")); rec.Code != 403 {
		t.Errorf("管理者が他人の下書きを編集できた: %d", rec.Code)
	}
	// 申請者の編集: 数量を変えると合計が再計算される
	rec := e.as(alice, "PATCH", "/expense/requests/"+r.ID, `{"purposeKind":"event","categoryId":"`+cat+`","projectId":"`+proj+`","title":"テーブルクロス","vendor":"ショップ","url":"","quantity":3,"unitPriceYen":1980,"shippingYen":0,"discountYen":0,"reason":"展示の装飾のため","receiptConfirmed":true}`)
	if rec.Code != 200 {
		t.Fatalf("編集: %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &r)
	if r.PlannedTotalYen != 5940 {
		t.Errorf("再計算されない: %d", r.PlannedTotalYen)
	}
	// 申請者本人は承認できない（承認待ちになる前に承認しようとしても不可）
	if code, _, _ := e.exTransition(alice, r.ID, `{"to":"submitted"}`); code != 200 {
		t.Fatalf("申請: %d", code)
	}
	if code, _, _ := e.exTransition(alice, r.ID, `{"to":"approved"}`); code != 403 {
		t.Errorf("申請者本人が承認できた: %d", code)
	}
	if code, _, _ := e.exTransition(bob, r.ID, `{"to":"approved"}`); code != 404 {
		t.Errorf("無関係なメンバーが承認操作できた: %d", code)
	}
	// 申請後は編集不可
	if rec := e.as(alice, "PATCH", "/expense/requests/"+r.ID, reqBody(cat, proj, "")); rec.Code != 409 {
		t.Errorf("申請後に編集できた: %d", rec.Code)
	}
	// 差し戻しは理由が必要
	if code, _, _ := e.exTransition(root, r.ID, `{"to":"returned"}`); code != 422 {
		t.Errorf("理由なしの差し戻し: %d", code)
	}
	if code, got, _ := e.exTransition(root, r.ID, `{"to":"approved","note":"OK"}`); code != 200 || got.Status != "approved" {
		t.Fatalf("承認: %d %+v", code, got)
	}
	// 購入報告: 実額・購入日が必要。予定額を大きく超えると再承認へ
	if code, _, _ := e.exTransition(alice, r.ID, `{"to":"purchased"}`); code != 422 {
		t.Errorf("実額なしの購入報告: %d", code)
	}
	if code, got, _ := e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":9000,"purchasedOn":"2026-11-01"}`); code != 200 || got.Status != "submitted" || !got.ReapprovalNeeded {
		t.Fatalf("大幅超過は再承認: %d %+v", code, got)
	}
	if code, got, _ := e.exTransition(root, r.ID, `{"to":"approved"}`); code != 200 || got.Status != "approved" {
		t.Fatalf("再承認: %d %+v", code, got)
	}
	code, got, body := e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":6000,"purchasedOn":"2026-11-02"}`)
	if code != 200 || got.Status != "purchased" || got.ActualTotalYen == nil || *got.ActualTotalYen != 6000 || got.PlannedTotalYen != 5940 {
		t.Fatalf("購入報告: %d %s", code, body)
	}
	// 領収書のアップロード（P5）が実装されるまで、提出済みにはできない
	if code, _, _ := e.exTransition(alice, r.ID, `{"to":"receipt_submitted"}`); code != 409 {
		t.Errorf("領収書なしで提出済みにできた: %d", code)
	}
	// 履歴: 申請・承認・再承認・購入報告が残り、金額の変更が分かる
	rec = e.as(alice, "GET", "/expense/requests/"+r.ID, "")
	var d struct {
		History []struct{ Action, ToStatus string }
	}
	decode(t, rec, &d)
	if len(d.History) < 7 {
		t.Errorf("履歴が少ない: %+v", d.History)
	}
	// 管理者の集計: 購入済みは実額で1回だけ計上（予定額と二重計上しない）
	rec = e.as(root, "GET", "/expense/summary", "")
	var s struct {
		BudgetYen, PurchasedYen, ScheduledYen, UnapprovedYen, RemainingYen, UnsettledYen int64
		ReceiptMissing                                                                   int
	}
	decode(t, rec, &s)
	if s.PurchasedYen != 6000 || s.ScheduledYen != 0 || s.UnapprovedYen != 0 || s.RemainingYen != 894000 || s.UnsettledYen != 6000 || s.ReceiptMissing != 1 {
		t.Errorf("集計: %+v", s)
	}
	// 一般メンバーは集計を見られない
	if rec := e.as(alice, "GET", "/expense/summary", ""); rec.Code != 403 {
		t.Errorf("メンバーが集計を見られた: %d", rec.Code)
	}
}

// 申請の必須項目: 領収書が発行されることの確認・作品/イベントの紐付け。却下は理由が必要で、却下後は戻せない。
func TestExpenseSubmitRequirementsAndRejection(t *testing.T) {
	e, alice, _, root, _, cat, _ := exSetup(t)
	_, noConfirm := e.exCreate(alice, `{"kind":"purchase","purposeKind":"learning","categoryId":"`+cat+`","title":"技術書","quantity":1,"unitPriceYen":3000,"reason":"学習のため","receiptConfirmed":false}`)
	if code, _, _ := e.exTransition(alice, noConfirm.ID, `{"to":"submitted"}`); code != 422 {
		t.Errorf("領収書の確認なしで申請できた: %d", code)
	}
	_, noProj := e.exCreate(alice, `{"kind":"purchase","purposeKind":"work","categoryId":"`+cat+`","title":"アセット","quantity":1,"unitPriceYen":3000,"reason":"制作のため","receiptConfirmed":true}`)
	if code, _, _ := e.exTransition(alice, noProj.ID, `{"to":"submitted"}`); code != 422 {
		t.Errorf("作品の紐付けなしで申請できた: %d", code)
	}
	_, ok := e.exCreate(alice, `{"kind":"purchase","purposeKind":"learning","categoryId":"`+cat+`","title":"技術書","quantity":1,"unitPriceYen":3000,"reason":"学習のため","receiptConfirmed":true}`)
	if code, _, _ := e.exTransition(alice, ok.ID, `{"to":"submitted"}`); code != 200 {
		t.Fatalf("学習目的は紐付けなしで申請できる: %d", code)
	}
	if code, _, _ := e.exTransition(root, ok.ID, `{"to":"rejected"}`); code != 422 {
		t.Errorf("理由なしの却下: %d", code)
	}
	if code, g, _ := e.exTransition(root, ok.ID, `{"to":"rejected","note":"対象外"}`); code != 200 || g.Status != "rejected" {
		t.Fatalf("却下: %d", code)
	}
	if code, _, _ := e.exTransition(alice, ok.ID, `{"to":"submitted"}`); code != 409 {
		t.Errorf("却下後に再申請できた: %d", code)
	}
	// 不正な入力: 数量0・負の金額・javascript: のURL・合計がマイナス
	for name, body := range map[string]string{
		"数量0":       `{"quantity":0,"unitPriceYen":100,"title":"x"}`,
		"負の単価":      `{"quantity":1,"unitPriceYen":-1,"title":"x"}`,
		"危険なURL":    `{"quantity":1,"unitPriceYen":100,"title":"x","url":"javascript:alert(1)"}`,
		"認証情報つきURL": `{"quantity":1,"unitPriceYen":100,"title":"x","url":"https://user:pass@example.invalid/"}`,
		"割引超過":      `{"quantity":1,"unitPriceYen":100,"discountYen":200,"title":"x"}`,
	} {
		if code, _ := e.exCreate(alice, body); code != 422 {
			t.Errorf("%s を受け付けた: %d", name, code)
		}
	}
}

// 会計の変更は監査ログに残り（内容は入れない）、申請・履歴はDBでも削除できない。
func TestExpenseAuditAndNoDelete(t *testing.T) {
	e, alice, _, root, _, cat, proj := exSetup(t)
	_, r := e.exCreate(alice, reqBody(cat, proj, ""))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE target_type='expense_request' AND target_id=$1`, r.ID).Scan(&n); err != nil || n != 3 {
		t.Errorf("監査ログ: %d %v", n, err)
	}
	var summary string
	_ = e.pool.QueryRow(context.Background(), `SELECT string_agg(summary_json::text, ' ') FROM audit_logs WHERE target_type='expense_request'`).Scan(&summary)
	for _, secret := range []string{"テーブルクロス", "展示の装飾", "shop.example"} {
		if contains(summary, secret) {
			t.Errorf("監査ログに内容が入っている: %s", secret)
		}
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM expense_requests WHERE id=$1`, r.ID); err == nil {
		t.Error("申請を削除できた")
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// 予算・規則・作品/イベントの管理は権限どおり。メタ情報には有効な規則だけが出る。
func TestExpenseAdminAndMeta(t *testing.T) {
	e, alice, _, root, year, cat, _ := exSetup(t)
	if rec := e.as(alice, "POST", "/expense/years", `{"label":"x","startsOn":"2027-04-01","endsOn":"2028-03-31","budgetYen":1}`); rec.Code != 403 {
		t.Errorf("メンバーが年度を作れた: %d", rec.Code)
	}
	if rec := e.as(alice, "PUT", "/expense/years/"+year+"/budget", `{"budgetYen":1,"allocations":[]}`); rec.Code != 403 {
		t.Errorf("メンバーが予算を変更できた: %d", rec.Code)
	}
	rec := e.as(root, "PUT", "/expense/years/"+year+"/budget", `{"budgetYen":900000,"allocations":[{"categoryId":"`+cat+`","amountYen":500000}]}`)
	if rec.Code != 200 {
		t.Fatalf("予算枠: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as(root, "PUT", "/expense/years/"+year+"/budget", `{"budgetYen":900000,"allocations":[{"categoryId":"`+cat+`","amountYen":1},{"categoryId":"`+cat+`","amountYen":2}]}`); rec.Code != 422 {
		t.Errorf("カテゴリの重複を受け付けた: %d", rec.Code)
	}
	rec = e.as(root, "GET", "/expense/summary", "")
	var s struct{ UnallocatedYen int64 }
	decode(t, rec, &s)
	if s.UnallocatedYen != 400000 {
		t.Errorf("未配分予算: %d", s.UnallocatedYen)
	}
	rec = e.as(root, "POST", "/expense/rules", `{"name":"提出期限","description":"要確認","kind":"info"}`)
	if rec.Code != 201 {
		t.Fatalf("規則の追加: %d %s", rec.Code, rec.Body)
	}
	var rule struct{ ID string }
	decode(t, rec, &rule)
	count := func() int {
		var m struct{ Rules []struct{ Name string } }
		decode(t, e.as(alice, "GET", "/expense/meta", ""), &m)
		return len(m.Rules)
	}
	if count() != 5 {
		t.Errorf("有効な規則の数（既定4＋追加1）: %d", count())
	}
	if rec := e.as(root, "PATCH", "/expense/rules/"+rule.ID, `{"name":"提出期限","description":"","kind":"info","active":false}`); rec.Code != 200 {
		t.Fatalf("無効化: %d %s", rec.Code, rec.Body)
	}
	if count() != 4 {
		t.Errorf("無効な規則がフォームに出ている: %d", count())
	}
	if rec := e.as(alice, "POST", "/expense/rules", `{"name":"x","kind":"info"}`); rec.Code != 403 {
		t.Errorf("メンバーが規則を追加できた: %d", rec.Code)
	}
	// 未ログインは401
	if rec := e.do("GET", "/expense/meta", ""); rec.Code != 401 {
		t.Errorf("未ログイン: %d", rec.Code)
	}
}

// 通知: 申請・承認・差し戻し/却下・購入報告・精算がoutboxに積まれ、本文の材料に理由・URL・支払先を入れない。予算を超える承認で警告。
func TestExpenseNotificationsAndBudgetWarning(t *testing.T) {
	e, alice, _, root, year, cat, proj := exSetup(t)
	ctx := context.Background()
	// 使用可能額を4,000円にして、4,360円の申請を承認すると超過する
	if rec := e.as(root, "PUT", "/expense/years/"+year+"/budget", `{"budgetYen":4000,"allocations":[]}`); rec.Code != 200 {
		t.Fatalf("予算: %d", rec.Code)
	}
	_, r := e.exCreate(alice, reqBody(cat, proj, ""))
	e.exTransition(alice, r.ID, `{"to":"submitted"}`)
	e.exTransition(root, r.ID, `{"to":"approved"}`)
	e.exTransition(alice, r.ID, `{"to":"purchased","actualYen":5940,"purchasedOn":"2026-11-02"}`)
	e.pool.Exec(ctx, `UPDATE expense_requests SET status='receipt_verified' WHERE id=$1`, r.ID) // 領収書の確認はP5。精算の通知だけ確認するため直接進める
	if code, _, body := e.exTransition(root, r.ID, `{"to":"settled"}`); code != 200 {
		t.Fatalf("精算: %d %s", code, body)
	}
	count := func(ev string) int {
		var n int
		_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM notification_outbox WHERE event_type=$1`, ev).Scan(&n)
		return n
	}
	for ev, want := range map[string]int{"expense.requested": 1, "expense.approved": 1, "expense.purchased": 1, "expense.settled": 1, "expense.budget_warning": 1, "expense.declined": 0} {
		if got := count(ev); got != want {
			t.Errorf("%s: %d件（期待 %d）", ev, got, want)
		}
	}
	var all string
	_ = e.pool.QueryRow(ctx, `SELECT string_agg(payload_json::text, ' ') FROM notification_outbox WHERE event_type LIKE 'expense.%'`).Scan(&all)
	for _, secret := range []string{"展示の装飾", "shop.example", "ショップ"} {
		if contains(all, secret) {
			t.Errorf("通知の材料に機密が入っている: %s", secret)
		}
	}
	if !contains(all, "/expense/requests/"+r.ID) || !contains(all, "E-") {
		t.Errorf("リンク・番号が無い: %s", all)
	}
	// 却下の通知
	_, r2 := e.exCreate(alice, reqBody(cat, proj, ""))
	e.exTransition(alice, r2.ID, `{"to":"submitted"}`)
	e.exTransition(root, r2.ID, `{"to":"rejected","note":"対象外"}`)
	if got := count("expense.declined"); got != 1 {
		t.Errorf("却下の通知: %d", got)
	}
	// 理由（却下のメモ）は通知に入らない
	_ = e.pool.QueryRow(ctx, `SELECT string_agg(payload_json::text, ' ') FROM notification_outbox WHERE event_type='expense.declined'`).Scan(&all)
	if contains(all, "対象外") {
		t.Error("却下の理由が通知に入っている")
	}
}

type fakeFetcher struct {
	res  safefetch.Result
	err  error
	urls []string
}

func (f *fakeFetcher) Fetch(_ context.Context, u string, _ ...string) (safefetch.Result, error) {
	f.urls = append(f.urls, u)
	return f.res, f.err
}

// 商品情報の取得: 読めた項目だけを返し、規則に当たれば注意喚起（可否は決めない）。内部URL・回数超過は拒否。
func TestProductInfoHintsAndLimits(t *testing.T) {
	e, alice, _, _, _, _, _ := exSetup(t)
	ff := &fakeFetcher{res: safefetch.Result{FinalURL: "https://shop.example/p/1", ContentType: "text/html", Body: []byte(`<meta property="og:title" content="ジュース 24本入り ケース"><meta property="product:price:amount" content="1200"><meta property="product:price:currency" content="JPY">`)}}
	e.fetcher = ff
	e.h = e.build()
	rec := e.as(alice, "POST", "/expense/product-info", `{"url":"https://shop.example/p/1"}`)
	if rec.Code != 200 {
		t.Fatalf("取得: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Product struct {
			Title    string
			PriceYen *int64
		}
		Hints []struct{ Name string }
	}
	decode(t, rec, &out)
	if out.Product.Title != "ジュース 24本入り ケース" || out.Product.PriceYen == nil || *out.Product.PriceYen != 1200 {
		t.Errorf("%+v", out.Product)
	}
	if len(out.Hints) != 1 || out.Hints[0].Name != "飲食に関わる経費" {
		t.Errorf("注意喚起（飲食）: %+v", out.Hints)
	}
	// 内部のURL・不正なURLは、取得を試みる前に拒否（ffに届かない）
	n := len(ff.urls)
	for _, u := range []string{"http://169.254.169.254/latest/", "http://localhost/", "file:///etc/passwd", "http://10.0.0.1:8080/"} {
		if rec := e.as(alice, "POST", "/expense/product-info", `{"url":"`+u+`"}`); rec.Code != 422 {
			t.Errorf("%s: %d", u, rec.Code)
		}
	}
	if len(ff.urls) != n {
		t.Error("不正なURLが取得処理に渡った")
	}
	// 取得に失敗したら、手動入力を促す（502）
	ff.err = safefetch.ErrBlocked
	if rec := e.as(alice, "POST", "/expense/product-info", `{"url":"https://shop.example/p/2"}`); rec.Code != 502 {
		t.Errorf("取得失敗: %d", rec.Code)
	}
	// 1分5回まで
	ff.err = nil
	var limited bool
	for i := 0; i < 8; i++ {
		if rec := e.as(alice, "POST", "/expense/product-info", `{"url":"https://shop.example/p/1"}`); rec.Code == 429 {
			limited = true
		}
	}
	if !limited {
		t.Error("回数制限が働かない")
	}
	// 未ログインは401
	if rec := e.do("POST", "/expense/product-info", `{"url":"https://shop.example/"}`); rec.Code != 401 {
		t.Errorf("未ログイン: %d", rec.Code)
	}
}
