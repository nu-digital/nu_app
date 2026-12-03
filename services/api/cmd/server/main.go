// Command server はnu_appのGo APIを起動する。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/agentapi"
	"github.com/nu-digital/nu_app/services/api/internal/api"
	"github.com/nu-digital/nu_app/services/api/internal/assist"
	"github.com/nu-digital/nu_app/services/api/internal/auth/password"
	"github.com/nu-digital/nu_app/services/api/internal/auth/ratelimit"
	"github.com/nu-digital/nu_app/services/api/internal/auth/session"
	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
	"github.com/nu-digital/nu_app/services/api/internal/gsheets"
	"github.com/nu-digital/nu_app/services/api/internal/jobs"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/notify"
	"github.com/nu-digital/nu_app/services/api/internal/platform/config"
	"github.com/nu-digital/nu_app/services/api/internal/platform/httpserver"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "自プロセスの/healthzを確認して終了する（コンテナのHEALTHCHECK用）")
	flag.Parse()
	if *healthcheck {
		os.Exit(runHealthcheck())
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("APIが異常終了しました", "error", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.FromOS()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// pgxpool.New は遅延接続のため、DBが未起動でも起動できる（/readyz が503を返す）。
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("DB設定が不正です")
	}
	defer pool.Close()

	// Discord送信worker。tokenが無ければ起動せず、通知はoutboxに溜まる（tokenを設定して再起動すると送られる）。
	var sender notify.Sender
	workerDone := make(chan struct{})
	if cfg.DiscordBotToken != "" {
		c, err := notify.NewClient(cfg.DiscordBotToken, "")
		if err != nil {
			return err
		}
		sender = c
		go func() {
			defer close(workerDone)
			notify.NewWorker(pool, c, log).Run(ctx)
		}()
		log.Info("Discord通知workerを起動しました")
	} else {
		close(workerDone)
		log.Warn("DISCORD_BOT_TOKENが未設定のため、Discord通知workerは起動しません（通知はoutboxに溜まります）")
	}

	// 画像の保存先。MEDIA_DIRが無ければメディアのAPIは503（起動は妨げない）。
	var mediaStore *media.Store
	if cfg.MediaDir != "" {
		mediaStore, err = media.OpenStore(cfg.MediaDir)
		if err != nil {
			return err
		}
		defer mediaStore.Close()
	} else {
		log.Warn("MEDIA_DIRが未設定のため、画像のアップロード・配信は無効です")
	}

	// 領収書の保存先（Google Drive・OAuth）。未設定なら領収書のAPIは503（会計のほかの機能は使える）。
	var drive gdrive.Store
	gcfg := gdrive.Config{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, RefreshToken: cfg.GoogleRefreshToken, RootFolderID: cfg.DriveReceiptsRootFolderID}
	if gcfg.Enabled() {
		dc, err := gdrive.New(gcfg)
		if err != nil {
			return err
		}
		drive = dc
		log.Info("Google Drive（領収書）の連携を有効にしました")
	} else {
		log.Warn("Googleの認証情報が未設定のため、領収書のDrive保存は無効です")
	}

	var ledger gsheets.Sheet // 台帳の手編集の検知（定期チェック。読み取りだけ）に使う
	// 会計台帳（Google Sheets）への同期。SHEETS_SYNC_MODE が off（既定）なら何もしない。dry-run は書き込まずに履歴だけ残す。
	if mode := sheetsync.ParseMode(cfg.SheetsSyncMode); mode != sheetsync.ModeOff {
		dc, ok := drive.(*gdrive.Client)
		if !ok || cfg.SheetsLedgerID == "" {
			log.Warn("SHEETS_SYNC_MODEが有効ですが、Googleの認証情報またはSHEETS_LEDGER_IDが未設定のため、台帳の同期は起動しません")
		} else {
			ledger = gsheets.New(cfg.SheetsLedgerID, dc)
			syncer := &sheetsync.Syncer{Pool: pool, Sheet: ledger, SpreadsheetID: cfg.SheetsLedgerID, Tab: cfg.SheetsLedgerTab, Mode: mode, Log: log, AppBaseURL: cfg.AppBaseURL}
			go syncer.Run(ctx)
			log.Info("台帳（Google Sheets）の同期を起動しました", "mode", string(mode))
		}
	}

	// 申請のAI補助（Claude）。キー（ぬると共通でよい）が無いと無効。予算はぬると合算（agent.api_usage）。キーはログに出さない。
	var assistant assist.Chat
	if cfg.ExpenseAIKey != "" {
		assistant = assist.NewClaude(cfg.ExpenseAIKey, cfg.ExpenseAIModel)
		log.Info("申請のAI補助を有効にしました（ぬると予算を合算）", "model", cfg.ExpenseAIModel)
	} else {
		log.Warn("EXPENSE_AI_API_KEYが未設定のため、申請のAI補助は無効です")
	}

	// 定期の確認（アセットの契約期限の通知・整合性のチェック。6時間ごと。冪等）
	go (&jobs.Runner{Pool: pool, Drive: drive, Sheet: ledger, SheetID: cfg.SheetsLedgerID, SheetTab: cfg.SheetsLedgerTab, AppBaseURL: cfg.AppBaseURL, Log: log, ReceiptPendingDays: cfg.ReceiptPendingDays}).Run(ctx)

	// /healthz・/readyz（インフラ用）と /api/v1（認証付きAPI）を1つのサーバーで提供する。
	root := http.NewServeMux()
	root.Handle("/api/v1/", http.StripPrefix("/api/v1", api.New(api.Deps{
		Pool:     pool,
		Cfg:      cfg,
		Sessions: session.New(pool, session.DefaultConfig),
		// 同時にArgon2idを計算する数と、順番待ちの上限時間（超えたら503）。暫定値: DECISIONS P1-02-3。
		Hasher:   password.NewHasher(password.DefaultParams, 4, 3*time.Second),
		Limiter:  ratelimit.New(ratelimit.DefaultConfig, nil),
		Log:      log,
		Notifier: sender,
		Media:    mediaStore,
		Drive:    drive,
		Assist:   assistant,
	})))
	// ぬる専用の読み取りAPI（NUL-18）。/api/v1とは別の経路で、Nginx・管理アプリ・公開サイトの中継（/api/v1だけ）には出ない。トークン未設定なら無効。
	root.Handle("/agent/v1/", agentapi.New(agentapi.Deps{Pool: pool, TokenSHA256: cfg.AgentAPITokenSHA256, Log: log}))
	root.Handle("/", httpserver.New(pool, cfg.ReadyTimeout))

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           root,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("APIを起動しました", "addr", cfg.Addr)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			return err
		}
	}
	stop()
	<-workerDone
	log.Info("APIを停止しました")
	return nil
}

func runHealthcheck() int {
	addr := os.Getenv("API_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
