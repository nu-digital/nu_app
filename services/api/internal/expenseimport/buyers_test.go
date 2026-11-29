package expenseimport

import "testing"

func TestSuggestBuyers(t *testing.T) {
	items := []Item{
		{Row: Row{Buyer: "yoshi_pawn"}, Status: "settled", PlannedYen: 1000},
		{Row: Row{Buyer: "yoshi_pawn"}, Status: "purchased", PlannedYen: 500},
		{Row: Row{Buyer: "ゆららら"}, Status: "settled", PlannedYen: 300},
		{Row: Row{Buyer: "未登録の人"}, Status: "settled", PlannedYen: 10},
		{Row: Row{Buyer: "予定だけの人"}, Status: "approved", PlannedYen: 99}, // 購入済みでない行は数えない
	}
	members := []Member{{"yoshi.pawn", "Yoshi Pawn"}, {"yoshi", "Yoshi"}, {"yurarara", "ゆららら"}, {"bob", "Bob"}}
	got := SuggestBuyers(items, members)
	by := map[string][]BuyerCandidate{}
	for _, c := range got {
		by[c.Buyer] = append(by[c.Buyer], c)
	}
	if len(by["予定だけの人"]) != 0 {
		t.Error("購入済みでない購入者が出た")
	}
	y := by["yoshi_pawn"]
	if len(y) != 1 || y[0].Count != 2 || y[0].AmountYen != 1500 || y[0].Score != 100 || y[0].LoginID != "yoshi.pawn" { // 一致度の高い候補だけを出す（部分一致の候補は出さない）
		t.Errorf("yoshi_pawn: %+v", y)
	}
	if u := by["ゆららら"]; len(u) != 1 || u[0].LoginID != "yurarara" || u[0].Score != 100 {
		t.Errorf("表示名の一致: %+v", u)
	}
	if n := by["未登録の人"]; len(n) != 1 || n[0].Score != 0 || n[0].LoginID != "" {
		t.Errorf("候補なし: %+v", n)
	}
}
