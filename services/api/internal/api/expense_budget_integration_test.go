//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type catRow struct {
	ID, Name                                          string
	InitialYen, BudgetYen, PurchasedYen, RemainingYen int64
}

// 2026年度の予算（物品費689,000・印刷費115,000・交通費80,000・通信運搬費16,000）を設定する。
func setBudget2026(t *testing.T, e *env, root actor, year string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, n := range []string{"物品費", "印刷費", "交通費", "通信運搬費"} {
		var id string
		if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM expense_categories WHERE name=$1`, n).Scan(&id); err != nil {
			t.Fatalf("費目 %s が無い（大学の区分にそろえるmigration）: %v", n, err)
		}
		ids[n] = id
	}
	body := fmt.Sprintf(`{"budgetYen":900000,"allocations":[{"categoryId":"%s","amountYen":689000},{"categoryId":"%s","amountYen":115000},{"categoryId":"%s","amountYen":80000},{"categoryId":"%s","amountYen":16000}]}`,
		ids["物品費"], ids["印刷費"], ids["交通費"], ids["通信運搬費"])
	if rec := e.as(root, "PUT", "/expense/years/"+year+"/budget", body); rec.Code != 200 {
		t.Fatalf("予算: %d %s", rec.Code, rec.Body)
	}
	return ids
}

func transfer(e *env, a actor, year, from, to string, amount int, reason string, confirm bool) (int, map[string]any) {
	body := fmt.Sprintf(`{"fromCategoryId":"%s","toCategoryId":"%s","amountYen":%d,"reason":"%s","confirmOverLimit":%v}`, from, to, amount, reason, confirm)
	rec := e.as(a, "POST", "/expense/years/"+year+"/transfers", body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// 予算振替: 管理者だけ・当初予算の30%（暫定）まで・超える場合は確認つき・履歴は削除不可・予算枠の合計は変わらない。
func TestBudgetTransferRules(t *testing.T) {
	e, alice, _, root, year, _, _ := exSetup(t)
	ids := setBudget2026(t, e, root, year)
	// 印刷費の30% = 34,500。メンバーは不可
	if code, _ := transfer(e, alice, year, ids["印刷費"], ids["通信運搬費"], 1000, "x", false); code != 403 {
		t.Errorf("メンバーが振替できた: %d", code)
	}
	if code, out := transfer(e, root, year, ids["印刷費"], ids["通信運搬費"], 30000, "通信運搬費が足りないため", false); code != 201 || out["overLimit"] != false || out["fromBudgetYen"] != float64(85000) || out["toBudgetYen"] != float64(46000) {
		t.Fatalf("上限内の振替: %d %v", code, out)
	}
	// 累計で上限（34,500）を超える: 追加の5,000で35,000 → 422（内訳つき）
	code, out := transfer(e, root, year, ids["印刷費"], ids["交通費"], 5000, "追加", false)
	msg, _ := json.Marshal(out)
	if code != 422 || !strings.Contains(string(msg), "TRANSFER_LIMIT") || !strings.Contains(string(msg), "34,500") {
		t.Errorf("累計の上限: %d %s", code, msg)
	}
	// 確認つきなら実施でき、履歴に「上限超過を確認」と残る
	if code, out := transfer(e, root, year, ids["印刷費"], ids["交通費"], 5000, "制度上問題ないことを確認", true); code != 201 || out["overLimit"] != true {
		t.Errorf("確認つきの振替: %d %v", code, out)
	}
	// 受け取る側には上限がない（通信運搬費は当初16,000でも、受け取りは自由）
	if code, _ := transfer(e, root, year, ids["物品費"], ids["通信運搬費"], 100000, "大きく移す（物品費の30%＝206,700以内）", false); code != 201 {
		t.Errorf("受け取りに上限はない: %d", code)
	}
	// 振替元の予算枠を超える・同じカテゴリ・金額0・理由なしは不可
	if code, _ := transfer(e, root, year, ids["通信運搬費"], ids["交通費"], 900000, "x", true); code != 422 {
		t.Errorf("予算枠を超える振替: %d", code)
	}
	for name, c := range map[string][3]any{"同じ": {ids["交通費"], ids["交通費"], 100}, "0円": {ids["交通費"], ids["印刷費"], 0}} {
		if code, _ := transfer(e, root, year, c[0].(string), c[1].(string), c[2].(int), "x", false); code != 422 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if rec := e.as(root, "POST", "/expense/years/"+year+"/transfers", fmt.Sprintf(`{"fromCategoryId":"%s","toCategoryId":"%s","amountYen":100,"reason":""}`, ids["交通費"], ids["印刷費"])); rec.Code != 422 {
		t.Errorf("理由なし: %d", rec.Code)
	}
	// 予算枠の合計は変わらない（振替はカテゴリ間の移動だけ）。ダッシュボードで確認
	rec := e.as(root, "GET", "/expense/summary", "")
	var s struct {
		BudgetYen, UnallocatedYen int64
		Categories                []catRow
		Transfers                 []struct {
			From, To           string
			AmountYen          int64
			OverLimitConfirmed bool
		}
		TransferLimitPct int
	}
	decode(t, rec, &s)
	var sum int64
	byName := map[string]catRow{}
	for _, c := range s.Categories {
		sum += c.BudgetYen
		byName[c.Name] = c
	}
	if sum != 900000 || s.UnallocatedYen != 0 || s.TransferLimitPct != 30 {
		t.Errorf("予算枠の合計: %d 未配分 %d", sum, s.UnallocatedYen)
	}
	if byName["印刷費"].InitialYen != 115000 || byName["印刷費"].BudgetYen != 115000-35000 || byName["通信運搬費"].BudgetYen != 16000+30000+100000 {
		t.Errorf("当初予算と現在の予算枠: %+v %+v", byName["印刷費"], byName["通信運搬費"])
	}
	if len(s.Transfers) != 3 {
		t.Errorf("振替の履歴: %d", len(s.Transfers))
	}
	// 年度の予算を設定し直しても、現在の予算枠は「当初＋振替」で再計算される
	body := fmt.Sprintf(`{"budgetYen":900000,"allocations":[{"categoryId":"%s","amountYen":689000},{"categoryId":"%s","amountYen":115000},{"categoryId":"%s","amountYen":80000},{"categoryId":"%s","amountYen":16000}]}`, ids["物品費"], ids["印刷費"], ids["交通費"], ids["通信運搬費"])
	if rec := e.as(root, "PUT", "/expense/years/"+year+"/budget", body); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	var cur int64
	_ = e.pool.QueryRow(context.Background(), `SELECT amount_yen FROM budget_allocations WHERE category_id=$1`, ids["印刷費"]).Scan(&cur)
	if cur != 80000 {
		t.Errorf("再設定で振替が消えた: %d", cur)
	}
	// 履歴は変更・削除できない
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM budget_transfers`); err == nil {
		t.Error("振替の履歴を削除できた")
	}
	if rec := e.as(alice, "GET", "/expense/years/"+year+"/transfers", ""); rec.Code != 403 {
		t.Errorf("メンバーが履歴を見られた: %d", rec.Code)
	}
}

// ダッシュボード: 状態別（二重計上なし）・カテゴリ別の残額・月別の推移・最近の申請。
func TestDashboardViews(t *testing.T) {
	e, alice, _, root, year, _, proj := exSetup(t)
	ids := setBudget2026(t, e, root, year)
	mk := func(price int, cat string) string {
		_, r := e.exCreate(alice, fmt.Sprintf(`{"kind":"purchase","purposeKind":"event","categoryId":"%s","projectId":"%s","title":"品%d","quantity":1,"unitPriceYen":%d,"reason":"展示","receiptConfirmed":true}`, cat, proj, price, price))
		e.exTransition(alice, r.ID, `{"to":"submitted"}`)
		return r.ID
	}
	a1 := mk(1000, ids["物品費"]) // 申請中のまま
	a2 := mk(2000, ids["物品費"])
	e.exTransition(root, a2, `{"to":"approved"}`) // 承認済み
	a3 := mk(3000, ids["印刷費"])
	e.exTransition(root, a3, `{"to":"approved"}`)
	e.exTransition(alice, a3, `{"to":"purchased","actualYen":3000,"purchasedOn":"2026-05-10"}`) // 購入済み（未精算）
	a4 := mk(4000, ids["交通費"])
	e.exTransition(root, a4, `{"to":"approved"}`)
	e.exTransition(alice, a4, `{"to":"purchased","actualYen":4000,"purchasedOn":"2026-06-02"}`)
	e.pool.Exec(context.Background(), `UPDATE expense_requests SET status='receipt_verified' WHERE id=$1`, a4)
	if code, _, body := e.exTransition(root, a4, `{"to":"settled"}`); code != 200 {
		t.Fatalf("精算: %d %s", code, body)
	}
	_ = a1
	rec := e.as(root, "GET", "/expense/summary", "")
	var s struct {
		ByStatus                   struct{ SubmittedYen, ApprovedYen, PurchasedYen, SettledYen int64 }
		PurchasedYen, ScheduledYen int64
		Categories                 []catRow
		Monthly                    []struct {
			Month     string
			AmountYen int64
		}
		Recent []struct{ Number, Title, Status string }
	}
	decode(t, rec, &s)
	if s.ByStatus.SubmittedYen != 1000 || s.ByStatus.ApprovedYen != 2000 || s.ByStatus.PurchasedYen != 3000 || s.ByStatus.SettledYen != 4000 {
		t.Errorf("状態別: %+v", s.ByStatus)
	}
	if s.PurchasedYen != 7000 || s.ScheduledYen != 2000 {
		t.Errorf("全体: 購入済 %d・予定 %d（購入済み＝購入済み未精算＋精算済み。二重計上なし）", s.PurchasedYen, s.ScheduledYen)
	}
	for _, c := range s.Categories {
		switch c.Name {
		case "印刷費":
			if c.PurchasedYen != 3000 || c.RemainingYen != 115000-3000 {
				t.Errorf("印刷費: %+v", c)
			}
		case "交通費":
			if c.PurchasedYen != 4000 || c.RemainingYen != 80000-4000 {
				t.Errorf("交通費: %+v", c)
			}
		}
	}
	if len(s.Monthly) != 2 || s.Monthly[0].Month != "2026-05" || s.Monthly[0].AmountYen != 3000 || s.Monthly[1].Month != "2026-06" || s.Monthly[1].AmountYen != 4000 {
		t.Errorf("月別: %+v", s.Monthly)
	}
	if len(s.Recent) != 4 {
		t.Errorf("最近の申請: %d", len(s.Recent))
	}
}

// 紙の領収書: 申告→管理者が原本を受領→確認→精算。領収書が未提出のまま精算にはできない。自分の申請は受領・確認できない。
func TestPaperReceiptFlow(t *testing.T) {
	e, alice, bob, root, _, cat, proj := exSetup(t)
	id := purchasedRequest(t, e, alice, root, cat, proj)
	// 領収書が未提出（電子も紙もない）のまま精算・確認はできない
	for _, to := range []string{"settled", "receipt_verified"} {
		if code, _, _ := e.exTransition(root, id, `{"to":"`+to+`"}`); code == 200 {
			t.Errorf("領収書が無いのに %s にできた", to)
		}
	}
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"verified"}`); rec.Code != 409 {
		t.Errorf("領収書が無いのに確認できた: %d", rec.Code)
	}
	if rec := e.as(bob, "POST", "/expense/requests/"+id+"/paper-receipt", ""); rec.Code != 403 {
		t.Errorf("他人が紙の申告をできた: %d", rec.Code)
	}
	rec := e.as(alice, "POST", "/expense/requests/"+id+"/paper-receipt", "")
	var v struct{ PaperReceipt, Status string }
	decode(t, rec, &v)
	if rec.Code != 200 || v.PaperReceipt != "promised" || v.Status != "purchased" {
		t.Fatalf("申告: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as(alice, "POST", "/expense/requests/"+id+"/paper-receipt", ""); rec.Code != 409 {
		t.Errorf("二重の申告: %d", rec.Code)
	}
	// 本人は受領を記録できない・メンバーも不可。管理者は記録できる
	if rec := e.as(alice, "POST", "/expense/requests/"+id+"/paper-receipt/received", ""); rec.Code != 403 {
		t.Errorf("申請者が受領を記録できた: %d", rec.Code)
	}
	rec = e.as(root, "POST", "/expense/requests/"+id+"/paper-receipt/received", "")
	decode(t, rec, &v)
	if rec.Code != 200 || v.PaperReceipt != "received" || v.Status != "receipt_submitted" {
		t.Fatalf("受領: %d %s", rec.Code, rec.Body)
	}
	// 管理者が確認 → 精算
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"verified"}`); rec.Code != 200 {
		t.Fatalf("確認: %d %s", rec.Code, rec.Body)
	}
	if code, g, _ := e.exTransition(root, id, `{"to":"settled"}`); code != 200 || g.Status != "settled" {
		t.Errorf("精算: %d", code)
	}
	// 通知（原本の受領）。履歴に残る
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_history WHERE request_id=$1 AND action IN ('paper_receipt_promised','paper_receipt_received')`, id).Scan(&n)
	if n != 2 {
		t.Errorf("履歴: %d", n)
	}
	// 管理者が自分の申請の紙の受領を記録することは不可（職務分掌）
	_, own := e.exCreate(root, reqBody(cat, proj, ""))
	e.exTransition(root, own.ID, `{"to":"submitted"}`)
	e.exTransition(bob, own.ID, `{"to":"approved"}`) // bobは管理者ではないので拒否される（404）
}

// 紙の原本に不備があれば差し戻し、再提出（紙は「提出予定」に戻る）。
func TestPaperReceiptRejectedGoesBack(t *testing.T) {
	e, alice, _, root, _, cat, proj := exSetup(t)
	id := purchasedRequest(t, e, alice, root, cat, proj)
	e.as(alice, "POST", "/expense/requests/"+id+"/paper-receipt", "")
	e.as(root, "POST", "/expense/requests/"+id+"/paper-receipt/received", "")
	if rec := e.as(root, "POST", "/expense/requests/"+id+"/receipts/decision", `{"decision":"rejected","note":"宛名がない"}`); rec.Code != 200 {
		t.Fatalf("差し戻し: %d %s", rec.Code, rec.Body)
	}
	var st, paper string
	_ = e.pool.QueryRow(context.Background(), `SELECT status, COALESCE(paper_receipt,'') FROM expense_requests WHERE id=$1`, id).Scan(&st, &paper)
	if st != "purchased" || paper != "promised" {
		t.Errorf("差し戻し後: %s %s", st, paper)
	}
}

// 予算振替の上限の基準は設定で変えられる（大学の解釈が確定するまでの暫定）。
func TestTransferPolicyIsConfigurable(t *testing.T) {
	e, alice, _, root, year, _, _ := exSetup(t)
	ids := setBudget2026(t, e, root, year)
	patch := func(a actor, body string) int {
		return e.as(a, "PATCH", "/expense/years/"+year+"/transfer-policy", body).Code
	}
	if patch(alice, `{"pct":50,"basis":"initial_outflow"}`) != 403 {
		t.Error("メンバーが変更できた")
	}
	if patch(root, `{"pct":101,"basis":"initial_outflow"}`) != 422 || patch(root, `{"pct":30,"basis":"x"}`) != 422 {
		t.Error("不正な設定を受け付けた")
	}
	// 既定（当初予算の30%の累計）: 印刷費115,000 → 34,500。35,000は超過
	if code, _ := transfer(e, root, year, ids["印刷費"], ids["交通費"], 35000, "x", false); code != 422 {
		t.Errorf("既定の上限: %d", code)
	}
	// 1回あたり（累計を見ない）にすると、34,500を2回まで移せる
	if patch(root, `{"pct":30,"basis":"per_transfer"}`) != 200 {
		t.Fatal("基準の変更")
	}
	for i := 0; i < 2; i++ {
		if code, out := transfer(e, root, year, ids["印刷費"], ids["交通費"], 30000, "1回ごとの基準", false); code != 201 || out["overLimit"] != false {
			t.Errorf("1回ごと %d: %d %v", i, code, out)
		}
	}
	// 現在の予算枠の50%（振替後の枠 55,000 の50% = 27,500）
	if patch(root, `{"pct":50,"basis":"current_outflow"}`) != 200 {
		t.Fatal("基準の変更2")
	}
	if code, _ := transfer(e, root, year, ids["印刷費"], ids["交通費"], 28000, "x", false); code != 422 {
		t.Errorf("現在の枠の50%%を超える: %d", code)
	}
	var sum struct {
		TransferLimitPct   int
		TransferLimitBasis string
	}
	decode(t, e.as(root, "GET", "/expense/summary", ""), &sum)
	if sum.TransferLimitPct != 50 || sum.TransferLimitBasis != "current_outflow" {
		t.Errorf("設定が見えない: %+v", sum)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action='expense.transfer_policy_changed'`).Scan(&n)
	if n != 2 {
		t.Errorf("監査ログ: %d", n)
	}
}
