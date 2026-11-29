package expenseclass

import "testing"

func TestSuggest(t *testing.T) {
	cases := []struct {
		title, cat, vendor, want string
	}{
		{"新幹線 東京-京都", "交通費", "", ExpenseOnly},
		{"配布資料印刷費", "印刷費", "", ExpenseOnly},
		{"A4チラシ光沢紙印刷代", "物品費", "", ExpenseOnly},
		{"Japan Countryside (Anime Environment)", "物品費", "Unity Asset Store", DigitalAsset},
		{"Ultimate Stylized Bundle by SICS Games", "物品費", "", DigitalAsset},
		{"DiscordNitro", "物品費", "", DigitalAsset},
		{"ConohaVPS 12GB", "通信運搬費", "", ExpenseOnly},                    // カテゴリが通信運搬費は会計のみ（lowで要確認）
		{"Blender＋Unityで作る、動かす！ 3Dキャラクター制作実践ガイド", "物品費", "", Inventory}, // 書籍の規則を先に評価するので、「Unity」を含む書籍も書籍になる
		{"技術書をかこう！ ～はじめてのRe:VIEW～ 第3版", "物品費", "", Inventory},
		{"27インチ モニター", "物品費", "", Inventory},
		{"HDMIケーブル 2m", "物品費", "", Inventory},
		{"Meta Quest 3", "物品費", "", Inventory},
		{"DWCN テーブルクロス 撥水加工", "物品費", "", ExpenseOnly},
		{"【VRChatアバターギミック】AvatarPoseSystem", "物品費", "", DigitalAsset},
		{"50枚入 VR体験用フェイスマスク", "物品費", "", ExpenseOnly},
		{"ChatGPTPlus(7月)", "通信運搬費", "", ExpenseOnly},
		{"ChatGPTPlus(7月)", "物品費", "", DigitalAsset},
		{"Magica Cloth 2", "物品費", "", DigitalAsset},
		{"アクリル本舗 ブックスタンド", "物品費", "", Inventory},
		{"コミックマーケット(冬)出展料", "物品費", "", ExpenseOnly},
		{"よく分からない箱", "物品費", "", Unknown},
	}
	for _, c := range cases {
		got := Suggest(c.title, c.cat, c.vendor)
		if got.Kind != c.want {
			t.Errorf("%q: %q（%s）期待 %q", c.title, got.Kind, got.Rule, c.want)
		}
	}
	if s := Suggest("通信回線", "通信運搬費", ""); s.Confidence != "low" {
		t.Errorf("通信運搬費は要確認: %+v", s)
	}
	if s := Suggest("アクリル本舗 ブックスタンド", "物品費", ""); s.Confidence != "low" && s.Kind != Inventory {
		t.Errorf("弱い手がかりはlow: %+v", s)
	}
	if s := Suggest("よく分からない箱", "物品費", ""); s.Kind != Unknown || s.Rule == "" {
		t.Errorf("未分類は理由つき: %+v", s)
	}
}

func TestSimilarForDuplicateDetection(t *testing.T) {
	for _, c := range [][2]string{{"HDMI ケーブル 2m", "ＨＤＭＩケーブル2ｍ"}, {"27インチ モニター（予備）", "27インチ モニター"}, {"traP TechBook 3", "TraP-TechBook-3"}} {
		if !Similar(c[0], c[1]) {
			t.Errorf("同じ物とみなすべき: %q %q", c[0], c[1])
		}
	}
	for _, c := range [][2]string{{"ケーブル", "HDMIケーブル 2m"}, {"モニター", "マウス"}, {"", "x"}} {
		if Similar(c[0], c[1]) {
			t.Errorf("別の物: %q %q", c[0], c[1])
		}
	}
}
