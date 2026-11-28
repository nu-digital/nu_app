// Package gsheets は、Google Sheets API（values）の最小のクライアント。会計台帳（支出管理シート）への反映に使う。標準ライブラリだけ。
// **書き込みは常に valueInputOption=RAW**（入力された文字列を数式として解釈させない。商品名などに「=」で始まる文字があっても実行されない）。
// 既存の数式・入力規則・書式には触れない（値の書き込みだけ。行の挿入・削除・書式の変更はしない）。
package gsheets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TokenSource はアクセストークンの取得元（gdrive.Client が満たす）。
type TokenSource interface {
	AccessToken(ctx context.Context) (string, error)
}

// Sheet は台帳の読み書き（試験では偽物に差し替える）。範囲はA1形式（例: 支出管理!A2:N2）。
type Sheet interface {
	Read(ctx context.Context, a1 string) ([][]string, error)
	// Update は範囲の値を上書きする（RAW）。
	Update(ctx context.Context, a1 string, row []any) error
	// Append は表の末尾に1行を追加し、追加された範囲（例: 支出管理!A126:N126）を返す（RAW・INSERT_ROWS）。
	Append(ctx context.Context, a1 string, row []any) (string, error)
}

type Client struct {
	SpreadsheetID string
	Tokens        TokenSource
	HTTP          *http.Client
	Base          string // 試験で差し替え。既定は本番のGoogle
}

func New(spreadsheetID string, tokens TokenSource) *Client {
	return &Client{SpreadsheetID: spreadsheetID, Tokens: tokens, HTTP: &http.Client{Timeout: 30 * time.Second}, Base: "https://sheets.googleapis.com/v4/spreadsheets"}
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	tok, err := c.Tokens.AccessToken(ctx)
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, c.Base+"/"+url.PathEscape(c.SpreadsheetID)+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("Google Sheetsに接続できません")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == 429 {
		return ErrRateLimited
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("Google Sheetsの操作に失敗しました（HTTP %d）", resp.StatusCode) // 応答本文・トークンは含めない
	}
	if out != nil {
		_ = json.Unmarshal(b, out)
	}
	return nil
}

// ErrRateLimited はAPIの利用制限（再試行する）。
var ErrRateLimited = errors.New("Google Sheetsの利用制限に達しました（しばらくしてから再試行します）")

func (c *Client) Read(ctx context.Context, a1 string) ([][]string, error) {
	var out struct{ Values [][]any }
	if err := c.do(ctx, http.MethodGet, "/values/"+url.PathEscape(a1)+"?valueRenderOption=UNFORMATTED_VALUE", nil, &out); err != nil {
		return nil, err
	}
	res := make([][]string, len(out.Values))
	for i, r := range out.Values {
		for _, v := range r {
			res[i] = append(res[i], fmt.Sprint(v))
		}
	}
	return res, nil
}

func (c *Client) Update(ctx context.Context, a1 string, row []any) error {
	return c.do(ctx, http.MethodPut, "/values/"+url.PathEscape(a1)+"?valueInputOption=RAW", map[string]any{"range": a1, "majorDimension": "ROWS", "values": [][]any{row}}, nil)
}

func (c *Client) Append(ctx context.Context, a1 string, row []any) (string, error) {
	var out struct {
		Updates struct{ UpdatedRange string }
	}
	if err := c.do(ctx, http.MethodPost, "/values/"+url.PathEscape(a1)+":append?valueInputOption=RAW&insertDataOption=INSERT_ROWS", map[string]any{"majorDimension": "ROWS", "values": [][]any{row}}, &out); err != nil {
		return "", err
	}
	if out.Updates.UpdatedRange == "" {
		return "", errors.New("追加した範囲を取得できませんでした")
	}
	return out.Updates.UpdatedRange, nil
}

// RowOf は "支出管理!A126:N126" から行番号（126）を取り出す。
func RowOf(a1 string) (int, bool) {
	i := strings.LastIndex(a1, "!")
	r := a1[i+1:]
	var n int
	var col string
	if _, err := fmt.Sscanf(strings.SplitN(r, ":", 2)[0], "%1s%d", &col, &n); err == nil && n > 0 {
		return n, true
	}
	// 列が複数文字（AA等）のケース
	digits := strings.TrimLeft(strings.SplitN(r, ":", 2)[0], "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if v, err := fmt.Sscanf(digits, "%d", &n); err == nil && v == 1 && n > 0 {
		return n, true
	}
	return 0, false
}
