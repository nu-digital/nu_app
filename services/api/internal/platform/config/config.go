// Package config は環境変数から設定を読む。値は秘密を含むためログへ出さない。
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr        string
	DatabaseURL string
	// ReadyTimeout は /readyz のDB確認の待ち時間。
	ReadyTimeout time.Duration

	// AppBaseURL はアプリの公開URL（例: https://app.nu-digital.jp、ローカルは http://127.0.0.1:3000）。
	// 許可するOrigin、招待/再設定URLの生成、Cookieの Secure 判定に使う。
	AppBaseURL string
	// AllowedOrigin は AppBaseURL から導いた "scheme://host[:port]"。状態変更リクエストのOrigin検証に使う。
	AllowedOrigin string
	// SecureCookies は Cookie に Secure を付ける。AppBaseURL が https なら必ず true（無効化は起動失敗）。
	SecureCookies bool
	// TrustedProxies は X-Forwarded-For を信用するプロキシのアドレス範囲。空なら信用しない（RemoteAddrのみ）。
	TrustedProxies []netip.Prefix
	// DiscordBotToken はDiscord Botのtoken（秘密）。環境変数 DISCORD_BOT_TOKEN からだけ読む。
	// 空ならDiscordへ送るworkerを起動せず、通知はoutboxに溜まる。ログ・DB・エラー文言に出さない。
	DiscordBotToken string
	// MediaDir は画像の保存先（永続ボリューム。絶対パス）。空ならメディアのAPIは503。Git・イメージの外に置く。
	MediaDir string
	// Google連携（会計。OAuthのリフレッシュトークン）。すべて秘密または運用の値で、ログに出さない。未設定なら領収書のDrive保存は無効（503）。
	GoogleClientID, GoogleClientSecret, GoogleRefreshToken string
	DriveReceiptsRootFolderID                              string
	// 会計台帳（Google Sheets）への同期。SheetsSyncMode は off（既定）・dry-run・on。
	SheetsLedgerID, SheetsLedgerTab, SheetsSyncMode string
	// AI補助（申請の下書き）。キーは秘密。月額の上限（ドル）が0なら無効（キーがあっても使わない）。
	ExpenseAIKey, ExpenseAIModel string
	// AgentAPITokenSHA256 はぬる専用の読み取りAPI（/agent/v1）のサービストークンのSHA-256（16進）。空なら無効。
	AgentAPITokenSHA256      string
	ExpenseAIMonthlyLimitUSD float64
	// ぬると会計のAI補助が合算で使う月額の予算（ドル。既定60。ぬるの予算と揃える）。
	AISharedMonthlyLimitUSD float64
	// 購入報告から領収書が未提出のまま何日たったら管理者に知らせるか（0＝無効。大学の提出期限が未確認のため既定は無効）。
	ReceiptPendingDays int
}

// Load は環境変数を読む。DATABASE_URL と APP_BASE_URL は必須（未設定なら起動しない）。
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Addr:         valueOr(getenv("API_ADDR"), ":8080"),
		DatabaseURL:  getenv("DATABASE_URL"),
		ReadyTimeout: 2 * time.Second,
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL が未設定です")
	}
	base := strings.TrimRight(getenv("APP_BASE_URL"), "/")
	if base == "" {
		return Config{}, errors.New("APP_BASE_URL が未設定です（例: https://app.nu-digital.jp）")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Config{}, errors.New("APP_BASE_URL は http(s)://host[:port] の形式にしてください")
	}
	c.AppBaseURL = base
	c.AllowedOrigin = u.Scheme + "://" + u.Host

	insecure := getenv("API_INSECURE_COOKIES") == "true"
	switch {
	case u.Scheme == "https" && insecure:
		// 開発用の設定が本番に紛れてCookieが平文HTTPで送られるのを防ぐ。
		return Config{}, errors.New("APP_BASE_URL がhttpsのとき API_INSECURE_COOKIES は使えません")
	case u.Scheme == "http" && !insecure:
		return Config{}, errors.New("httpの APP_BASE_URL（ローカル開発）では API_INSECURE_COOKIES=true を明示してください")
	}
	c.SecureCookies = !insecure

	for _, part := range strings.Split(getenv("API_TRUSTED_PROXY_CIDRS"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := parsePrefix(part)
		if err != nil {
			return Config{}, fmt.Errorf("API_TRUSTED_PROXY_CIDRS が不正です: %q", part)
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}
	c.GoogleClientID = strings.TrimSpace(getenv("GOOGLE_OAUTH_CLIENT_ID"))
	c.GoogleClientSecret = strings.TrimSpace(getenv("GOOGLE_OAUTH_CLIENT_SECRET"))
	c.GoogleRefreshToken = strings.TrimSpace(getenv("GOOGLE_OAUTH_REFRESH_TOKEN"))
	c.DriveReceiptsRootFolderID = strings.TrimSpace(getenv("DRIVE_RECEIPTS_ROOT_FOLDER_ID"))
	c.SheetsLedgerID = strings.TrimSpace(getenv("SHEETS_LEDGER_ID"))
	c.SheetsLedgerTab = valueOr(strings.TrimSpace(getenv("SHEETS_LEDGER_TAB")), "支出管理")
	c.SheetsSyncMode = strings.TrimSpace(getenv("SHEETS_SYNC_MODE"))
	c.ExpenseAIKey = strings.TrimSpace(getenv("EXPENSE_AI_API_KEY"))
	c.AgentAPITokenSHA256 = strings.ToLower(strings.TrimSpace(getenv("AGENT_API_TOKEN_SHA256")))
	c.ExpenseAIModel = valueOr(strings.TrimSpace(getenv("EXPENSE_AI_MODEL")), "claude-sonnet-5-5")
	if v := strings.TrimSpace(getenv("EXPENSE_AI_MONTHLY_LIMIT_USD")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1000 {
			return Config{}, errors.New("EXPENSE_AI_MONTHLY_LIMIT_USD は0〜1000の数値にしてください")
		}
		c.ExpenseAIMonthlyLimitUSD = f
	}
	if v := strings.TrimSpace(getenv("AI_SHARED_MONTHLY_LIMIT_USD")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f > 10000 {
			return Config{}, errors.New("AI_SHARED_MONTHLY_LIMIT_USD は0より大きい数値にしてください")
		}
		c.AISharedMonthlyLimitUSD = f
	}
	if v := strings.TrimSpace(getenv("EXPENSE_RECEIPT_PENDING_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 365 {
			return Config{}, errors.New("EXPENSE_RECEIPT_PENDING_DAYS は0〜365の整数にしてください")
		}
		c.ReceiptPendingDays = n
	}
	c.MediaDir = strings.TrimSpace(getenv("MEDIA_DIR"))
	if c.MediaDir != "" && !strings.HasPrefix(c.MediaDir, "/") {
		return Config{}, errors.New("MEDIA_DIR は絶対パスで指定してください")
	}
	c.DiscordBotToken = strings.TrimSpace(getenv("DISCORD_BOT_TOKEN"))
	for _, r := range c.DiscordBotToken {
		if r < 0x21 || r == 0x7f {
			// 値は出さない（秘密のため）。改行などが混ざるとHTTPヘッダーを壊すため拒否する
			return Config{}, errors.New("DISCORD_BOT_TOKEN に空白や制御文字を含めないでください")
		}
	}
	return c, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func valueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// FromOS は os.Getenv を使うLoad用の別名。
func FromOS() (Config, error) { return Load(os.Getenv) }
