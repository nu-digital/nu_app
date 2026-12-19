// Package api はGo APIの認証・認可付きHTTPハンドラーを組み立てる。ルートは /api/v1 の下に置く（呼び出し側でStripPrefix）。
//
// 共通の防御（docs/design/p1-02-auth.md）:
//   - 本文は1MiBまで、JSONのみ（415）。リクエストIDを発行し、エラーはAPI.mdのJSON形式。
//   - 状態変更(POST/PUT/PATCH/DELETE)はOriginを検証し、認証済みはさらに X-CSRF-Token を検証する。
//   - セッションCookieを検証し、認可は authz.Decide に集約する。
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/assist"
	"github.com/nu-digital/nu_app/services/api/internal/auth/password"
	"github.com/nu-digital/nu_app/services/api/internal/auth/ratelimit"
	"github.com/nu-digital/nu_app/services/api/internal/auth/session"
	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/notify"
	"github.com/nu-digital/nu_app/services/api/internal/platform/config"
)

// maxBody は本文サイズの上限。
const maxBody = 1 << 20

type Deps struct {
	Pool     *pgxpool.Pool
	Cfg      config.Config
	Sessions *session.Service
	Hasher   *password.Hasher
	Limiter  *ratelimit.Limiter
	Log      *slog.Logger
	Now      func() time.Time
	// Notifier はDiscordへ送る口（接続テスト用）。tokenが無い環境ではnil。
	Notifier notify.Sender

	// Media は画像の保存先（MEDIA_DIR）。nilならメディアのAPIは503。
	Media *media.Store
	// Assist は申請の下書きを整えるAI（Claude）。nilならAI補助は503。試験では偽物に差し替える（実APIは呼ばない）。
	Assist assist.Chat
	// Fetcher は商品ページ・画像の取得（SSRF対策つき）。nilなら safefetch.New()（本番）。試験では偽物に差し替える。
	Fetcher ProductFetcher
	// Drive は領収書の保存先（Google Drive）。nilなら領収書のAPIは503（GOOGLE_NOT_CONFIGURED）。
	Drive gdrive.Store
	// MediaLimits は取り込みの上限（ゼロ値なら既定）。
	MediaLimits MediaLimits
	// OnMediaDecode はテスト専用（本番ではnil）。同時デコードの枠を持っている間、入るとき(true)・出るとき(false)に呼ばれる。
	OnMediaDecode func(enter bool)

	// BeforeOwnerCount はテスト専用のフック（本番ではnil）。最後のOwnerの判定の直前に呼ばれ、競合を再現するために使う。
	BeforeOwnerCount func()
	// BeforeInventoryCheck もテスト専用のフック（本番ではnil）。在庫の判定（残数・未返却数の確認）の直前に呼ばれる。
	BeforeInventoryCheck func()
	// BeforeContentSave もテスト専用（本番ではnil）。版の保存で、行ロックとbaseRevisionの確認の後・新しい版の追加の前に呼ばれる。
	BeforeContentSave func()
}

type server struct {
	Deps
	// saves はコンテンツの保存系の頻度制限（利用者ごと）。
	saves *saveLimiter
	// driveMu は領収書のフォルダ（年度/月/種類）を作る処理を直列にする（同時に同じフォルダを2つ作らない）。
	driveMu sync.Mutex
	// productLim は商品情報の取得の回数制限。
	productLim productLimiter
	media      mediaState
}

// authCtx は検証済みセッション。
type authCtx struct {
	Identity session.Identity
	Token    string
}

type ctxKey int

const authKey ctxKey = 1

func authFrom(ctx context.Context) (authCtx, bool) {
	a, ok := ctx.Value(authKey).(authCtx)
	return a, ok
}

// cookieName は Secure 時に __Host- 接頭辞を付ける（Secure・Path=/・Domain無し が必須条件）。
func (s *server) cookieName() string {
	if s.Cfg.SecureCookies {
		return "__Host-nu_session"
	}
	return "nu_session"
}

// New は /api/v1 配下のハンドラーを返す。
func New(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &server{Deps: d, saves: newSaveLimiter(saveMax)}
	s.initMedia()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/login", s.login)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("GET /auth/me", s.me)
	mux.HandleFunc("POST /auth/accept-invite", s.acceptInvite)
	mux.HandleFunc("GET /inventory/items", s.listItems)
	mux.HandleFunc("GET /inventory/items/{id}", s.getItem)
	mux.HandleFunc("POST /inventory/items", s.createItem)
	mux.HandleFunc("PATCH /inventory/items/{id}", s.updateItem)
	mux.HandleFunc("POST /inventory/items/{id}/units", s.createUnit)
	mux.HandleFunc("POST /inventory/loans", s.createLoan)
	mux.HandleFunc("POST /inventory/loans/{id}/returns", s.returnLoan)
	mux.HandleFunc("GET /inventory/loans", s.listLoans)
	mux.HandleFunc("GET /inventory/history", s.history)
	mux.HandleFunc("POST /admin/inventory/corrections", s.createCorrection)
	mux.HandleFunc("POST /admin/inventory/loans", s.createBulkLoans)
	mux.HandleFunc("POST /admin/inventory/loans/{id}/reassign", s.reassignLoan)
	mux.HandleFunc("GET /contents", s.listContents)
	mux.HandleFunc("POST /contents", s.createContent)
	mux.HandleFunc("GET /contents/{id}", s.getContent)
	mux.HandleFunc("POST /contents/{id}/revisions", s.saveRevision)
	mux.HandleFunc("PUT /contents/{id}/collaborators", s.putCollaborators)
	mux.HandleFunc("PUT /contents/{id}/contributors", s.putContributors)
	mux.HandleFunc("DELETE /contents/{id}", s.deleteContent)
	mux.HandleFunc("POST /contents/{id}/publish", s.publishContent)
	mux.HandleFunc("POST /contents/{id}/unpublish", s.unpublishContent)
	mux.HandleFunc("GET /public/contents", s.listPublicContents)
	mux.HandleFunc("GET /public/contents/{section}/{slug}", s.getPublicContent)
	mux.HandleFunc("GET /admin/notifications/settings", s.listNotificationSettings)
	mux.HandleFunc("PUT /admin/notifications/settings/{eventType}", s.putNotificationSetting)
	mux.HandleFunc("GET /admin/notifications/deliveries", s.listNotificationDeliveries)
	mux.HandleFunc("POST /admin/notifications/deliveries/{id}/retry", s.retryNotificationDelivery)
	mux.HandleFunc("POST /admin/notifications/test", s.testNotification)
	mux.HandleFunc("POST /media", s.uploadMedia)
	mux.HandleFunc("GET /media/{id}", s.getMedia)
	mux.HandleFunc("GET /media/by-public/{publicId}", s.getMediaByPublic)
	mux.HandleFunc("GET /public/media/{publicId}", s.getPublicMedia)
	mux.HandleFunc("GET /members", s.listMembers)
	mux.HandleFunc("GET /members/{id}", s.getMember)
	mux.HandleFunc("GET /admin/users/{id}/private-profile", s.getPrivateProfile)
	mux.HandleFunc("DELETE /admin/users/{id}/private-profile", s.deletePrivateProfile)
	mux.HandleFunc("PUT /me/profile/avatar", s.putMyAvatar)
	mux.HandleFunc("DELETE /me/profile/avatar", s.deleteMyAvatar)
	mux.HandleFunc("PUT /inventory/items/{id}/photo", s.putItemPhoto)
	mux.HandleFunc("DELETE /inventory/items/{id}/photo", s.deleteItemPhoto)
	mux.HandleFunc("PUT /inventory/items/{id}/images", s.putItemImages)
	mux.HandleFunc("GET /inventory/categories", s.listCategories)
	mux.HandleFunc("POST /inventory/categories", s.createCategory)
	mux.HandleFunc("PUT /inventory/categories/order", s.reorderCategories)
	mux.HandleFunc("PATCH /inventory/categories/{id}", s.renameCategory)
	mux.HandleFunc("DELETE /inventory/categories/{id}", s.deleteCategory)
	// 会計（支出申請・予算）
	mux.HandleFunc("GET /expense/meta", s.expenseMeta)
	mux.HandleFunc("POST /expense/years", s.createFiscalYear)
	mux.HandleFunc("PUT /expense/years/{id}/budget", s.setFiscalYearBudget)
	mux.HandleFunc("POST /expense/projects", s.createProject)
	mux.HandleFunc("PATCH /expense/projects/{id}", s.updateProject)
	mux.HandleFunc("GET /expense/projects/{id}", s.getProject)
	mux.HandleFunc("POST /expense/rules", s.createExpenseRule)
	mux.HandleFunc("PATCH /expense/rules/{id}", s.updateExpenseRule)
	mux.HandleFunc("GET /expense/requests", s.listExpenseRequests)
	mux.HandleFunc("POST /expense/requests", s.createExpenseRequest)
	mux.HandleFunc("GET /expense/requests/{id}", s.getExpenseRequest)
	mux.HandleFunc("PATCH /expense/requests/{id}", s.updateExpenseRequest)
	mux.HandleFunc("POST /expense/requests/{id}/transition", s.transitionExpenseRequest)
	mux.HandleFunc("GET /expense/summary", s.expenseSummary)
	mux.HandleFunc("POST /expense/requests/{id}/assist", s.assistDraft)
	mux.HandleFunc("POST /expense/requests/{id}/classify", s.classifyRequest)
	mux.HandleFunc("PUT /expense/requests/{id}/image", s.setRequestImage)
	mux.HandleFunc("DELETE /expense/requests/{id}/image", s.clearRequestImage)
	mux.HandleFunc("POST /expense/requests/{id}/register-inventory", s.registerInventory)
	mux.HandleFunc("POST /expense/requests/{id}/register-asset", s.registerAsset)
	mux.HandleFunc("GET /assets", s.listAssets)
	mux.HandleFunc("POST /assets", s.createAsset)
	mux.HandleFunc("GET /assets/{id}", s.getAsset)
	mux.HandleFunc("PATCH /assets/{id}", s.updateAsset)
	mux.HandleFunc("PUT /assets/{id}/users", s.setAssetUsers)
	mux.HandleFunc("POST /assets/{id}/assign-members", s.assignAssetMembers)
	mux.HandleFunc("PATCH /assets/{id}/buyer", s.changeAssetBuyer)
	mux.HandleFunc("PATCH /expense/requests/{id}/buyer", s.changeRequestBuyer)
	mux.HandleFunc("POST /expense/years/{id}/transfers", s.createBudgetTransfer)
	mux.HandleFunc("GET /expense/years/{id}/transfers", s.listBudgetTransfers)
	mux.HandleFunc("PATCH /expense/years/{id}/transfer-policy", s.setTransferPolicy)
	mux.HandleFunc("POST /expense/requests/{id}/paper-receipt", s.declarePaperReceipt)
	mux.HandleFunc("POST /expense/requests/{id}/paper-receipt/received", s.receivePaperReceipt)
	mux.HandleFunc("GET /expense/sync", s.syncStatus)
	mux.HandleFunc("GET /expense/legacy-buyers", s.legacyBuyers)
	mux.HandleFunc("POST /expense/legacy-buyers/link", s.linkLegacyBuyer)
	mux.HandleFunc("POST /expense/legacy-buyers/unlink", s.unlinkLegacyBuyer)
	mux.HandleFunc("GET /expense/unsettled", s.unsettledByBuyer)
	mux.HandleFunc("POST /expense/imports", s.createImport)
	mux.HandleFunc("GET /expense/imports", s.listImports)
	mux.HandleFunc("GET /expense/imports/{id}", s.getImport)
	mux.HandleFunc("GET /expense/integrity", s.integrityStatus)
	mux.HandleFunc("POST /expense/integrity/run", s.runIntegrity)
	mux.HandleFunc("POST /expense/sync/{id}/retry", s.syncRetry)
	mux.HandleFunc("POST /expense/product-info", s.productInfo)
	mux.HandleFunc("GET /expense/product-image", s.productImage)
	mux.HandleFunc("POST /expense/requests/{id}/receipts", s.uploadReceipt)
	mux.HandleFunc("GET /expense/requests/{id}/receipts", s.listReceipts)
	mux.HandleFunc("POST /expense/requests/{id}/receipts/decision", s.decideReceipts)
	mux.HandleFunc("GET /expense/receipts/{id}/file", s.receiptFile)
	mux.HandleFunc("GET /admin/contents/published-search", s.searchPublishedContents)
	mux.HandleFunc("GET /admin/legacy-authors", s.listLegacyAuthors)
	mux.HandleFunc("POST /admin/legacy-authors/{id}/permit", s.permitLegacyAuthor)
	mux.HandleFunc("POST /admin/legacy-authors/{id}/withdraw", s.withdrawLegacyAuthor)
	mux.HandleFunc("PUT /admin/legacy-authors/{id}/link", s.linkLegacyAuthor)
	mux.HandleFunc("DELETE /admin/legacy-authors/{id}/link", s.unlinkLegacyAuthor)
	mux.HandleFunc("GET /me/profile", s.getMyProfile)
	mux.HandleFunc("PATCH /me/profile", s.patchMyProfile)
	mux.HandleFunc("PUT /me/profile/visibility", s.putVisibility)
	mux.HandleFunc("GET /me/profile/public-credit-consent", s.getConsent)
	mux.HandleFunc("PUT /me/profile/public-credit-consent", s.putConsent)
	mux.HandleFunc("POST /me/profile/links", s.createLink)
	mux.HandleFunc("PATCH /me/profile/links/{id}", s.updateLink)
	mux.HandleFunc("DELETE /me/profile/links/{id}", s.deleteLink)
	mux.HandleFunc("POST /me/devices", s.createDevice)
	mux.HandleFunc("PATCH /me/devices/{id}", s.updateDevice)
	mux.HandleFunc("DELETE /me/devices/{id}", s.deleteDevice)
	mux.HandleFunc("POST /auth/reset-password", s.resetPassword)
	mux.HandleFunc("GET /admin/users", s.listUsers)
	mux.HandleFunc("POST /admin/users", s.createUser)
	mux.HandleFunc("POST /admin/users/{id}/invite-link", s.inviteLink)
	mux.HandleFunc("POST /admin/users/{id}/reset-link", s.resetLink)
	mux.HandleFunc("PATCH /admin/users/{id}/status", s.setStatus)
	mux.HandleFunc("PUT /admin/users/{id}/editor-role", s.editorRole)
	mux.HandleFunc("PUT /owner/users/{id}/admin-role", s.adminRole)
	mux.HandleFunc("POST /owner/transfers", s.createTransfer)
	mux.HandleFunc("POST /owner/transfers/{id}/cancel", s.cancelTransfer)
	mux.HandleFunc("GET /owner/transfers/incoming", s.incomingTransfers)
	mux.HandleFunc("POST /owner/transfers/{id}/accept", s.acceptTransfer)
	// 未定義のパス・メソッドはJSONの404/405
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
	})
	return httpx.WithRequestID(s.recoverer(s.bodyAndType(s.originCheck(s.authenticate(mux)))))
}

func (s *server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				// panicの内容にはリクエストの値が入り得るため、種別だけを記録する。
				s.Log.Error("ハンドラーでpanic", "requestId", httpx.RequestID(r.Context()))
				httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "サーバーでエラーが発生しました")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// bodyAndType は本文サイズを制限し、本文を持つ状態変更リクエストはJSONのみ受け付ける。
func (s *server) bodyAndType(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/media" {
			// 画像のアップロードだけは、生のバイト列（JSON以外）と大きな本文を受ける。上限・形式の検査はハンドラー側
			r.Body = http.MaxBytesReader(w, r.Body, media.MaxBytes(media.CMS)+4096)
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/expense/requests/") && strings.HasSuffix(r.URL.Path, "/receipts") {
			// 領収書のアップロード（multipart/form-data）。本文の上限・形式の検査はハンドラー側（10MiB・マジックバイト）
			if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
				httpx.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "multipart/form-dataで送信してください")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if httpx.IsUnsafe(r.Method) && r.ContentLength != 0 {
			if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
				httpx.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "JSONで送信してください")
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// originCheck は状態変更リクエストのOriginを検証する（未認証のログイン等も対象。ログインCSRF対策）。
func (s *server) originCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpx.IsUnsafe(r.Method) && !httpx.OriginAllowed(r, s.Cfg.AllowedOrigin) {
			httpx.Error(w, r, http.StatusForbidden, "ORIGIN_NOT_ALLOWED", "このサイトからの操作のみ受け付けます")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authenticate はセッションCookieがあれば検証してコンテキストへ入れる。無効なCookieは匿名として扱う。
// 認証済みの状態変更リクエストは X-CSRF-Token も検証する。
func (s *server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(s.cookieName())
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		id, err := s.Sessions.Validate(r.Context(), c.Value)
		if err != nil {
			if !errors.Is(err, session.ErrInvalid) {
				s.Log.Error("セッション検証に失敗", "requestId", httpx.RequestID(r.Context()))
				httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "サーバーでエラーが発生しました")
				return
			}
			next.ServeHTTP(w, r) // 期限切れ・失効・停止は匿名として扱い、ハンドラー側で401にする
			return
		}
		if httpx.IsUnsafe(r.Method) && !isPublicUnsafe(r) && !session.VerifyCSRF(c.Value, r.Header.Get("X-CSRF-Token")) {
			httpx.Error(w, r, http.StatusForbidden, "CSRF_FAILED", "操作を確認できませんでした。ページを読み込み直してください")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authKey, authCtx{Identity: id, Token: c.Value})))
	})
}

// isPublicUnsafe は未認証でも使う状態変更エンドポイント（CSRFトークンは持てない。Origin検証のみ）。
func isPublicUnsafe(r *http.Request) bool {
	switch r.URL.Path {
	case "/auth/login", "/auth/accept-invite", "/auth/reset-password":
		return true
	}
	return false
}

// authorize は認可表で判断し、拒否ならレスポンスを書いて false を返す。未認証は401、権限不足は403。
func (s *server) authorize(w http.ResponseWriter, r *http.Request, action string, res authz.Resource) (authCtx, bool) {
	a, ok := authFrom(r.Context())
	subject := authz.Anonymous
	if ok {
		subject = a.Identity.Subject()
	}
	d := authz.Decide(subject, action, res)
	if d.Allowed {
		return a, true
	}
	if d.Reason == authz.ReasonUnauthed || d.Reason == authz.ReasonInactive {
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "ログインが必要です")
	} else {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "この操作を行う権限がありません")
	}
	return authCtx{}, false
}
