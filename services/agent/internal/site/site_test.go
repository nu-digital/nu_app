package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchPublicItems(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/v1/public/contents" {
			t.Errorf("公開APIだけを読むはず: %s", r.URL.Path)
		}
		w.Write([]byte(`{"items":[
		 {"type":"article","section":"blog","slug":"a","title":"展示ポスターの制作記","summary":"水彩で描いた","author":"nu_digital","date":{"label":"2026年11月"}},
		 {"type":"work","section":"project","slug":"b","title":"ゲームジャム作品","summary":"Unityで制作","author":"あおい","date":{"label":"2026年10月"}}],"nextCursor":null}`))
	}))
	defer srv.Close()
	c := &Client{APIURL: srv.URL, SiteURL: "https://example.test"}
	got, err := c.Search(context.Background(), "ポスターの記事")
	if err != nil || len(got) != 1 || got[0].Slug != "a" {
		t.Fatalf("%+v %v", got, err)
	}
	if u := c.URL(got[0]); u != "https://example.test/blog/a" {
		t.Fatal(u)
	}
	if got, _ := c.Search(context.Background(), "Unity"); len(got) != 1 || got[0].Slug != "b" {
		t.Fatalf("%+v", got)
	}
	if calls != 1 {
		t.Fatalf("キャッシュされるはず: %d", calls)
	}
	if got, _ := c.Search(context.Background(), "  "); got != nil {
		t.Fatal("空の検索は何も返さない")
	}
}

func TestAPIFailureIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if _, err := (&Client{APIURL: srv.URL, SiteURL: "x"}).Search(context.Background(), "ポスター"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatal(err)
	}
	if (&Client{}).Enabled() || (*Client)(nil).Enabled() {
		t.Fatal("未設定は無効")
	}
}
