package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type payload struct {
	Version   int    `json:"v"`
	ItemName  string `json:"itemName"`
	AssetTag  string `json:"assetTag"`
	Quantity  int    `json:"quantity"`
	Borrower  string `json:"borrower"`
	Actor     string `json:"actor"`
	Proxy     bool   `json:"proxy"`
	Remaining *int64 `json:"remaining"`
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Delta     int    `json:"delta"`
	Number    string `json:"number"`
	AmountYen int64  `json:"amountYen"`
	Outcome   string `json:"outcome"`
	Link      string `json:"link"`
	Location  string `json:"location"` // 返却: 返却した場所（任意）
}

// clean は利用者が入力した文字列（表示名・物品名）を1行の表示用に整える。
// 改行・制御文字を空白にし、長さを制限し、メンション・チャンネル参照の記号を全角にして無効化する（allowed_mentionsとの二重の防御）。
func clean(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '@':
			b.WriteRune('＠')
		case r == '<':
			b.WriteRune('＜')
		case r == '>':
			b.WriteRune('＞')
		case unicode.IsControl(r) || r == ' ' || r == ' ':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) > max {
		out = string([]rune(out)[:max]) + "…"
	}
	return out
}

// Format はoutboxの行からDiscordの本文を作る。本文の最後に通知ID（outboxのID）を入れ、重複投稿を調べられるようにする。
func Format(eventType, id string, payloadJSON []byte) (string, error) {
	var p payload
	if err := json.Unmarshal(payloadJSON, &p); err != nil {
		return "", fmt.Errorf("通知の内容を読めません")
	}
	item := "「" + clean(p.ItemName, 100) + "」"
	if p.AssetTag != "" {
		item += "（" + clean(p.AssetTag, 50) + "）"
	}
	var msg string
	switch eventType {
	case "inventory.loan_created":
		msg = fmt.Sprintf("【貸出】%sさんが%sを%s借りました", clean(p.Borrower, 64), item, count(p))
		if p.Remaining != nil {
			msg += fmt.Sprintf("（残り%d）", *p.Remaining)
		}
	case "inventory.loan_returned":
		msg = fmt.Sprintf("【返却】%sさんが%sを%s返却しました", clean(p.Actor, 64), item, count(p))
		if p.Proxy {
			msg += fmt.Sprintf("（借りた人: %sさん）", clean(p.Borrower, 64))
		}
		if p.Location != "" {
			msg += fmt.Sprintf("（返却場所: %s）", clean(p.Location, 50))
		}
	case "inventory.correction_created":
		target := "貸出"
		if p.Target == "return" {
			target = "返却"
		}
		what := "記録を取り消しました"
		if p.Kind == "adjust" {
			what = fmt.Sprintf("数量を%+d訂正しました", p.Delta)
		}
		msg = fmt.Sprintf("【訂正】%sさんが%sの%sの%s", clean(p.Actor, 64), item, target, what)
	case "content.published":
		kind := "記事"
		if p.Target == "project" {
			kind = "作品"
		}
		msg = fmt.Sprintf("【公開】%s「%s」を公開しました", kind, clean(p.ItemName, 200))
	case "expense.requested", "expense.approved", "expense.declined", "expense.purchased", "expense.settled":
		label := map[string]string{"expense.requested": "【支出申請】新しい申請", "expense.approved": "【支出申請】承認しました", "expense.purchased": "【支出申請】購入報告", "expense.settled": "【支出申請】精算が完了しました"}[eventType]
		if eventType == "expense.declined" {
			label = "【支出申請】差し戻しました"
			if p.Outcome == "rejected" {
				label = "【支出申請】却下しました"
			}
		}
		msg = fmt.Sprintf("%s: %s「%s」 %s円", label, clean(p.Number, 20), clean(p.ItemName, 60), yen(p.AmountYen))
		if p.Actor != "" {
			msg += fmt.Sprintf("（%sさん）", clean(p.Actor, 64))
		}
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	case "expense.receipt_submitted", "expense.receipt_decided":
		label := "【領収書】提出がありました（確認をお願いします）"
		if p.Kind == "replaced" {
			label = "【領収書】差し替えがありました（確認をお願いします）"
		}
		if eventType == "expense.receipt_decided" {
			label = "【領収書】確認しました"
			if p.Outcome == "rejected" {
				label = "【領収書】不備のため差し戻しました（再提出が必要です）"
			}
		}
		msg = fmt.Sprintf("%s: %s「%s」", label, clean(p.Number, 20), clean(p.ItemName, 60))
		if p.Actor != "" {
			msg += fmt.Sprintf("（%sさん）", clean(p.Actor, 64))
		}
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	case "expense.sync_failed":
		what := "反映に失敗して止まっています（再試行の上限）"
		if p.Kind == "conflict" {
			what = "台帳が手で編集されていたため、反映を止めました（上書きしていません。確認してください）"
		}
		msg = fmt.Sprintf("【台帳の同期】Google Sheetsの会計台帳への%s: %s", what, clean(p.Number, 20))
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	case "asset.expiring":
		msg = fmt.Sprintf("【アセット】「%s」: %s。更新するか、使わなくなるか、確認してください。", clean(p.ItemName, 100), clean(p.Kind, 60))
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	case "expense.integrity":
		msg = fmt.Sprintf("【会計の確認】%s", clean(p.ItemName, 200))
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	case "expense.budget_warning":
		msg = fmt.Sprintf("【予算】購入済みと購入予定の合計が使用可能額を超えています（超過 %s円）。申請 %s の承認がきっかけです。", yen(p.AmountYen), clean(p.Number, 20))
		if p.Link != "" {
			msg += "\n" + clean(p.Link, 300)
		}
	default:
		return "", fmt.Errorf("未対応の通知種別です")
	}
	return msg + "\n通知ID: " + id, nil
}

func count(p payload) string {
	if p.AssetTag != "" {
		return ""
	}
	return fmt.Sprintf("%d個", p.Quantity)
}

// yen は3桁区切りの金額（負の値は先頭に-）。
func yen(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}
