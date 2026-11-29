// Package assist は、申請の下書きを整えるAI（Claude）の呼び出し。標準ライブラリだけ。
// 設計: docs/design/phase3-accounting.md §7・§20。**AIに渡す道具は「下書きの更新（update_draft）」だけ**で、申請の確定・承認・領収書の確認・精算・
// Drive・Sheets・Discord・DBの直接操作の手段を持たない。金額の計算はAIにさせない（アプリが計算する）。
// 開発・CI・テストでは実際のClaude APIを呼ばない（偽のクライアントで試験する）。APIキーは環境変数だけ（ログ・DB・エラー文言に出さない）。
package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Message は対話の1発言。Role は user か assistant。
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Tool はAIに渡す道具の定義。
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage // JSON Schema（properties・required）
}

// ToolCall はAIが呼びたい道具と引数（検証されていない入力。呼び出し側が必ず検証する）。
type ToolCall struct {
	Name  string
	Input json.RawMessage
}

// Usage は使用量（予算の記録用）。
type Usage struct{ InputTokens, OutputTokens, WebSearches int64 }

type Request struct {
	System    string
	Messages  []Message
	Tools     []Tool
	MaxTokens int
}

type Response struct {
	Text      string
	ToolCalls []ToolCall
	Usage     Usage
	Model     string
}

// Chat はAIの窓口（本物と偽物）。
type Chat interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// ErrDisabled はAPIキーが未設定。ErrCreditExhausted はAPIの残高切れ。
var (
	ErrDisabled        = errors.New("AI補助は設定されていません")
	ErrCreditExhausted = errors.New("AI補助の利用枠がなくなりました")
)

// Claude はAnthropicのMessages API（実クライアント）。
type Claude struct {
	APIKey string
	Model  string
	Base   string // 試験で差し替え。既定は https://api.anthropic.com
	HTTP   *http.Client
}

func NewClaude(apiKey, model string) *Claude {
	return &Claude{APIKey: apiKey, Model: model, Base: "https://api.anthropic.com", HTTP: &http.Client{Timeout: 60 * time.Second}}
}

func (c *Claude) Complete(ctx context.Context, req Request) (Response, error) {
	if c.APIKey == "" {
		return Response{}, ErrDisabled
	}
	type content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type msg struct {
		Role    string    `json:"role"`
		Content []content `json:"content"`
	}
	var msgs []msg
	for _, m := range req.Messages {
		msgs = append(msgs, msg{Role: m.Role, Content: []content{{Type: "text", Text: m.Text}}})
	}
	tools := make([]map[string]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		var sch map[string]any
		_ = json.Unmarshal(t.Schema, &sch)
		sch["type"] = "object"
		tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": sch})
	}
	body, _ := json.Marshal(map[string]any{"model": c.Model, "max_tokens": req.MaxTokens, "system": req.System, "messages": msgs, "tools": tools})
	hr, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/v1/messages", bytes.NewReader(body))
	hr.Header.Set("x-api-key", c.APIKey)
	hr.Header.Set("anthropic-version", "2023-06-01")
	hr.Header.Set("content-type", "application/json")
	resp, err := c.HTTP.Do(hr)
	if err != nil {
		return Response{}, errors.New("AIに接続できません")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == 402 {
		return Response{}, ErrCreditExhausted
	}
	if resp.StatusCode != 200 {
		return Response{}, fmt.Errorf("AIの呼び出しに失敗しました（HTTP %d）", resp.StatusCode) // 本文・キーは含めない
	}
	var out struct {
		Model   string `json:"model"`
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		Usage struct {
			In  int64 `json:"input_tokens"`
			Out int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return Response{}, errors.New("AIの応答を読めませんでした")
	}
	r := Response{Model: out.Model, Usage: Usage{InputTokens: out.Usage.In, OutputTokens: out.Usage.Out}}
	for _, c := range out.Content {
		switch c.Type {
		case "text":
			r.Text += c.Text
		case "tool_use":
			r.ToolCalls = append(r.ToolCalls, ToolCall{Name: c.Name, Input: c.Input})
		}
	}
	return r, nil
}

// 単価（$/MTok×1000。ぬるの budget.Prices と同じ。2026-11-27時点の公開価格）。未知のモデルは最も高い単価で数える（安全側）。
var prices = map[string][2]int64{
	"claude-sonnet-5-5": {2000, 10000},
	"claude-haiku-5-5":  {100, 500},
	"claude-opus-5-5":   {4000, 20000},
}

// CostMicroUSD は使用量の金額（マイクロドル。切り上げ）。
func CostMicroUSD(model string, u Usage) int64 {
	p, ok := prices[model]
	if !ok {
		p = prices["claude-opus-5-5"]
	}
	return (u.InputTokens*p[0]+u.OutputTokens*p[1]+999)/1000 + u.WebSearches*webSearchMicroUSD
}

// webSearchMicroUSD はWeb検索1回の料金（$10/1000回 = 10,000マイクロドル。2026-11時点の公開価格）。
const webSearchMicroUSD = 10_000
