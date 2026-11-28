package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// ProductFetcher は商品ページ・画像の取得（safefetch.Fetcher が満たす）。
type ProductFetcher interface {
	Fetch(ctx context.Context, rawURL string, allowed ...string) (safefetch.Result, error)
}

// productLimiter は利用者ごとの取得回数の上限（1分5回・1日30回。API利用量・外部サイトへの負荷の対策）。プロセス内のカウンター。
type productLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func (l *productLimiter) allow(user string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	var keep []time.Time
	minute, day := 0, 0
	for _, t := range l.hits[user] {
		if now.Sub(t) < 24*time.Hour {
			keep = append(keep, t)
			day++
			if now.Sub(t) < time.Minute {
				minute++
			}
		}
	}
	if minute >= 5 || day >= 30 {
		l.hits[user] = keep
		return false
	}
	l.hits[user] = append(keep, now)
	return true
}

func (s *server) fetcher() ProductFetcher {
	if s.Fetcher != nil {
		return s.Fetcher
	}
	return safefetch.New()
}

func (s *server) fetchErr(w http.ResponseWriter, r *http.Request, err error) {
	switch err {
	case safefetch.ErrBadURL:
		httpx.Error(w, r, http.StatusUnprocessableEntity, "BAD_URL", err.Error())
	case safefetch.ErrForbidden:
		httpx.Error(w, r, http.StatusUnprocessableEntity, "FORBIDDEN_URL", err.Error())
	default:
		httpx.Error(w, r, http.StatusBadGateway, "FETCH_FAILED", err.Error()+"。商品名や価格は手動で入力してください")
	}
}

// productInfo は POST /expense/product-info。商品ページから読めた情報を返す。取得した内容は信頼できないデータ（AIへの命令にしない）。
func (s *server) productInfo(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.product.info", authz.Resource{})
	if !ok {
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, err := safefetch.CheckURL(in.URL); err != nil { // 回数を消費する前に、明らかに不正なURLは弾く
		s.fetchErr(w, r, err)
		return
	}
	if !s.productLim.allow(a.Identity.UserID.String(), time.Now()) {
		httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "商品情報の取得が多すぎます。少し待ってから、または手動で入力してください")
		return
	}
	res, err := s.fetcher().Fetch(r.Context(), in.URL, "text/html", "application/xhtml+xml")
	if err != nil {
		s.fetchErr(w, r, err)
		return
	}
	p := safefetch.ExtractProduct(res.Body, res.FinalURL)
	// 規則（AIの注意喚起）: 件名・説明にキーワードが含まれていたら、可能性を指摘する（可否は管理者が判断する）
	hints := []map[string]string{}
	rules, err := store.New(s.Pool).ListExpenseRules(r.Context())
	if err != nil {
		s.internal(w, r)
		return
	}
	text := strings.ToLower(p.Title + " " + p.Description)
	for _, rule := range rules {
		if !rule.Active || rule.Kind != "ai_hint" {
			continue
		}
		for _, k := range rule.Keywords {
			if k != "" && strings.Contains(text, strings.ToLower(k)) {
				hints = append(hints, map[string]string{"ruleId": rule.ID.String(), "name": rule.Name, "description": rule.Description})
				break
			}
		}
	}
	s.Log.Info("商品情報を取得しました", "requestId", httpx.RequestID(r.Context()), "sources", strings.Join(p.Sources, ","))
	httpx.JSON(w, http.StatusOK, map[string]any{"product": p, "hints": hints, "finalUrl": res.FinalURL})
}

// productImage は GET /expense/product-image?url=。画像を同じ制限で取得して返す（画面が外部サイトへ直接接続しないため）。
func (s *server) productImage(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.product.image", authz.Resource{})
	if !ok {
		return
	}
	raw := r.URL.Query().Get("url")
	if _, err := safefetch.CheckURL(raw); err != nil {
		s.fetchErr(w, r, err)
		return
	}
	if !s.productLim.allow(a.Identity.UserID.String()+"|img", time.Now()) {
		httpx.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "画像の取得が多すぎます")
		return
	}
	res, err := s.fetcher().Fetch(r.Context(), raw, "image/jpeg", "image/png", "image/webp", "image/gif")
	if err != nil {
		s.fetchErr(w, r, err)
		return
	}
	ct := imageType(res.Body) // 送られたContent-Typeではなく、中身で判定する
	if ct == "" {
		httpx.Error(w, r, http.StatusBadGateway, "FETCH_FAILED", safefetch.ErrBadContent.Error())
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(res.Body)
}

func imageType(b []byte) string {
	switch {
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) > 8 && string(b[1:4]) == "PNG":
		return "image/png"
	case len(b) > 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case len(b) > 6 && (string(b[0:6]) == "GIF87a" || string(b[0:6]) == "GIF89a"):
		return "image/gif"
	}
	return ""
}
