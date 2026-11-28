package expenseimport

import (
	"strings"
	"testing"
)

// 値はすべて架空。列は既存シートと同じ（A〜M）。A1の見出しは「0」。
const sampleCSV = `0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考
技術書A,物品,buyer_a,購入済,精算済,4378,1,4378,学習のため,6月19日.pdf,2026/06/19,書店,
配布資料印刷費,印刷,buyer_b,購入済,精算済,1000,1,1000,説明に必要なため,紙,2026/6/20,,
テーブルクロス,物品,buyer_b,購入済,未精算,1980,2,3960,展示装飾,4月24日.pdf,2026/04/24,ショップ,
テーブルクロス,物品,buyer_b,購入済,未精算,1980,2,3960,展示装飾,4月24日.pdf,2026/04/24,ショップ,同じ行が2回ある
新幹線,交通費,buyer_c,購入済,精算済,12000,2,24000,イベント参加,7/22~24.png,2026/07/22,,
アセットX,物品,buyer_a,購入済,精算済,3000,,,,Asset Store,,Unity,総額なし
予定のもの,物品,buyer_a,未購入,未精算,5000,1,5000,制作のため,,,,
総額違い,物品,buyer_c,購入済,精算済,100,1,,,,2026/05/01,,
,,,,,,,,,,,,
`

func TestParseCSVAndPlan(t *testing.T) {
	rows, err := ParseCSV(strings.NewReader(sampleCSV))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 8 || rows[0].Line != 2 || rows[7].Line != 9 {
		t.Fatalf("行: %d %+v", len(rows), rows[len(rows)-1])
	}
	items, problems := Plan(rows)
	if len(problems) != 0 || len(items) != 8 {
		t.Fatalf("%v %d", problems, len(items))
	}
	tot := Summarize(items)
	// 購入済: 4378+1000+3960+3960+24000+3000+100 / 予定: 5000 / 未精算: 3960×2
	if tot.PurchasedYen != 4378+1000+3960*2+24000+3000+100 || tot.ScheduledYen != 5000 || tot.UnsettledYen != 7920 {
		t.Errorf("合計: %+v", tot)
	}
	if items[2].Key == items[3].Key {
		t.Error("同じ内容の2行が同じキーになった（2行目が取り込まれない）")
	}
	byName := map[string]Item{}
	for _, it := range items {
		byName[it.Name+"/"+it.Status] = it
	}
	if it := byName["新幹線/settled"]; it.Kind != "transport" || it.Quantity != 2 || it.PlannedYen != 24000 {
		t.Errorf("交通費: %+v", it)
	}
	asset := byName["アセットX/settled"]
	if !has(asset.Flags, FlagQtyAssumed) || !has(asset.Flags, FlagReasonMissing) || !has(asset.Flags, FlagDateUnknown) || asset.PlannedYen != 3000 {
		t.Errorf("不明な項目が未確認になっていない: %+v", asset.Flags)
	}
	if it := byName["予定のもの/approved"]; !has(it.Flags, FlagApprovalUnconfirmed) {
		t.Error("購入予定は承認が未確認")
	}
	if it := byName["総額違い/settled"]; it.SheetTotalYen != nil || has(it.Flags, FlagTotalMismatch) {
		t.Errorf("総額が空: %+v", it)
	}
	if !has(byName["技術書A/settled"].Flags, FlagReceiptUnverified) {
		t.Error("領収書の確認は未確認")
	}
}

func TestParseCSVRejectsShiftedColumnsAndBadRows(t *testing.T) {
	if _, err := ParseCSV(strings.NewReader("0,購入者,カテゴリ,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考\n")); err == nil {
		t.Error("列の入れ替わりを受け付けた")
	}
	if _, err := ParseCSV(strings.NewReader("a,b\n")); err == nil {
		t.Error("列不足を受け付けた")
	}
	rows, _ := ParseCSV(strings.NewReader(`0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考
x,物品,b,不明,精算済,100,1,100,,,,,
y,,b,購入済,精算済,100,1,100,,,,,
z,物品,b,購入済,精算済,100,abc,100,,,,,
`))
	if _, problems := Plan(rows); len(problems) != 3 {
		t.Errorf("問題の検出: %v", problems)
	}
}

func TestParseBuyerMap(t *testing.T) {
	m, err := ParseBuyerMap(strings.NewReader("購入者,login_id\nbuyer_a,alice\n,x\nbuyer_b , bob \n"))
	if err != nil || len(m) != 2 || m["buyer_a"] != "alice" || m["buyer_b"] != "bob" {
		t.Errorf("%v %v", m, err)
	}
}

func TestPlanWithSkipsBlankStatusRows(t *testing.T) {
	rows, _ := ParseCSV(strings.NewReader(`0,カテゴリ,購入者,購入状況,精算状況,単価（円）,数量,総額（円）,購入理由,領収書リンク,購入日,支払先,備考
入力途中,印刷,,,,,,,理由だけ,,,,
完成,物品,b,購入済,精算済,100,1,,,,,,
`))
	if _, problems := Plan(rows); len(problems) != 1 {
		t.Errorf("厳密モードでは問題: %v", problems)
	}
	items, problems, skipped := PlanWith(rows, true)
	if len(problems) != 0 || len(items) != 1 || len(skipped) != 1 || skipped[0] != 2 {
		t.Errorf("%v %d %v", problems, len(items), skipped)
	}
	// 単価はあるが総額が空の行は、シートの集計に入らない行として未確認にする
	if !has(items[0].Flags, FlagTotalMissing) || items[0].PlannedYen != 100 {
		t.Errorf("総額が空: %+v", items[0])
	}
}
