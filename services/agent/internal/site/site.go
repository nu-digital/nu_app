// Package site は、nu_digitalの公式サイトの**公開済み**記事・作品を読む（nu_appの公開API。認証不要・下書きを返さない）。
// ぬるに新しい権限は付けない。結果はすべてデータ（呼び出し側が untrusted で囲む）。
package site

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nu-digital/nu_app/services/agent/internal/recall"
)

// Item は公開済みの記事・作品1件（公開APIの項目のうち、案内に必要なものだけ）。
type Item struct {
	Type    string                 `json:"type"`
	Section string                 `json:"section"`
	Slug    string                 `json:"slug"`
	Title   string                 `json:"title"`
	Summary string                 `json:"summary"`
	Author  string                 `json:"author"`
	Date    struct{ Label string } `json:"date"`
}

type Client struct {
	APIURL  string // 内部APIのホスト（例 http://api:8080。パスの /api/v1 は付けて呼ぶ）
	SiteURL string // 公開サイト（例 https://nu-digital.jp）。案内するURLの元
	HTTP    *http.Client
	Now     func() time.Time

	mu      sync.Mutex
	cache   []Item
	fetched time.Time
}

const (
	cacheTTL  = 10 * time.Minute
	maxPages  = 3 // 100件×3ページまで
	maxBody   = 1 << 20
	MaxResult = 5
)

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Enabled は接続先が設定されているか。
func (c *Client) Enabled() bool { return c != nil && c.APIURL != "" && c.SiteURL != "" }

func (c *Client) all(ctx context.Context) ([]Item, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache != nil && c.now().Sub(c.fetched) < cacheTTL {
		return c.cache, nil
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	var items []Item
	cursor := ""
	for i := 0; i < maxPages; i++ {
		u := strings.TrimRight(c.APIURL, "/") + "/api/v1/public/contents?limit=100"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("公開APIが %d を返した", resp.StatusCode)
		}
		var page struct {
			Items      []Item  `json:"items"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	c.cache, c.fetched = items, c.now()
	return items, nil
}

// URL は公開サイト上のページのURL。
func (c *Client) URL(it Item) string {
	return strings.TrimRight(c.SiteURL, "/") + "/" + it.Section + "/" + it.Slug
}

// Search は公開済みの記事・作品を、題・要約・投稿者・種別から探す（新しい順を保つ。一致する語が多いものを優先）。
func (c *Client) Search(ctx context.Context, query string) ([]Item, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	items, err := c.all(ctx)
	if err != nil {
		return nil, err
	}
	var words []string
	for _, t := range recall.ExtractTerms(query) {
		words = append(words, strings.ToLower(t.Text))
	}
	if len(words) == 0 {
		words = []string{strings.ToLower(query)}
	}
	type scored struct {
		it Item
		n  int
		i  int
	}
	var hits []scored
	for i, it := range items {
		hay := strings.ToLower(it.Title + " " + it.Summary + " " + it.Author + " " + it.Type + " " + it.Section)
		n := 0
		for _, w := range words {
			if strings.Contains(hay, w) {
				n++
			}
		}
		if n > 0 {
			hits = append(hits, scored{it, n, i})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		if hits[a].n != hits[b].n {
			return hits[a].n > hits[b].n
		}
		return hits[a].i < hits[b].i // APIが返す順（新しい順）
	})
	var out []Item
	for _, h := range hits {
		if len(out) == MaxResult {
			break
		}
		out = append(out, h.it)
	}
	return out, nil
}
