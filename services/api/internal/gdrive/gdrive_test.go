package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// 偽のGoogle（トークン・Drive）。本物には接続しない。
func fakeGoogle(t *testing.T, revoked bool) (*httptest.Server, *atomic.Int32, *[]string) {
	var tokens atomic.Int32
	var bodies []string
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		tokens.Add(1)
		if revoked || r.Form.Get("refresh_token") != "RT" || r.Form.Get("grant_type") != "refresh_token" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"AT","expires_in":3600}`))
	})
	mux.HandleFunc("/drive/files", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer AT" {
			w.WriteHeader(401)
			return
		}
		if r.Method == "GET" {
			if strings.Contains(r.URL.Query().Get("q"), "name = 'exists'") {
				_, _ = w.Write([]byte(`{"files":[{"id":"F-EXIST"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"files":[]}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		_, _ = w.Write([]byte(`{"id":"F-NEW"}`))
	})
	mux.HandleFunc("/upload/files", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/related") {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"id":"F-UP"}`))
	})
	mux.HandleFunc("/drive/files/F-UP", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("alt") == "media" {
			_, _ = w.Write([]byte("ORIGINAL-BYTES"))
			return
		}
		_, _ = w.Write([]byte(`{"id":"F-UP","trashed":false}`))
	})
	mux.HandleFunc("/drive/files/F-TRASH", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"F-TRASH","trashed":true}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &tokens, &bodies
}

func newClient(t *testing.T, srv *httptest.Server, rt string) *Client {
	c, err := New(Config{ClientID: "cid", ClientSecret: "secret", RefreshToken: rt, RootFolderID: "ROOT",
		TokenURL: srv.URL + "/token", APIBase: srv.URL + "/drive", UploadBase: srv.URL + "/upload"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNotConfiguredIsDisabled(t *testing.T) {
	if _, err := New(Config{ClientID: "x"}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("%v", err)
	}
}

func TestFlowEnsureFolderUploadDownloadExists(t *testing.T) {
	srv, tokens, bodies := fakeGoogle(t, false)
	c := newClient(t, srv, "RT")
	ctx := context.Background()
	if id, err := c.EnsureFolder(ctx, "", "exists"); err != nil || id != "F-EXIST" {
		t.Errorf("既存フォルダ: %q %v", id, err)
	}
	if id, err := c.EnsureFolder(ctx, "P", "new'folder"); err != nil || id != "F-NEW" {
		t.Errorf("新規フォルダ: %q %v", id, err)
	}
	if !strings.Contains((*bodies)[0], `"parents":["P"]`) {
		t.Errorf("親フォルダ: %s", (*bodies)[0])
	}
	data := []byte("%PDF-1.4 original \x00\x01\xff")
	id, err := c.Upload(ctx, "P", "2026-11-02_E-00001_1.pdf", "application/pdf", data)
	if err != nil || id != "F-UP" {
		t.Fatalf("アップロード: %q %v", id, err)
	}
	if !strings.Contains((*bodies)[1], string(data)) {
		t.Error("原本がそのまま送られていない")
	}
	if b, err := c.Download(ctx, "F-UP", 1<<20); err != nil || string(b) != "ORIGINAL-BYTES" {
		t.Errorf("ダウンロード: %q %v", b, err)
	}
	if _, err := c.Download(ctx, "F-UP", 3); err == nil {
		t.Error("上限を超える取得を許した")
	}
	if ok, err := c.Exists(ctx, "F-UP"); err != nil || !ok {
		t.Errorf("存在: %v %v", ok, err)
	}
	if ok, _ := c.Exists(ctx, "F-TRASH"); ok {
		t.Error("ゴミ箱のファイルを存在とした")
	}
	if ok, err := c.Exists(ctx, "F-NONE"); err != nil || ok {
		t.Errorf("存在しない: %v %v", ok, err)
	}
	if tokens.Load() != 1 {
		t.Errorf("アクセストークンを毎回取得している: %d回", tokens.Load())
	}
}

func TestRevokedGrantIsDetectedAndNeverLeaksSecrets(t *testing.T) {
	srv, _, _ := fakeGoogle(t, true)
	c := newClient(t, srv, "RT")
	_, err := c.EnsureFolder(context.Background(), "", "x")
	if !errors.Is(err, ErrAuthRevoked) {
		t.Fatalf("失効を検出できない: %v", err)
	}
	for _, s := range []string{"secret", "RT", "cid"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("エラーに秘密が含まれる: %v", err)
		}
	}
	srv2, _, _ := fakeGoogle(t, false)
	c2 := newClient(t, srv2, "WRONG")
	if _, err := c2.Upload(context.Background(), "P", "a", "image/png", []byte("x")); !errors.Is(err, ErrAuthRevoked) {
		t.Errorf("誤ったトークン: %v", err)
	}
	_ = json.Marshal
}
