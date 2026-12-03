package site

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Portal は、nu_appの**ぬる専用の読み取りAPI**（/agent/v1。DECISIONS NUL-18）のクライアント。
// 認証は共通のサービストークンだけ（Discordアカウントとの紐づけはしない）。返るのは「誰に見せてもよい」範囲（個人情報・貸出者なし）。
// 書き込みはしない。操作が必要なときは、ポータルのページ（Path）を案内して、本人がログインして行う。
type Portal struct {
	APIURL    string // 内部APIのホスト（例 http://api:8080）
	Token     string // サービストークン（秘密。ログに出さない）
	PortalURL string // ポータルの公開URL（例 https://app.nu-digital.jp）。案内するURLの元
	HTTP      *http.Client
}

func (p *Portal) Enabled() bool {
	return p != nil && p.APIURL != "" && p.Token != "" && p.PortalURL != ""
}

// InventoryItem は物品の案内。
type InventoryItem struct {
	Name      string `json:"name"`
	Category  string `json:"category"`
	Location  string `json:"location"`
	Available int64  `json:"available"`
	Total     int64  `json:"total"`
	Path      string `json:"path"`
}

// URL はポータル上のページのURL。
func (p *Portal) URL(path string) string { return strings.TrimRight(p.PortalURL, "/") + path }

// Inventory は物品を探す（在庫の残りと保管場所）。
func (p *Portal) Inventory(ctx context.Context, query string) ([]InventoryItem, error) {
	hc := p.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	u := strings.TrimRight(p.APIURL, "/") + "/agent/v1/inventory?limit=8&q=" + url.QueryEscape(strings.TrimSpace(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ポータルに届かない")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ポータルが %d を返した", resp.StatusCode)
	}
	var out struct {
		Items []InventoryItem `json:"items"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}
