package agentapi

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func call(h http.Handler, method, path string, hdr map[string]string) int {
	r := httptest.NewRequest(method, path, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// トークン未設定なら無効(404)。誤ったトークン・無し・プロキシ経由は拒否。許可リスト外・POSTは通らない。
func TestAuthAndAllowlist(t *testing.T) {
	if c := call(New(Deps{}), "GET", "/agent/v1/inventory", nil); c != 404 {
		t.Errorf("未設定は404: %d", c)
	}
	h := New(Deps{TokenSHA256: HashToken("secret-token")})
	good := map[string]string{"Authorization": "Bearer secret-token"}
	for name, tc := range map[string]struct {
		method, path string
		hdr          map[string]string
		want         int
	}{
		"tokenなし":   {"GET", "/agent/v1/inventory", nil, 401},
		"誤ったtoken":  {"GET", "/agent/v1/inventory", map[string]string{"Authorization": "Bearer nope"}, 401},
		"Bearer以外":  {"GET", "/agent/v1/inventory", map[string]string{"Authorization": "Basic c2VjcmV0LXRva2Vu"}, 401},
		"プロキシ経由は拒否": {"GET", "/agent/v1/inventory", map[string]string{"Authorization": "Bearer secret-token", "X-Forwarded-For": "1.2.3.4"}, 401},
		"許可リスト外はない": {"GET", "/agent/v1/members", good, 404},
		"管理系はない":    {"GET", "/agent/v1/admin/users", good, 404},
		"書き込みはない":   {"POST", "/agent/v1/inventory", good, 405},
	} {
		if c := call(h, tc.method, tc.path, tc.hdr); c != tc.want {
			t.Errorf("%s: %d（期待 %d）", name, c, tc.want)
		}
	}
}

// DTOに個人情報・貸出者・個体識別番号の項目を足さない（足すなら、このテストとレビューを通す）。
func TestInventoryDTOHasNoPersonalFields(t *testing.T) {
	var names []string
	rt := reflect.TypeOf(InventoryItem{})
	for i := 0; i < rt.NumField(); i++ {
		names = append(names, rt.Field(i).Tag.Get("json"))
	}
	want := []string{"name", "category", "location", "available", "total", "path"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("DTOの項目が変わった（個人情報を含めていないか確認）: %v", names)
	}
}
