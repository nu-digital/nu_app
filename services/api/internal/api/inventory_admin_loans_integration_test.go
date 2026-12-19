//go:build integration

package api_test

import (
	"fmt"
	"testing"
)

// 管理者の一括貸出登録: 借り手を指定でき、全件成功か全件失敗のどちらか。
func TestAdminBulkLoans(t *testing.T) {
	e, admin, _ := invSetup(t)
	m := borrowers(t, e, 2)
	it := quantityItem(t, e, admin, 5)
	a, b := e.userID("user00.example").String(), e.userID("user01.example").String()
	body := func(qa, qb int) string {
		return fmt.Sprintf(`{"loans":[{"itemId":%q,"borrowerUserId":%q,"quantity":%d},{"itemId":%q,"borrowerUserId":%q,"quantity":%d}]}`, it.ID, a, qa, it.ID, b, qb)
	}
	// 一般メンバーは登録できない
	if rec := e.as(m[0], "POST", "/admin/inventory/loans", body(1, 1)); rec.Code != 403 {
		t.Fatalf("一般メンバー: %d", rec.Code)
	}
	// 合計が在庫を超えると全体を巻き戻す
	if rec := e.as(admin, "POST", "/admin/inventory/loans", body(3, 3)); rec.Code != 409 {
		t.Fatalf("在庫超過: %d", rec.Code)
	}
	if n := e.outstandingOf(it.ID); n != 0 {
		t.Fatalf("巻き戻されていない: %d", n)
	}
	// 存在しない借り手は422
	bad := fmt.Sprintf(`{"loans":[{"itemId":%q,"borrowerUserId":"00000000-0000-0000-0000-000000000001","quantity":1}]}`, it.ID)
	if rec := e.as(admin, "POST", "/admin/inventory/loans", bad); rec.Code != 422 {
		t.Fatalf("無効な借り手: %d", rec.Code)
	}
	if rec := e.as(admin, "POST", "/admin/inventory/loans", body(2, 3)); rec.Code != 201 {
		t.Fatalf("登録: %d %s", rec.Code, rec.Body.String())
	}
	if n := e.outstandingOf(it.ID); n != 5 {
		t.Fatalf("貸出中: %d", n)
	}
	// 借りた本人は自分の貸出を返却できる（通常の返却）
	got := e.item(m[0], it.ID)
	if got.Available != 0 || len(got.Loans) != 2 {
		t.Fatalf("詳細: %+v", got)
	}
}

// 借り手の変更: 取消＋再登録。返却済みの貸出は変えられない。
func TestAdminReassignLoan(t *testing.T) {
	e, admin, _ := invSetup(t)
	m := borrowers(t, e, 2)
	it := quantityItem(t, e, admin, 5)
	c, l := e.loan(m[0], fmt.Sprintf(`{"itemId":%q,"quantity":2}`, it.ID))
	if c != 201 {
		t.Fatalf("貸出: %d", c)
	}
	b := e.userID("user01.example").String()
	body := fmt.Sprintf(`{"borrowerUserId":%q}`, b)
	if rec := e.as(m[0], "POST", "/admin/inventory/loans/"+l.ID+"/reassign", body); rec.Code != 403 {
		t.Fatalf("一般メンバー: %d", rec.Code)
	}
	if rec := e.as(admin, "POST", "/admin/inventory/loans/"+l.ID+"/reassign", body); rec.Code != 200 {
		t.Fatalf("変更: %d %s", rec.Code, rec.Body.String())
	}
	got := e.item(m[1], it.ID)
	if got.Outstanding != 2 {
		t.Fatalf("貸出中の数が変わった: %d", got.Outstanding)
	}
	if len(got.Loans) != 1 || got.Loans[0].BorrowerDisplayName != "借り手B" {
		t.Fatalf("借り手が変わっていない: %+v", got.Loans)
	}
	// 同じ貸出を再度変更はできない（取消済み）
	if rec := e.as(admin, "POST", "/admin/inventory/loans/"+l.ID+"/reassign", fmt.Sprintf(`{"borrowerUserId":%q}`, e.userID("user00.example").String())); rec.Code != 409 {
		t.Fatalf("取消済み: %d", rec.Code)
	}
}
