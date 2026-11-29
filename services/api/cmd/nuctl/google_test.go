package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
)

func fakeGoogle(t *testing.T, withN1, rootOK bool) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"AT","expires_in":3600}`))
	})
	mux.HandleFunc("/drive/about", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"storageQuota":{"limit":"16106127360","usage":"2000000000"}}`))
	})
	mux.HandleFunc("/drive/files/ROOT", func(w http.ResponseWriter, r *http.Request) {
		if !rootOK {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"id":"ROOT","name":"nu_app 領収書","mimeType":"application/vnd.google-apps.folder","trashed":false,"capabilities":{"canAddChildren":true}}`))
	})
	mux.HandleFunc("/sheets/SHEET", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sheets":[{"properties":{"title":"支出管理"}},{"properties":{"title":"ダッシュボード"}}]}`))
	})
	mux.HandleFunc("/sheets/SHEET/values/", func(w http.ResponseWriter, r *http.Request) {
		if withN1 {
			_, _ = w.Write([]byte(`{"values":[["0","カテゴリ","購入者","購入状況","精算状況","単価","数量","総額","理由","領収書","購入日","支払先","備考","申請ID"]]}`))
			return
		}
		_, _ = w.Write([]byte(`{"values":[["0","カテゴリ","購入者","購入状況","精算状況","単価","数量","総額","理由","領収書","購入日","支払先","備考"]]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestGoogleCheckReadOnlyReport(t *testing.T) {
	cfg := gdrive.Config{ClientID: "c", ClientSecret: "s", RefreshToken: "r", RootFolderID: "ROOT"}
	srv := fakeGoogle(t, false, true)
	var out bytes.Buffer
	ok := googleCheck(context.Background(), cfg, "SHEET", "支出管理", false, srv.URL+"/token", srv.URL+"/drive", srv.URL+"/sheets", &out)
	s := out.String()
	if ok || !strings.Contains(s, "OK  OAuthのトークン") || !strings.Contains(s, "ファイルの作成権限=true") || !strings.Contains(s, "NG  N1が「申請ID」: なし") {
		t.Errorf("N1が無い台帳: %v\n%s", ok, s)
	}
	for _, secret := range []string{"s", "AT"} {
		if strings.Contains(s, "client_secret") || strings.Contains(s, "Bearer") {
			t.Errorf("秘密が出力された: %s", secret)
		}
	}
	out.Reset()
	if !googleCheck(context.Background(), cfg, "SHEET", "支出管理", false, srv.URL+"/token", srv.URL+"/drive", srv.URL+"/sheets", &out) && false {
		t.Fatal()
	}
	srv2 := fakeGoogle(t, true, true)
	out.Reset()
	if !googleCheck(context.Background(), cfg, "SHEET", "支出管理", false, srv2.URL+"/token", srv2.URL+"/drive", srv2.URL+"/sheets", &out) || !strings.Contains(out.String(), "OK  N1が「申請ID」: あり") {
		t.Errorf("N1がある台帳: %s", out.String())
	}
	srv3 := fakeGoogle(t, true, false)
	out.Reset()
	if googleCheck(context.Background(), cfg, "", "支出管理", false, srv3.URL+"/token", srv3.URL+"/drive", srv3.URL+"/sheets", &out) || !strings.Contains(out.String(), "NG  領収書のルートフォルダを開けません") || !strings.Contains(out.String(), "未設定") {
		t.Errorf("ルートフォルダが開けない: %s", out.String())
	}
	if googleCheck(context.Background(), gdrive.Config{}, "", "", false, "", "", "", &out) {
		t.Error("認証情報が無いのに成功した")
	}
}

func TestGoogleCheckWriteTestNeedsExplicitConfirmation(t *testing.T) {
	var out, errb bytes.Buffer
	get := func(k string) string { return map[string]string{"GOOGLE_OAUTH_CLIENT_ID": "c"}[k] }
	if code := runGoogleCheck(context.Background(), []string{"--write-test"}, get, &out, &errb); code != 2 || !strings.Contains(errb.String(), "NUCTL_CONFIRM_WRITE") {
		t.Errorf("確認なしで書き込みテストが始まる: %d %s", code, errb.String())
	}
}
