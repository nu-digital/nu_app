// Package expenseclass は、購入品を「物品管理」「デジタルアセット管理」「会計記録のみ」に分類する**提案**を作る（キーワードの規則。AIは使わない）。
// 提案は確定ではない: 管理者が確認して決める。判断できないもの（unknown）は推測せず「未分類」のまま管理者に回す。
// 設計: docs/design/phase3-accounting.md §23。
package expenseclass

import "strings"

// 分類。
const (
	Inventory    = "inventory"     // メンバーが借りられる備品・書籍 → 物品管理
	DigitalAsset = "digital_asset" // Unity Asset・ソフトウェア・ライセンス等 → デジタルアセット管理
	ExpenseOnly  = "expense_only"  // 印刷物・消耗品・交通費など → 会計記録のみ
	Unknown      = ""              // 判断できない
)

// Suggestion は提案。Confidence は high（規則に強く当てはまる）・low（弱い手がかり）。Rule はどの規則で決めたか（説明用）。
type Suggestion struct {
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
	Rule       string `json:"rule"`
}

type rule struct {
	name, kind string
	words      []string // 強い手がかり（confidence: high）
	weak       []string // 弱い手がかり（confidence: low。管理者の確認が特に必要）
}

// 規則は上から順に評価する（最初に当たったもの）。語は小文字化・全角英数の正規化後の部分一致。
// 実際の台帳（約110件）で試して調整した。**提案は確定ではない**（確認できないものは未分類のまま管理者に回す）。
var rules = []rule{
	{"交通・宿泊・参加費・郵送", ExpenseOnly,
		[]string{"交通費", "新幹線", "電車", "バス代", "航空", "宿泊", "ホテル", "参加費", "入場料", "チケット", "高速", "ガソリン", "タクシー", "往復", "出展料", "切手", "郵送", "レターパック"}, nil},
	{"印刷物", ExpenseOnly,
		[]string{"印刷", "チラシ", "リーフレット", "冊子", "名刺", "配布資料", "ポスター", "コピー代", "製本", "フライヤー"}, nil},
	{"書籍", Inventory,
		[]string{"書籍", "技術書", "入門", "ガイド", "ハンドブック", "図鑑", "ムック", "実践", "リファレンス", "book", "re:view", "上巻", "下巻", "アンソロジー", "大全", "のすべて", "講義", "振り返り", "チュートリアル", "雑誌", "教科書", "テキスト"},
		[]string{"第2版", "第3版", "第4版", "vol.", "vol ", "モデリング", "デザイン", "レシピ", "tips", "開発", "プログラミング", "描こう", "描き方", "年 ", "月号"}},
	{"VRChat・ギミック・アバターなどのデジタル素材", DigitalAsset,
		[]string{"vrchat", "udon", "ギミック", "アバター", "ワールド", "ma対応", "avatar", "ワールドギミック", "unity asset", "asset store", "booth", "dlc"}, nil},
	{"デジタルアセット・ソフトウェア・サブスク", DigitalAsset,
		[]string{"ライセンス", "license", "サブスク", "subscription", "ソフトウェア", "software", "adobe", "substance", "blender market", "プラグイン", "plugin", "nitro", "ドメイン", "サーバー", "vps", "conoha", "steam", "素材", "テクスチャ", "アセット", "skybox", "vfx", "stylized", "low poly", "polyworks", "bundle", "environment", "sci-fi", "seaside", "chatgpt", "claude", "codex", "serverboost", "aftereffect", "after effects", "teamplan", "github", "copilot", "midjourney", "notion", "figma", "canva"}, []string{"plan", "pro", "plus", "cloth"}},
	{"備品・機材", Inventory,
		[]string{"モニター", "ディスプレイ", "ケーブル", "マウス", "キーボード", "ノートpc", "ノートパソコン", "パソコン", "タブレット", "ipad", "カメラ", "三脚", "ヘッドセット", "ヘッドホン", "イヤホン", "マイク", "スピーカー", "ライト", "quest", "vive", "hmd", "コントローラー", "モバイルバッテリー", "ssd", "hdd", "usb", "hdmi", "ルーター", "アダプタ", "ペンタブ", "液タブ", "ゲーミング", "プロジェクター", "延長コード", "電源タップ", "ホワイトボード"},
		[]string{"スタンド", "立て", "ホルダー"}},
	{"消耗品・装飾", ExpenseOnly,
		[]string{"テーブルクロス", "マスク", "文具", "ペン", "テープ", "のり", "ファイル", "ポップ", "pop", "装飾", "ステッカー", "シール", "電池", "消毒", "ウェットティッシュ", "ごみ袋", "養生", "カタログ", "idカード", "名札"}, []string{"カード"}},
}

func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'ａ' && r <= 'ｚ':
			b.WriteRune(r - 'ａ' + 'a')
		case r >= '０' && r <= '９':
			b.WriteRune(r - '０' + '0')
		case r == '　':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Suggest は品名・カテゴリ・購入先から分類を提案する。カテゴリが交通費・印刷費なら、品名に関係なく会計記録のみ（high）。
func Suggest(title, category, vendor string) Suggestion {
	switch category {
	case "交通費":
		return Suggestion{ExpenseOnly, "high", "カテゴリが交通費"}
	case "印刷費", "印刷":
		return Suggestion{ExpenseOnly, "high", "カテゴリが印刷費"}
	case "通信運搬費", "通信費":
		return Suggestion{ExpenseOnly, "low", "カテゴリが通信運搬費（大学の規則で通信費は認められない。要確認）"}
	}
	text := normalize(title + " " + vendor)
	for _, r := range rules {
		for _, w := range r.words {
			if strings.Contains(text, w) {
				return Suggestion{r.kind, "high", r.name + "（「" + w + "」）"}
			}
		}
	}
	for _, r := range rules {
		for _, w := range r.weak {
			if strings.Contains(text, w) {
				return Suggestion{r.kind, "low", r.name + "の可能性（「" + w + "」。要確認）"}
			}
		}
	}
	if asciiName(title) {
		return Suggestion{DigitalAsset, "low", "英数字だけの名称（アセット・ソフトウェアの可能性。要確認）"}
	}
	return Suggestion{Unknown, "low", "手がかりがありません。管理者が分類してください"}
}

// asciiName は、名前が英数字・記号だけ（日本語を含まない）で、英字を1文字以上含むか。
func asciiName(s string) bool {
	letters := 0
	for _, r := range s {
		switch {
		case r > 0x7f:
			return false
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			letters++
		}
	}
	return letters > 0
}

// NormalizeName は物品の重複の確認用に、名前を正規化する（空白・記号・大文字小文字・全角半角の違いを無視）。
func NormalizeName(s string) string {
	var b strings.Builder
	for _, r := range normalize(s) {
		switch {
		case r == ' ' || r == '-' || r == '_' || r == '・' || r == '/' || r == '(' || r == ')' || r == '（' || r == '）' || r == '【' || r == '】' || r == '[' || r == ']' || r == '　':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Similar は、2つの名前が同じ物を指していそうか（正規化して一致、または一方がもう一方を含み、短い方が6文字以上）。提案にだけ使い、自動では結び付けない。
func Similar(a, b string) bool {
	x, y := NormalizeName(a), NormalizeName(b)
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	short, long := x, y
	if len([]rune(short)) > len([]rune(long)) {
		short, long = long, short
	}
	return len([]rune(short)) >= 6 && strings.Contains(long, short)
}
