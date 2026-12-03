// Package agentapi は、AIメンバー「ぬる」専用の**読み取り専用API**（/agent/v1）。DECISIONS NUL-18。
//
// 守り:
//   - 経路は /api/v1 とは**別**（main.go が / に直接載せる）。Nginxも管理アプリ/公開サイトの中継（/api/v1だけ）も通さないので、インターネット側から届かない。
//   - 認証は共通の**サービストークン**（Authorization: Bearer。APIにはSHA-256だけ置く）。Discordアカウントとの紐づけはしない（乗っ取り対策）。
//     X-Forwarded-For があるもの（プロキシ経由）は拒否する。トークンが未設定なら全て404（無効）。
//   - **許可リスト方式**: ここに書いたGETだけ。応答は専用のDTOで、個人情報（氏名・学生証番号・大学メール・最寄り駅・連絡先・会計・申請・
//     誰が借りているか）を含めない。項目を足すときは agentapi_test のDTO検査も更新してレビューを通す。
//   - 既存の /api/v1 はCookieのセッションだけを認証に使うので、このトークンではどのルートも通らない（integrationテストで全ルートを検査）。
package agentapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/store"
)

type Deps struct {
	Pool *pgxpool.Pool
	// TokenSHA256 はサービストークンのSHA-256（16進）。空ならAPI全体が無効（404）。
	TokenSHA256 string
	Log         *slog.Logger
}

// HashToken はトークンのSHA-256（16進）。運用責任者がトークンを作ったとき、この値をAGENT_API_TOKEN_SHA256に置く。
func HashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

type server struct{ Deps }

// New は /agent/v1/ 配下のハンドラーを返す（呼び出し側が / に載せる。パスはそのまま /agent/v1/...）。
func New(d Deps) http.Handler {
	s := &server{d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/inventory", s.inventory) // 許可リスト。ここに無いものは404/405
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.TokenSHA256 == "" {
			http.NotFound(w, r)
			return
		}
		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "UNAUTHORIZED"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *server) authorized(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
		return false // プロキシ経由（インターネット側）は受けない
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(HashToken(tok)), []byte(strings.ToLower(s.TokenSHA256))) == 1
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// InventoryItem は物品の案内用DTO。**貸している人・個体の識別番号・写真・説明の全文は含めない**。
type InventoryItem struct {
	Name      string `json:"name"`
	Category  string `json:"category"`
	Location  string `json:"location"` // 保管場所
	Available int64  `json:"available"`
	Total     int64  `json:"total"`
	Path      string `json:"path"` // ポータル内のページ（例 /inventory/<id>）。ぬるはこれを案内するだけ（操作は本人がログインして行う）
}

const maxQ = 100

func (s *server) inventory(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > maxQ {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST"})
		return
	}
	limit := 10
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 20 {
			limit = n
		}
	}
	rows, err := store.New(s.Pool).ListInventoryItems(r.Context(), store.ListInventoryItemsParams{
		Q: likeEscape(q), Sort: "name", RowLimit: int32(limit), UserID: pgtype.UUID{}})
	if err != nil {
		s.Log.Error("ぬる用の物品一覧に失敗しました")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "INTERNAL"})
		return
	}
	out := make([]InventoryItem, 0, len(rows))
	for _, x := range rows {
		total := int64(x.TotalQuantity)
		if x.Mode != "quantity" {
			total = x.UnitCount
		}
		out = append(out, InventoryItem{Name: x.Name, Category: x.Category, Location: x.Location, Available: x.Available, Total: total, Path: "/inventory/" + x.ID.String()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
