// Package expenseimport は、既存のGoogleスプレッドシート（支出管理シート）の行を、会計機能（expense_requests）へ取り込む。
// 設計: docs/design/phase3-accounting.md §15。**元のスプレッドシートには一切書き込まない**（読み取った行の一覧＝CSVだけを入力にする）。
// 不明な情報は確定せず「未確認」のフラグとして持つ。再実行しても、取り込み済みの行は重複しない（行の識別キー）。
package expenseimport

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// 既存シートの列（A〜M）。A列の見出しはシートでは「0」になっているため、B〜Mだけを照合する。
var header = []string{"カテゴリ", "購入者", "購入状況", "精算状況", "単価（円）", "数量", "総額（円）", "購入理由", "領収書リンク", "購入日", "支払先", "備考"}

// Row は支出管理シートの1行（A=品名 … M=備考）。Line はシート上の行番号（1始まり。見出しが1行目）。
type Row struct {
	Line                                                      int
	Name, Category, Buyer, Purchase, Settle, Unit, Qty, Total string
	Reason, Receipt, Date, Vendor, Note                       string
}

// ParseCSV は、シートをCSVで書き出したものを読む。見出し（B〜M列）が想定どおりでなければ失敗する（列がずれたまま取り込まない）。
func ParseCSV(r io.Reader) ([]Row, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSVを読めません: %w", err)
	}
	if len(recs) == 0 {
		return nil, errors.New("CSVが空です")
	}
	h := recs[0]
	if len(h) < 13 {
		return nil, errors.New("見出しの列が足りません（A〜M列の13列が必要です）")
	}
	for i, want := range header {
		if strings.TrimSpace(h[i+1]) != want {
			return nil, fmt.Errorf("見出しが想定と違います（%s列: %q。期待: %q）。シートの列構成が変わっていないか確認してください", string(rune('B'+i)), h[i+1], want)
		}
	}
	var out []Row
	for i, rec := range recs[1:] {
		get := func(n int) string {
			if n < len(rec) {
				return strings.TrimSpace(rec[n])
			}
			return ""
		}
		row := Row{Line: i + 2, Name: get(0), Category: get(1), Buyer: get(2), Purchase: get(3), Settle: get(4), Unit: get(5), Qty: get(6), Total: get(7),
			Reason: get(8), Receipt: get(9), Date: get(10), Vendor: get(11), Note: get(12)}
		if row.Name == "" && row.Category == "" && row.Buyer == "" && row.Total == "" && row.Unit == "" {
			continue // 空行
		}
		out = append(out, row)
	}
	return out, nil
}

// Item は取り込む1件。
type Item struct {
	Row
	Key           string // 取り込み元の行の識別キー（重複防止）
	Kind          string // purchase | transport
	Status        string // settled | purchased | approved
	Quantity      int64
	UnitYen       int64
	PlannedYen    int64
	SheetTotalYen *int64 // シートの「総額」（単価×数量と違う場合の確認用）
	PurchasedOn   *time.Time
	Flags         []string
}

// 未確認フラグ（取り込み後に管理者が確認する）。
const (
	FlagApprovalUnconfirmed = "approval_unconfirmed" // 承認の記録が無い（既存台帳には承認の概念がない）
	FlagReceiptUnverified   = "receipt_unverified"   // 領収書の確認状態が不明（台帳のリンク欄は原文を保持）
	FlagReasonMissing       = "reason_missing"
	FlagDateUnknown         = "date_unknown"
	FlagQtyAssumed          = "qty_assumed"
	FlagTotalMismatch       = "total_mismatch" // シートの総額が単価×数量と違う
	FlagTotalMissing        = "total_missing"
	FlagBuyerUnmapped       = "buyer_unmapped" // 購入者がアカウントに対応付いていない（apply時に判定）
	FlagPurposeUnknown      = "purpose_unknown"
)

var dateLayouts = []string{"2006/1/2", "2006/01/02", "2006-01-02", "2006年1月2日", "2006.1.2"}

func parseDate(s string) *time.Time {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.ParseInLocation(l, s, time.FixedZone("JST", 9*3600)); err == nil {
			return &t
		}
	}
	return nil
}

func parseYen(s string) (int64, bool) {
	s = strings.NewReplacer(",", "", "，", "", "円", "", "¥", "", "￥", "", " ", "").Replace(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == float64(int64(f)) && f >= 0 && f <= 1e9 {
		return int64(f), true
	}
	return 0, false
}

func rowKey(r Row, occurrence int) string {
	h := sha256.Sum256([]byte(strings.Join([]string{r.Name, r.Buyer, r.Unit, r.Qty, r.Date, r.Receipt, r.Vendor, strconv.Itoa(occurrence)}, "\x1f")))
	return "sheet:" + hex.EncodeToString(h[:16])
}

// Plan は行を取り込み候補にする。読めない行（状態が不明・金額が不正など）は problems に入れ、何も取り込まないようにする（呼び出し側で止める）。
func Plan(rows []Row) (items []Item, problems []string) {
	items, problems, _ = PlanWith(rows, false)
	return items, problems
}

// PlanWith は Plan の詳細版。skipBlank が true のとき、購入状況が空の行（入力途中の行）は問題にせず、取り込まずに skipped（行番号）として返す。
// 取り込まなかった行は元のシートに残っているので、管理者が確認して入力を完成させてから再実行する（再実行しても重複しない）。
func PlanWith(rows []Row, skipBlank bool) (items []Item, problems []string, skipped []int) {
	seen := map[string]int{}
	for _, r := range rows {
		it := Item{Row: r, Kind: "purchase"}
		if r.Category == "交通費" {
			it.Kind = "transport"
		}
		switch {
		case r.Purchase == "購入済" && r.Settle == "精算済":
			it.Status = "settled"
		case r.Purchase == "購入済":
			it.Status = "purchased" // 未精算（または精算状況が空）
		case r.Purchase == "未購入":
			it.Status = "approved" // 購入予定
			it.Flags = append(it.Flags, FlagApprovalUnconfirmed)
		default:
			if skipBlank && r.Purchase == "" {
				skipped = append(skipped, r.Line)
				continue
			}
			problems = append(problems, fmt.Sprintf("行%d: 購入状況が不明です（%q）。入力途中の行なら --skip-blank-status で除外できます", r.Line, r.Purchase))
			continue
		}
		if r.Category == "" {
			problems = append(problems, fmt.Sprintf("行%d: カテゴリが空です", r.Line))
			continue
		}
		unit, uok := parseYen(r.Unit)
		total, tok := parseYen(r.Total)
		qty := int64(1)
		if r.Qty != "" {
			q, ok := parseYen(r.Qty)
			if !ok || q < 1 || q > 10000 {
				problems = append(problems, fmt.Sprintf("行%d: 数量が不正です（%q）", r.Line, r.Qty))
				continue
			}
			qty = q
		} else {
			it.Flags = append(it.Flags, FlagQtyAssumed)
		}
		switch {
		case uok:
			it.UnitYen = unit
		case tok: // 単価が無く総額だけある: 総額を単価（数量は1）として扱う
			it.UnitYen, qty = total, 1
			it.Flags = append(it.Flags, FlagQtyAssumed)
		default:
			it.Flags = append(it.Flags, FlagTotalMissing)
		}
		it.Quantity = qty
		it.PlannedYen = it.UnitYen * qty
		if tok {
			t := total
			it.SheetTotalYen = &t
			if t != it.PlannedYen {
				it.Flags = append(it.Flags, FlagTotalMismatch)
			}
		} else if uok && !has(it.Flags, FlagTotalMissing) {
			// 単価はあるが、シートの「総額」が空: シートの集計には入らない行（取り込みでは単価×数量で計上するので、シートの合計と差が出る）
			it.Flags = append(it.Flags, FlagTotalMissing)
		}
		if it.PlannedYen > 1_000_000_000 {
			problems = append(problems, fmt.Sprintf("行%d: 金額が大きすぎます", r.Line))
			continue
		}
		if d := parseDate(r.Date); d != nil {
			it.PurchasedOn = d
		} else if it.Status != "approved" {
			it.Flags = append(it.Flags, FlagDateUnknown)
		}
		if r.Reason == "" {
			it.Flags = append(it.Flags, FlagReasonMissing)
		}
		if it.Status != "approved" {
			it.Flags = append(it.Flags, FlagReceiptUnverified)
		}
		it.Flags = append(it.Flags, FlagPurposeUnknown)
		base := rowKey(r, 0)
		it.Key = rowKey(r, seen[base])
		seen[base]++
		items = append(items, it)
	}
	return items, problems, skipped
}

func has(fs []string, f string) bool {
	for _, x := range fs {
		if x == f {
			return true
		}
	}
	return false
}

// Totals は取り込み候補の金額の合計（既存シートの集計との突き合わせ用）。実額が確定する購入済み以降は「購入済」、承認済みは「予定」に数える。
type Totals struct {
	PurchasedYen, ScheduledYen, UnsettledYen int64
	Count                                    int
	ByStatus                                 map[string]int
	Flagged                                  int
}

func Summarize(items []Item) Totals {
	t := Totals{ByStatus: map[string]int{}}
	for _, it := range items {
		t.Count++
		t.ByStatus[it.Status]++
		switch it.Status {
		case "settled":
			t.PurchasedYen += it.PlannedYen
		case "purchased":
			t.PurchasedYen += it.PlannedYen
			t.UnsettledYen += it.PlannedYen
		case "approved":
			t.ScheduledYen += it.PlannedYen
		}
		if len(it.Flags) > 0 {
			t.Flagged++
		}
	}
	return t
}
