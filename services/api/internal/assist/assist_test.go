package assist

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 偽のAnthropic。本物には接続しない。
func TestClaudeRequestShapeAndResponseParsing(t *testing.T) {
	var gotKey, gotVer, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey, gotVer = r.Header.Get("x-api-key"), r.Header.Get("anthropic-version")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"model":"claude-sonnet-5-5","content":[{"type":"text","text":"了解です"},{"type":"tool_use","name":"update_draft","input":{"title":"A"}}],"usage":{"input_tokens":1000,"output_tokens":200}}`))
	}))
	defer srv.Close()
	c := NewClaude("KEY-123", "claude-sonnet-5-5")
	c.Base = srv.URL
	resp, err := c.Complete(context.Background(), Request{System: "sys", MaxTokens: 100, Messages: []Message{{Role: "user", Text: "こんにちは"}},
		Tools: []Tool{{Name: "update_draft", Description: "d", Schema: json.RawMessage(`{"properties":{"title":{"type":"string"}}}`)}}})
	if err != nil || resp.Text != "了解です" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "update_draft" || resp.Usage.InputTokens != 1000 {
		t.Fatalf("%+v %v", resp, err)
	}
	if gotKey != "KEY-123" || gotVer != "2023-06-01" || !strings.Contains(gotBody, `"input_schema"`) || !strings.Contains(gotBody, `"type":"object"`) {
		t.Errorf("リクエスト: %q %q %s", gotKey, gotVer, gotBody)
	}
	// 1000×2000+200×10000=4,000,000 → /1000 = 4,000マイクロドル（$0.004）
	if got := CostMicroUSD("claude-sonnet-5-5", resp.Usage); got != 4000 {
		t.Errorf("金額: %d", got)
	}
	if CostMicroUSD("unknown", Usage{InputTokens: 1000}) != CostMicroUSD("claude-opus-5-5", Usage{InputTokens: 1000}) {
		t.Error("未知のモデルは安全側の単価で数える")
	}
}

func TestClaudeErrorsNeverLeakTheKey(t *testing.T) {
	for code, want := range map[int]error{402: ErrCreditExhausted} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		c := NewClaude("SECRET-KEY", "m")
		c.Base = srv.URL
		if _, err := c.Complete(context.Background(), Request{}); !errors.Is(err, want) {
			t.Errorf("%d: %v", code, err)
		}
		srv.Close()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("SECRET-KEY echoed"))
	}))
	defer srv.Close()
	c := NewClaude("SECRET-KEY", "m")
	c.Base = srv.URL
	if _, err := c.Complete(context.Background(), Request{}); err == nil || strings.Contains(err.Error(), "SECRET-KEY") {
		t.Errorf("エラーにキーが含まれる: %v", err)
	}
	if _, err := (&Claude{}).Complete(context.Background(), Request{}); !errors.Is(err, ErrDisabled) {
		t.Errorf("キー未設定: %v", err)
	}
}
