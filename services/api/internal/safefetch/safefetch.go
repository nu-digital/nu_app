// Package safefetch は、利用者が入力した任意のURLを、SSRF・資源枯渇・認証情報の漏えいを防いで取得する（会計P2の商品情報の取得）。
// 設計: docs/design/phase3-accounting.md §7・§18。**取得した内容は信頼できないデータ**として扱う（呼び出し側で、AIへの命令にしない）。
//
// 防御:
//   - http/https のみ・ポートは80/443のみ・URLにユーザー名/パスワードを含めない
//   - **実際に接続する直前（Dialerの Control）に接続先IPを検査する**: DNSの結果（複数IPのうち1つでも内部なら拒否）・リダイレクト先・DNSリバインディングのすべてに効く
//   - 拒否するIP: ループバック・プライベート・リンクローカル（クラウドのメタデータ 169.254.169.254 を含む）・CGNAT・未指定・マルチキャスト・予約・IPv6のULA/NAT64/6to4/Teredo、IPv4射影アドレス（::ffff:a.b.c.d）
//   - リダイレクトは最大3回で、毎回URLを再検証。Cookieなし・Authorizationなし・プロキシなし
//   - 応答サイズ・時間・ヘッダの上限。Content-Typeは許可リスト。ログイン要求・アクセス拒否（401/403/429）は回避せずエラーにする
package safefetch

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// 返すエラー（利用者にそのまま見せてよい文言）。
var (
	ErrBadURL     = errors.New("URLが正しくありません（http:// または https:// で始まる、公開されたWebサイトのURLを入力してください）")
	ErrForbidden  = errors.New("このURLにはアクセスできません（内部のネットワークや許可されていない宛先です）")
	ErrTooLarge   = errors.New("ページが大きすぎて読み込めません")
	ErrBlocked    = errors.New("このサイトはアクセスを許可していないため、情報を取得できません（手動で入力してください）")
	ErrBadContent = errors.New("商品ページとして読み込める形式ではありません")
	ErrTimeout    = errors.New("ページの取得がタイムアウトしました")
	ErrFetch      = errors.New("ページを取得できませんでした")
)

// Fetcher は取得の設定。ゼロ値でも安全な既定で動く（New を使うこと）。
type Fetcher struct {
	MaxBytes     int64         // 本文の上限（既定 2MiB）
	Timeout      time.Duration // 全体の時間（既定 8秒）
	MaxRedirects int           // 既定 3
	UserAgent    string
	// Resolver は名前解決（試験で差し替える）。nilなら net.DefaultResolver。
	Resolver *net.Resolver
	// allowIP は試験専用: trueを返すIPを許可する（本番ではnil）。
	allowIP func(netip.Addr) bool
}

func New() *Fetcher {
	return &Fetcher{MaxBytes: 2 << 20, Timeout: 8 * time.Second, MaxRedirects: 3, UserAgent: "nu_app-product-fetch/1.0 (+https://nu-digital.jp)"}
}

// Result は取得結果。Body は上限内に収まっている。
type Result struct {
	FinalURL    string
	ContentType string
	Body        []byte
}

// CheckURL はURLの形式を検査する（接続はしない）。
func CheckURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2000 {
		return nil, ErrBadURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, ErrBadURL
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		return nil, ErrForbidden
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home.arpa") {
		return nil, ErrForbidden
	}
	if ip, err := netip.ParseAddr(h); err == nil && Blocked(ip) { // IPリテラル（10進・16進など別表記はParseAddrが拒否→名前解決に回り、接続時に検査される）
		return nil, ErrForbidden
	}
	return u, nil
}

// Blocked は、接続してはいけないIPか。
func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32",
		"64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32", "2001:db8::/32", "fc00::/7", "fe80::/10", "100::/64", "::/128",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func (f *Fetcher) control(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return ErrForbidden
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ErrForbidden
	}
	if f.allowIP != nil && f.allowIP(ip.Unmap()) {
		return nil
	}
	if Blocked(ip) {
		return ErrForbidden
	}
	return nil
}

func (f *Fetcher) client() *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: f.control, Resolver: f.Resolver}
	tr := &http.Transport{
		Proxy:                  nil, // 環境のプロキシ設定は使わない
		DialContext:            d.DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  6 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		MaxIdleConns:           0,
		DisableKeepAlives:      true,
	}
	max := f.MaxRedirects
	return &http.Client{Transport: tr, Timeout: f.Timeout, Jar: nil, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > max {
			return ErrFetch
		}
		if _, err := CheckURL(req.URL.String()); err != nil {
			return err // リダイレクト先も毎回検査
		}
		return nil
	}}
}

// Fetch は raw のURLをGETする。allowed は許可するContent-Type（前方一致。例: "text/html"）。
func (f *Fetcher) Fetch(ctx context.Context, raw string, allowed ...string) (Result, error) {
	u, err := CheckURL(raw)
	if err != nil {
		return Result{}, err
	}
	return f.fetch(ctx, u, allowed...)
}

// fetchNoPortCheck は試験専用: URL検査（ポート・ホスト名）を通さず、接続の検査（Dialer）から先を試す。
func (f *Fetcher) fetchNoPortCheck(ctx context.Context, raw string, allowed ...string) (Result, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Result{}, ErrBadURL
	}
	return f.fetch(ctx, u, allowed...)
}

func (f *Fetcher) fetch(ctx context.Context, u *url.URL, allowed ...string) (Result, error) {
	max := f.MaxBytes
	if max <= 0 {
		max = 2 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, f.timeout())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("User-Agent", f.UserAgent)
	req.Header.Set("Accept", strings.Join(allowed, ", "))
	req.Header.Set("Accept-Language", "ja,en;q=0.8")
	// Cookie・Authorization・サーバーの認証情報は付けない（クライアントにJarもない）
	resp, err := f.client().Do(req)
	if err != nil {
		switch {
		case errors.Is(err, ErrForbidden):
			return Result{}, ErrForbidden
		case errors.Is(err, ErrBadURL):
			return Result{}, ErrBadURL
		case errors.Is(err, context.DeadlineExceeded):
			return Result{}, ErrTimeout
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return Result{}, ErrTimeout
		}
		if strings.Contains(err.Error(), ErrForbidden.Error()) {
			return Result{}, ErrForbidden // Dialer.Controlのエラーはurl.Errorに包まれる
		}
		return Result{}, ErrFetch
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 429 || resp.StatusCode == 451:
		return Result{}, ErrBlocked // ログインやアクセス制限は回避しない
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return Result{}, ErrFetch
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	ok := len(allowed) == 0
	for _, a := range allowed {
		if strings.HasPrefix(ct, strings.ToLower(a)) {
			ok = true
		}
	}
	if !ok {
		return Result{}, ErrBadContent
	}
	if resp.ContentLength > max {
		return Result{}, ErrTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Result{}, ErrTimeout
		}
		return Result{}, ErrFetch
	}
	if int64(len(b)) > max {
		return Result{}, ErrTooLarge
	}
	return Result{FinalURL: resp.Request.URL.String(), ContentType: ct, Body: b}, nil
}

func (f *Fetcher) timeout() time.Duration {
	if f.Timeout > 0 {
		return f.Timeout
	}
	return 8 * time.Second
}
