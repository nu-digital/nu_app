// Package enrichdata は、既存の会計台帳の購入品の商品情報の調査結果（正式名・メーカー・説明・商品URL・画像URLと出典・分類）を、バイナリに埋め込む。
// 公開されている商品情報だけ（金額・購入者は含まない）。管理画面の取り込みジョブ（kind=enrichment）が使う。
package enrichdata

import (
	_ "embed"
	"encoding/json"

	"github.com/nu-digital/nu_app/services/api/internal/enrichapply"
)

//go:embed ledger-2026.json
var ledger2026 []byte

// Ledger2026 は2026年の台帳の調査結果。
func Ledger2026() ([]enrichapply.Entry, error) {
	var doc struct {
		Entries []enrichapply.Entry `json:"entries"`
	}
	if err := json.Unmarshal(ledger2026, &doc); err != nil {
		return nil, err
	}
	return doc.Entries, nil
}
