package safefetch

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Product は商品ページから**確実に読めた**情報だけ。読めなかった項目は空（推測で埋めない。申請者に入力してもらう）。
// 内容はすべて信頼できない外部データ（呼び出し側はAIへの命令として扱わない・表示は必ずエスケープする）。
type Product struct {
	Title       string   `json:"title"`
	SiteName    string   `json:"siteName"`
	Brand       string   `json:"brand"`
	ImageURL    string   `json:"imageUrl"` // 取得前にCheckURLで検査すること（画像の取得にも同じ制限を適用する）
	Description string   `json:"description"`
	PriceYen    *int64   `json:"priceYen"` // 通貨が円（JPY）のときだけ。外貨は PriceRaw・Currency に入れ、円換算しない
	PriceRaw    string   `json:"priceRaw"` // 数値の原文（例: "1980"・"12.99"）
	Currency    string   `json:"currency"` // ISO 4217（3文字大文字）
	SKU         string   `json:"sku"`
	Sources     []string `json:"sources"` // どこから読めたか（jsonld / opengraph / title）
}

func cleanText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			b.WriteRune(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(out) > max {
		out = string([]rune(out)[:max])
	}
	return out
}

// ExtractProduct はHTMLから、JSON-LD（schema.org/Product）→OpenGraph→<title> の順に、読めた項目を集める。
// base はページのURL（相対の画像URLを絶対にする）。HTMLは実行せず、パースだけをする。
func ExtractProduct(body []byte, base string) Product {
	var p Product
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return p
	}
	og := map[string]string{}
	var ld []string
	var title string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "meta":
				var k, v string
				for _, a := range n.Attr {
					switch a.Key {
					case "property", "name":
						if k == "" {
							k = strings.ToLower(a.Val)
						}
					case "content":
						v = a.Val
					}
				}
				if k != "" && v != "" {
					if _, dup := og[k]; !dup {
						og[k] = v
					}
				}
			case "title":
				if title == "" && n.FirstChild != nil {
					title = n.FirstChild.Data
				}
			case "script":
				for _, a := range n.Attr {
					if a.Key == "type" && strings.EqualFold(a.Val, "application/ld+json") && n.FirstChild != nil {
						ld = append(ld, n.FirstChild.Data)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	for _, raw := range ld {
		if len(raw) > 512<<10 {
			continue
		}
		var v any
		if json.Unmarshal([]byte(raw), &v) != nil {
			continue
		}
		for _, prod := range findProducts(v) {
			if applyJSONLD(&p, prod) {
				p.Sources = appendUnique(p.Sources, "jsonld")
			}
		}
	}
	set := func(dst *string, v string, max int, src string) {
		v = cleanText(v, max)
		if *dst == "" && v != "" {
			*dst = v
			p.Sources = appendUnique(p.Sources, src)
		}
	}
	set(&p.Title, og["og:title"], 200, "opengraph")
	set(&p.SiteName, og["og:site_name"], 100, "opengraph")
	set(&p.Description, og["og:description"], 500, "opengraph")
	set(&p.Brand, og["product:brand"], 100, "opengraph")
	if p.ImageURL == "" {
		p.ImageURL = absURL(base, og["og:image"])
		if p.ImageURL != "" {
			p.Sources = appendUnique(p.Sources, "opengraph")
		}
	}
	if p.PriceRaw == "" {
		amt, cur := og["product:price:amount"], og["product:price:currency"]
		if amt == "" {
			amt, cur = og["og:price:amount"], og["og:price:currency"]
		}
		setPrice(&p, amt, cur)
		if p.PriceRaw != "" {
			p.Sources = appendUnique(p.Sources, "opengraph")
		}
	}
	set(&p.Title, title, 200, "title")
	return p
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

// absURL は相対URLを絶対にし、http/https以外は捨てる。
func absURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || len(ref) > 2000 {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	u := b.ResolveReference(r)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func findProducts(v any) []map[string]any {
	var out []map[string]any
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			out = append(out, findProducts(x)...)
		}
	case map[string]any:
		if g, ok := t["@graph"]; ok {
			out = append(out, findProducts(g)...)
		}
		switch ty := t["@type"].(type) {
		case string:
			if ty == "Product" || ty == "ProductGroup" {
				out = append(out, t)
			}
		case []any:
			for _, x := range ty {
				if s, _ := x.(string); s == "Product" || s == "ProductGroup" {
					out = append(out, t)
					break
				}
			}
		}
	}
	return out
}

func str(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case map[string]any:
		if n, ok := t["name"]; ok {
			return str(n)
		}
	}
	return ""
}

func applyJSONLD(p *Product, m map[string]any) bool {
	got := false
	if v := cleanText(str(m["name"]), 200); v != "" && p.Title == "" {
		p.Title, got = v, true
	}
	if v := cleanText(str(m["brand"]), 100); v != "" && p.Brand == "" {
		p.Brand, got = v, true
	}
	if v := cleanText(str(m["description"]), 500); v != "" && p.Description == "" {
		p.Description, got = v, true
	}
	if v := cleanText(str(m["sku"]), 100); v != "" && p.SKU == "" {
		p.SKU, got = v, true
	}
	if p.ImageURL == "" {
		var img string
		switch t := m["image"].(type) {
		case string:
			img = t
		case []any:
			if len(t) > 0 {
				img = str(t[0])
				if mm, ok := t[0].(map[string]any); ok {
					img = str(mm["url"])
				}
			}
		case map[string]any:
			img = str(t["url"])
		}
		if u := absURL("https://invalid.example/", img); u != "" || strings.HasPrefix(img, "http") {
			p.ImageURL, got = absURL("https://invalid.example/", img), true
		}
	}
	if p.PriceRaw == "" {
		offers := m["offers"]
		var first map[string]any
		switch t := offers.(type) {
		case map[string]any:
			first = t
		case []any:
			if len(t) > 0 {
				first, _ = t[0].(map[string]any)
			}
		}
		if first != nil {
			amt := str(first["price"])
			if amt == "" {
				if ps, ok := first["priceSpecification"].(map[string]any); ok {
					amt, first = str(ps["price"]), ps
				}
			}
			setPrice(p, amt, str(first["priceCurrency"]))
			if p.PriceRaw != "" {
				got = true
			}
		}
	}
	return got
}

// setPrice は価格を読む。数値として解釈できる非負の値だけ。円（JPY）のときだけ整数円にする（外貨は円換算しない）。
func setPrice(p *Product, amount, currency string) {
	amount = strings.TrimSpace(strings.ReplaceAll(amount, ",", ""))
	if amount == "" || len(amount) > 20 {
		return
	}
	f, err := strconv.ParseFloat(amount, 64)
	if err != nil || f < 0 || f > 1e9 {
		return
	}
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if len(cur) != 3 {
		cur = ""
	}
	for _, r := range cur {
		if r < 'A' || r > 'Z' {
			cur = ""
		}
	}
	p.PriceRaw, p.Currency = amount, cur
	if cur == "JPY" && f == float64(int64(f)) {
		v := int64(f)
		p.PriceYen = &v
	}
}
