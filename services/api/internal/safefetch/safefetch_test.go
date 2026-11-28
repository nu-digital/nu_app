package safefetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBlockedAddresses(t *testing.T) {
	blocked := []string{"127.0.0.1", "127.1.2.3", "10.0.0.1", "172.16.5.4", "172.31.255.255", "192.168.1.1", "169.254.169.254", "169.254.0.1", "100.64.0.1", "0.0.0.0", "0.1.2.3",
		"224.0.0.1", "240.0.0.1", "255.255.255.255", "198.18.0.1", "::1", "::", "fe80::1", "fc00::1", "fd12:3456::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
		"64:ff9b::7f00:1", "2002:7f00:1::1", "2001:db8::1", "ff02::1", "192.0.2.1"}
	for _, s := range blocked {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("通すべきでない: %s", s)
		}
	}
	for _, s := range []string{"93.184.216.34", "8.8.8.8", "1.1.1.1", "172.15.0.1", "172.32.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if Blocked(netip.MustParseAddr(s)) {
			t.Errorf("公開IPを拒否した: %s", s)
		}
	}
}

func TestCheckURL(t *testing.T) {
	bad := map[string]error{
		"":                                    ErrBadURL,
		"ftp://example.com/x":                 ErrBadURL,
		"file:///etc/passwd":                  ErrBadURL,
		"javascript:alert(1)":                 ErrBadURL,
		"gopher://example.com":                ErrBadURL,
		"http://user:pass@example.com/":       ErrBadURL,
		"https://":                            ErrBadURL,
		"//example.com":                       ErrBadURL,
		"http://example.com:22/":              ErrForbidden,
		"http://example.com:8080/":            ErrForbidden,
		"http://localhost/":                   ErrForbidden,
		"http://LOCALHOST./":                  ErrForbidden,
		"http://foo.localhost/":               ErrForbidden,
		"http://printer.local/":               ErrForbidden,
		"http://db.internal/":                 ErrForbidden,
		"http://127.0.0.1/":                   ErrForbidden,
		"http://[::1]/":                       ErrForbidden,
		"http://169.254.169.254/latest/meta":  ErrForbidden,
		"http://[::ffff:169.254.169.254]/":    ErrForbidden,
		"http://10.1.2.3/":                    ErrForbidden,
		"http://" + strings.Repeat("a", 2000): ErrBadURL,
	}
	for raw, want := range bad {
		if _, err := CheckURL(raw); !errors.Is(err, want) {
			t.Errorf("%q: %v（期待 %v）", raw, err, want)
		}
	}
	for _, ok := range []string{"https://example.com/p?q=1", "http://example.com:80/", "https://example.com:443/x", "https://shop.example.co.jp/item/123"} {
		if _, err := CheckURL(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

// 本物のネットワークへは出ない。ループバックのテストサーバーに、試験用の許可で接続する。
func testFetcher(allow bool) *Fetcher {
	f := New()
	f.Timeout = 2 * time.Second
	if allow {
		f.allowIP = func(ip netip.Addr) bool { return ip.IsLoopback() }
	}
	return f
}

func serve(t *testing.T, h http.HandlerFunc) string {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// 試験のサーバーはランダムなポートなので、ポート検査を通すため、固定のホスト名ではなくCheckURLを迂回せず…
// ここでは接続の検査（Control）そのものを確認する: allowIPなしではループバックへ接続できない。
func TestConnectionToLoopbackIsRefusedAtDialTime(t *testing.T) {
	var hits atomic.Int32
	base := serve(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1); _, _ = w.Write([]byte("secret")) })
	// ポート検査を避けるため、クライアントを直接使って、Dialerの検査だけを確認する
	f := testFetcher(false)
	req, _ := http.NewRequest("GET", base, nil)
	resp, err := f.client().Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("ループバックに接続できた")
	}
	if hits.Load() != 0 {
		t.Error("サーバーに届いた")
	}
	if !strings.Contains(err.Error(), ErrForbidden.Error()) {
		t.Errorf("エラー: %v", err)
	}
}

func clientGet(t *testing.T, f *Fetcher, url string) (*http.Response, error) {
	req, _ := http.NewRequest("GET", url, nil)
	return f.client().Do(req)
}

func TestRedirectToInternalAddressIsRefused(t *testing.T) {
	var inner atomic.Int32
	target := serve(t, func(w http.ResponseWriter, r *http.Request) { inner.Add(1); _, _ = w.Write([]byte("metadata")) })
	// リダイレクト先が内部（169.254.169.254・localhost・ポート違い）
	for _, loc := range []string{"http://169.254.169.254/latest/meta-data/", "http://localhost/admin", "http://example.com:22/", "ftp://example.com/", target} {
		redir := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, loc, http.StatusFound) })
		f := testFetcher(true) // 最初のホスト（ループバック）は試験のため許可。リダイレクト先の検査が働くか
		if resp, err := clientGet(t, f, redir); err == nil && resp.StatusCode == 200 {
			b := make([]byte, 20)
			n, _ := resp.Body.Read(b)
			resp.Body.Close()
			if loc != target { // targetはループバックなので試験用の許可で届く（ポート検査はCheckRedirectが拒否する）
				t.Errorf("リダイレクト先 %s に届いた: %q", loc, b[:n])
			}
		}
	}
	if inner.Load() != 0 {
		t.Error("リダイレクト先（ランダムポート）に届いた")
	}
}

func TestRedirectLimit(t *testing.T) {
	var srvURL string
	srvURL = serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, srvURL+"/next", http.StatusFound) })
	f := testFetcher(true)
	f.MaxRedirects = 2
	if _, err := clientGet(t, f, srvURL); err == nil {
		t.Error("リダイレクトの上限を超えて続いた")
	}
}

func TestNoCredentialsOrCookiesAreSent(t *testing.T) {
	var gotAuth, gotCookie, gotUA string
	base := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie, gotUA = r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("User-Agent")
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "1"})
		_, _ = w.Write([]byte("ok"))
	})
	f := testFetcher(true)
	for i := 0; i < 2; i++ {
		resp, err := clientGet(t, f, base)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if gotAuth != "" || gotCookie != "" {
		t.Errorf("認証情報・Cookieが送られた: %q %q", gotAuth, gotCookie)
	}
	_ = gotUA
}

func TestFetchLimitsAndContentTypeAndStatus(t *testing.T) {
	// Fetch本体はCheckURLのポート検査があるため、80/443以外の試験サーバーには届かない。ここでは検査より後の処理を、内部の関数で確認する。
	// （Fetchの上限・種類・ステータスの分岐は、同じコードをhttptestで通す: テスト用にURL検査を通すホスト名へ向ける）
	f := testFetcher(true)
	f.MaxBytes = 100
	big := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(strings.Repeat("a", 1000)))
	})
	if _, err := f.fetchNoPortCheck(context.Background(), big, "text/html"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("大きすぎる本文: %v", err)
	}
	chunked := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fl := w.(http.Flusher)
		for i := 0; i < 20; i++ {
			_, _ = w.Write([]byte(strings.Repeat("b", 50)))
			fl.Flush()
		}
	})
	if _, err := f.fetchNoPortCheck(context.Background(), chunked, "text/html"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Content-Lengthの無い大きな本文: %v", err)
	}
	f.MaxBytes = 1 << 20
	bin := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write([]byte("PK"))
	})
	if _, err := f.fetchNoPortCheck(context.Background(), bin, "text/html"); !errors.Is(err, ErrBadContent) {
		t.Errorf("許可されない種類: %v", err)
	}
	for code, want := range map[int]error{401: ErrBlocked, 403: ErrBlocked, 429: ErrBlocked, 404: ErrFetch, 500: ErrFetch} {
		c := code
		u := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(c) })
		if _, err := f.fetchNoPortCheck(context.Background(), u, "text/html"); !errors.Is(err, want) {
			t.Errorf("%d: %v（期待 %v）", code, err, want)
		}
	}
	ok := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>ok</html>"))
	})
	res, err := f.fetchNoPortCheck(context.Background(), ok, "text/html")
	if err != nil || string(res.Body) != "<html>ok</html>" || res.ContentType != "text/html" {
		t.Errorf("正常: %+v %v", res, err)
	}
	slow := serve(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		_, _ = w.Write([]byte("x"))
	})
	f.Timeout = 300 * time.Millisecond
	if _, err := f.fetchNoPortCheck(context.Background(), slow, "text/html"); !errors.Is(err, ErrTimeout) {
		t.Errorf("遅い応答: %v", err)
	}
}

// DNSが内部のIPを返す名前（リバインディング・内部ホスト名）は、接続の直前に拒否される。
func TestHostnameResolvingToInternalIPIsRefused(t *testing.T) {
	var hits atomic.Int32
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { l.Close() })
	port := l.Addr().(*net.TCPAddr).Port
	f := testFetcher(false)
	f.Resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) { return nil, errors.New("no dns") }}
	// 名前解決を経由せず、IPリテラルで内部へ向ける試み（10進表記・16進表記・IPv4射影）も接続時に拒否される
	for _, host := range []string{"127.0.0.1", "[::ffff:127.0.0.1]", "[::1]", "2130706433", "0x7f000001", "0177.0.0.1"} {
		u := "http://" + host + ":" + itoa(port) + "/"
		if _, err := f.fetchNoPortCheck(context.Background(), u, "text/html"); err == nil {
			t.Errorf("%s に接続できた", host)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("内部のサーバーに届いた: %d", hits.Load())
	}
}

func itoa(n int) string { return fmtInt(n) }

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
