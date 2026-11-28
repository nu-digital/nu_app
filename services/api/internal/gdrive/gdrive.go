// Package gdrive は、領収書をGoogle Driveに保存・取得する最小のクライアント（OAuthのリフレッシュトークン）。標準ライブラリだけで動く。
// 設計: docs/design/phase3-accounting.md §11.4。スコープは drive.file（このアプリが作ったファイル・フォルダだけ）。
// **領収書の原本は改変しない**（圧縮・変換なしでそのまま保存する）。認証情報は環境変数から渡し、ログ・エラー文言に出さない。
package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Store は領収書の保存先の操作（試験では偽物に差し替える）。
type Store interface {
	// EnsureFolder は parent の中の name のフォルダのIDを返す（無ければ作る）。parent が空ならルートフォルダの中。
	EnsureFolder(ctx context.Context, parent, name string) (string, error)
	// Upload はファイルをそのまま保存してIDを返す。
	Upload(ctx context.Context, parent, name, mime string, data []byte) (string, error)
	// Download はファイルの中身を返す（上限 max バイト）。
	Download(ctx context.Context, fileID string, max int64) ([]byte, error)
	// Exists はファイルが存在し、ゴミ箱に入っていないか（整合性チェック用）。
	Exists(ctx context.Context, fileID string) (bool, error)
	// Root はルートフォルダのID。
	Root() string
}

var (
	// ErrNotConfigured は認証情報が未設定（連携は無効）。
	ErrNotConfigured = errors.New("Google Driveの連携が設定されていません")
	// ErrAuthRevoked は認可が取り消された・失効した（invalid_grant）。再認可が必要。
	ErrAuthRevoked = errors.New("Googleの認可が失効しています（再認可が必要です）")
)

// Config は接続設定。TokenURL・APIBase・UploadBase は試験で差し替える（既定は本番のGoogle）。
type Config struct {
	ClientID, ClientSecret, RefreshToken, RootFolderID string
	TokenURL, APIBase, UploadBase                      string
	HTTP                                               *http.Client
	Now                                                func() time.Time
}

// Enabled は必要な値がそろっているか。
func (c Config) Enabled() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.RefreshToken != "" && c.RootFolderID != ""
}

type Client struct {
	cfg   Config
	mu    sync.Mutex
	token string
	exp   time.Time
}

func New(cfg Config) (*Client, error) {
	if !cfg.Enabled() {
		return nil, ErrNotConfigured
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = "https://oauth2.googleapis.com/token"
	}
	if cfg.APIBase == "" {
		cfg.APIBase = "https://www.googleapis.com/drive/v3"
	}
	if cfg.UploadBase == "" {
		cfg.UploadBase = "https://www.googleapis.com/upload/drive/v3"
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Client{cfg: cfg}, nil
}

func (c *Client) Root() string { return c.cfg.RootFolderID }

// AccessToken は、Google APIを呼ぶためのアクセストークン（Sheetsなど、同じOAuthの認可を使う別のクライアントも使う）。
func (c *Client) AccessToken(ctx context.Context) (string, error) { return c.accessToken(ctx) }

// accessToken はアクセストークン（1時間。期限の1分前に更新）。リフレッシュトークンが失効していれば ErrAuthRevoked。
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.cfg.Now().Before(c.exp.Add(-time.Minute)) {
		return c.token, nil
	}
	form := url.Values{"client_id": {c.cfg.ClientID}, "client_secret": {c.cfg.ClientSecret}, "refresh_token": {c.cfg.RefreshToken}, "grant_type": {"refresh_token"}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return "", errors.New("Googleの認証サーバーに接続できません")
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&t)
	if t.Error == "invalid_grant" {
		return "", ErrAuthRevoked
	}
	if resp.StatusCode != 200 || t.AccessToken == "" {
		return "", fmt.Errorf("Googleの認証に失敗しました（HTTP %d）", resp.StatusCode) // 応答の本文・トークンは含めない
	}
	c.token, c.exp = t.AccessToken, c.cfg.Now().Add(time.Duration(t.ExpiresIn)*time.Second)
	return c.token, nil
}

func (c *Client) do(ctx context.Context, req *http.Request) (*http.Response, error) {
	tok, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return nil, errors.New("Google Driveに接続できません")
	}
	return resp, nil
}

// escapeQuery はDriveの検索式の文字列リテラル用（\ と ' をエスケープ）。
func escapeQuery(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

func (c *Client) EnsureFolder(ctx context.Context, parent, name string) (string, error) {
	if parent == "" {
		parent = c.cfg.RootFolderID
	}
	q := fmt.Sprintf("name = '%s' and '%s' in parents and mimeType = 'application/vnd.google-apps.folder' and trashed = false", escapeQuery(name), escapeQuery(parent))
	req, _ := http.NewRequest(http.MethodGet, c.cfg.APIBase+"/files?fields=files(id)&pageSize=1&q="+url.QueryEscape(q), nil)
	resp, err := c.do(ctx, req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("フォルダの検索に失敗しました（HTTP %d）", resp.StatusCode)
	}
	var list struct{ Files []struct{ ID string } }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&list)
	if len(list.Files) > 0 {
		return list.Files[0].ID, nil
	}
	body, _ := json.Marshal(map[string]any{"name": name, "mimeType": "application/vnd.google-apps.folder", "parents": []string{parent}})
	req, _ = http.NewRequest(http.MethodPost, c.cfg.APIBase+"/files?fields=id", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp2, err := c.do(ctx, req)
	if err != nil {
		return "", err
	}
	defer resp2.Body.Close()
	var out struct{ ID string }
	_ = json.NewDecoder(io.LimitReader(resp2.Body, 1<<16)).Decode(&out)
	if resp2.StatusCode != 200 || out.ID == "" {
		return "", fmt.Errorf("フォルダの作成に失敗しました（HTTP %d）", resp2.StatusCode)
	}
	return out.ID, nil
}

func (c *Client) Upload(ctx context.Context, parent, name, mime string, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	meta, _ := json.Marshal(map[string]any{"name": name, "parents": []string{parent}})
	h := textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}}
	p, _ := mw.CreatePart(h)
	_, _ = p.Write(meta)
	h2 := textproto.MIMEHeader{"Content-Type": {mime}}
	p2, _ := mw.CreatePart(h2)
	_, _ = p2.Write(data) // 原本をそのまま（圧縮・変換しない）
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, c.cfg.UploadBase+"/files?uploadType=multipart&fields=id,size", &buf)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
	resp, err := c.do(ctx, req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct{ ID, Size string }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
	if resp.StatusCode != 200 || out.ID == "" {
		return "", fmt.Errorf("Driveへの保存に失敗しました（HTTP %d）", resp.StatusCode)
	}
	return out.ID, nil
}

func (c *Client) Download(ctx context.Context, fileID string, max int64) ([]byte, error) {
	req, _ := http.NewRequest(http.MethodGet, c.cfg.APIBase+"/files/"+url.PathEscape(fileID)+"?alt=media", nil)
	resp, err := c.do(ctx, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Driveから取得できませんでした（HTTP %d）", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, errors.New("ファイルが大きすぎます")
	}
	return b, nil
}

func (c *Client) Exists(ctx context.Context, fileID string) (bool, error) {
	req, _ := http.NewRequest(http.MethodGet, c.cfg.APIBase+"/files/"+url.PathEscape(fileID)+"?fields=id,trashed", nil)
	resp, err := c.do(ctx, req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return false, nil
	}
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("確認に失敗しました（HTTP %d）", resp.StatusCode)
	}
	var out struct{ Trashed bool }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
	return !out.Trashed, nil
}
