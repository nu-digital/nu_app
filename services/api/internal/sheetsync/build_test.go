package sheetsync

import (
	"strings"
	"testing"
)

// 台帳の「領収書リンク」欄: 電子はDriveのリンク、紙は受領状況、どちらも無ければ空。購入状況・精算状況・購入者・理由・金額も確認できる。
func TestBuildRowReceiptColumn(t *testing.T) {
	base := reqData{Seq: 7, Status: "purchased", Title: "背景素材", Vendor: "BOOTH", Reason: "背景用", Qty: 1, Unit: 4000, Planned: 4000, Category: "物品費", Buyer: "試験 花子"}
	actual := int64(3800)
	base.Actual = &actual
	cases := []struct {
		name, receipts, paper, want string
	}{
		{"電子（Driveのリンク）", "https://drive.google.com/file/d/ABC/view", "", "https://drive.google.com/file/d/ABC/view"},
		{"電子が優先", "https://drive.google.com/file/d/ABC/view", "received", "https://drive.google.com/file/d/ABC/view"},
		{"紙を受領済み", "", "received", "紙（原本は管理者が受領）"},
		{"紙で提出予定（未受領）", "", "promised", "紙（提出予定・原本は未受領）"},
		{"未提出", "", "", ""},
	}
	for _, c := range cases {
		d := base
		d.Receipts, d.Paper = c.receipts, c.paper
		row := BuildRow(d)
		if row.Cells[9] != c.want {
			t.Errorf("%s: 領収書欄=%q（want %q）", c.name, row.Cells[9], c.want)
		}
		if row.Cells[0] != "背景素材" || row.Cells[1] != "物品" || row.Cells[2] != "試験 花子" || row.Cells[3] != "購入済" || row.Cells[4] != "未精算" || row.Cells[7] != "3800" || row.Cells[8] != "背景用" || !strings.HasPrefix(row.ID, "E-0000") {
			t.Errorf("%s: 行 %v", c.name, row.Cells)
		}
	}
	d := base
	d.Status = "settled"
	if r := BuildRow(d); r.Cells[4] != "精算済" {
		t.Errorf("精算済: %v", r.Cells)
	}
	d.Status = "approved"
	if r := BuildRow(d); r.Cells[3] != "未購入" || r.Cells[7] != "4000" {
		t.Errorf("承認済み（未購入）は予定額: %v", r.Cells)
	}
}
