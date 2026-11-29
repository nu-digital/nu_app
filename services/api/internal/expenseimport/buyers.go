package expenseimport

import (
	"sort"
	"strings"
	"unicode"
)

// Member は照合の相手（nu_appのメンバー）。個人情報（氏名・学籍番号など）は使わない。ログインIDと表示名だけ。
type Member struct {
	LoginID     string
	DisplayName string
}

// BuyerCandidate は、台帳の購入者名に対する対応の候補。Score は 100（正規化して一致）・70（一方がもう一方を含む）・0（候補なし）。
type BuyerCandidate struct {
	Buyer       string
	Count       int   // 台帳の購入済み行数
	AmountYen   int64 // 台帳の購入済み金額の合計（単価×数量）
	LoginID     string
	DisplayName string
	Score       int
}

func normBuyer(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SuggestBuyers は、台帳の購入者名ごとに、メンバーの候補を提示する（**候補であって確定ではない**。管理者が確認して購入者の対応表を作る）。
// 候補が複数ある（同点）場合は、すべて別の行で返す。候補が無ければ Score=0 の行を1つ返す。
func SuggestBuyers(items []Item, members []Member) []BuyerCandidate {
	type agg struct {
		count int
		amt   int64
	}
	by := map[string]*agg{}
	var order []string
	for _, it := range items {
		if it.Buyer == "" || (it.Status != "settled" && it.Status != "purchased") {
			continue
		}
		a, ok := by[it.Buyer]
		if !ok {
			a = &agg{}
			by[it.Buyer] = a
			order = append(order, it.Buyer)
		}
		a.count++
		a.amt += it.PlannedYen
	}
	sort.Strings(order)
	var out []BuyerCandidate
	for _, b := range order {
		nb := normBuyer(b)
		best := 0
		var found []BuyerCandidate
		for _, m := range members {
			score := 0
			for _, c := range []string{m.LoginID, m.DisplayName} {
				nc := normBuyer(c)
				switch {
				case nc == "" || nb == "":
				case nc == nb:
					score = 100
				case (strings.Contains(nc, nb) && len([]rune(nb)) >= 2) || (strings.Contains(nb, nc) && len([]rune(nc)) >= 3):
					if score < 70 {
						score = 70
					}
				}
			}
			if score == 0 || score < best {
				continue
			}
			if score > best {
				best, found = score, nil
			}
			found = append(found, BuyerCandidate{Buyer: b, Count: by[b].count, AmountYen: by[b].amt, LoginID: m.LoginID, DisplayName: m.DisplayName, Score: score})
		}
		if len(found) == 0 {
			out = append(out, BuyerCandidate{Buyer: b, Count: by[b].count, AmountYen: by[b].amt})
			continue
		}
		out = append(out, found...)
	}
	return out
}
