//go:build integration

package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"log/slog"

	"github.com/nu-digital/nu_app/services/api/internal/agentapi"
)

// ぬるのサービストークン（NUL-18）は、/api/v1 のどのルートも通さない（認証はCookieのセッションだけ）。
// ルートは api.go の登録から機械的に拾う（足したルートも自動で検査される）。公開（/public・/auth）は、そもそもトークン不要なので除く。
func TestAgentTokenOpensNoApiV1Route(t *testing.T) {
	e := newEnv(t, opts{})
	src, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/[^"]*)"`)
	routes := re.FindAllStringSubmatch(string(src), -1)
	if len(routes) < 50 {
		t.Fatalf("ルートを拾えていない: %d", len(routes))
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	checked := 0
	for _, m := range routes {
		method, path := m[1], param.ReplaceAllString(m[2], "00000000-0000-0000-0000-000000000001")
		if strings.HasPrefix(path, "/public/") || strings.HasPrefix(path, "/auth/") {
			continue
		}
		body := ""
		if method != "GET" && method != "DELETE" {
			body = `{}`
		}
		rec := e.do(method, path, body, withHeader("Authorization", "Bearer any-agent-token"))
		if rec.Code < 400 {
			t.Errorf("%s %s がトークンで通った: %d", method, path, rec.Code)
		}
		if rec.Code != 401 && rec.Code != 403 && rec.Code != 404 && rec.Code != 405 && rec.Code != 400 {
			t.Errorf("%s %s: 想定外の応答 %d", method, path, rec.Code)
		}
		checked++
	}
	t.Logf("%d ルートをトークンで検査（全て拒否）", checked)
}

// /agent/v1/inventory は物品の案内だけ。貸している人（displayName等）・個体の識別番号・説明を含めない。
func TestAgentInventoryHasNoBorrowerOrPersonalData(t *testing.T) {
	e, admin, member := invSetup(t)
	code, it := e.newItem(admin, `{"name":"HDMIケーブル","mode":"quantity","totalQuantity":5,"location":"部室の棚","description":"秘密のメモ"}`)
	if code != 201 {
		t.Fatalf("物品作成: %d", code)
	}
	if rec := e.as(member, "POST", "/inventory/loans", fmt.Sprintf(`{"itemId":%q,"quantity":2}`, it.ID)); rec.Code != 201 && rec.Code != 200 {
		t.Fatalf("貸出: %d %s", rec.Code, rec.Body)
	}
	h := agentapi.New(agentapi.Deps{Pool: e.pool, TokenSHA256: agentapi.HashToken("tok"), Log: slog.Default()})
	r := httptest.NewRequest("GET", "/agent/v1/inventory?q=HDMI", nil)
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "HDMIケーブル") || !strings.Contains(body, `"available":3`) {
		t.Fatalf("物品と残数(5-2=3)が返るはず: %d %s", w.Code, body)
	}
	for _, bad := range []string{"member.example", "displayName", "borrower", "秘密のメモ", "serial", "assetTag"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(bad)) {
			t.Errorf("応答に含めてはいけない項目 %q: %s", bad, body)
		}
	}
}
