package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
)

// nuctl google-check: 実環境のGoogle連携（Drive・Sheets）を、**既定は読み取りだけ**で確認する。VPS（本番の.env）で、運用者が手動で実行する。
//
//	nuctl google-check [--write-test]
//
// 確認すること（読み取りのみ）: ①OAuthのトークンの更新 ②Driveの容量 ③領収書のルートフォルダ（存在・ゴミ箱でない・作成の権限） ④台帳（SHEETS_LEDGER_ID）のタブの有無と1行目の見出し（N1が「申請ID」か）。
// `--write-test`を付け、かつ環境変数 NUCTL_CONFIRM_WRITE=yes のときだけ、ルートフォルダの中に「nu_app接続テスト（削除してよい）」というフォルダと小さなテキストファイルを1つ作る
// （DriveのUIで手動で削除する。**既存の領収書・台帳には触れない**）。手順は docs/design/phase3-accounting.md §26。
func runGoogleCheck(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("google-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.Bool("write-test", false, "接続テスト用のフォルダとファイルを1つ作る（NUCTL_CONFIRM_WRITE=yes も必要）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg := gdrive.Config{ClientID: getenv("GOOGLE_OAUTH_CLIENT_ID"), ClientSecret: getenv("GOOGLE_OAUTH_CLIENT_SECRET"), RefreshToken: getenv("GOOGLE_OAUTH_REFRESH_TOKEN"), RootFolderID: getenv("DRIVE_RECEIPTS_ROOT_FOLDER_ID")}
	if *write && getenv("NUCTL_CONFIRM_WRITE") != "yes" {
		fmt.Fprintln(stderr, "--write-test は Driveに書き込みます。実行する場合は NUCTL_CONFIRM_WRITE=yes を付けてください（書き込みの確認）")
		return 2
	}
	ok := googleCheck(ctx, cfg, getenv("SHEETS_LEDGER_ID"), valueOrStr(getenv("SHEETS_LEDGER_TAB"), "支出管理"), *write, "", "", "", stdout)
	if !ok {
		return 3
	}
	return 0
}

func valueOrStr(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

// googleCheck は確認の本体（試験では偽のGoogleのURLを渡す）。すべてOKなら true。
func googleCheck(ctx context.Context, cfg gdrive.Config, sheetID, tab string, write bool, tokenURL, driveBase, sheetsBase string, out io.Writer) bool {
	cfg.TokenURL = tokenURL
	cfg.APIBase = driveBase
	if driveBase == "" {
		driveBase = "https://www.googleapis.com/drive/v3"
	}
	if sheetsBase == "" {
		sheetsBase = "https://sheets.googleapis.com/v4/spreadsheets"
	}
	good := true
	say := func(ok bool, msg string) {
		mark := "OK  "
		if !ok {
			mark, good = "NG  ", false
		}
		fmt.Fprintln(out, mark+msg)
	}
	if !cfg.Enabled() {
		say(false, "Googleの認証情報（GOOGLE_OAUTH_CLIENT_ID・CLIENT_SECRET・REFRESH_TOKEN・DRIVE_RECEIPTS_ROOT_FOLDER_ID）が揃っていません")
		return false
	}
	c, err := gdrive.New(cfg)
	if err != nil {
		say(false, err.Error())
		return false
	}
	tok, err := c.AccessToken(ctx)
	if err != nil {
		say(false, "OAuthのトークンを更新できません: "+err.Error()) // 失効なら再認可（scripts/google-auth.sh）
		return false
	}
	say(true, "OAuthのトークンを更新できました（認可は有効）")
	hc := &http.Client{Timeout: 30 * time.Second}
	get := func(u string) (int, map[string]any) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := hc.Do(req)
		if err != nil {
			return 0, nil
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return resp.StatusCode, m
	}
	// Drive: 容量（メールアドレス等は表示しない）
	if code, m := get(driveBase + "/about?fields=storageQuota"); code == 200 {
		q, _ := m["storageQuota"].(map[string]any)
		say(true, fmt.Sprintf("Driveの容量: 使用 %s・上限 %s", gb(q["usage"]), gb(q["limit"])))
	} else {
		say(false, fmt.Sprintf("Driveの容量を取得できません（HTTP %d）", code))
	}
	// ルートフォルダ
	if code, m := get(driveBase + "/files/" + url.PathEscape(cfg.RootFolderID) + "?fields=id,name,mimeType,trashed,capabilities(canAddChildren)"); code == 200 {
		caps, _ := m["capabilities"].(map[string]any)
		isFolder := m["mimeType"] == "application/vnd.google-apps.folder"
		trashed, _ := m["trashed"].(bool)
		canAdd, _ := caps["canAddChildren"].(bool)
		say(isFolder && !trashed && canAdd, fmt.Sprintf("領収書のルートフォルダ「%v」: フォルダ=%v・ゴミ箱=%v・ファイルの作成権限=%v", m["name"], isFolder, trashed, canAdd))
	} else {
		say(false, fmt.Sprintf("領収書のルートフォルダを開けません（HTTP %d。drive.fileでは、このアプリが作ったフォルダだけ開けます）", code))
	}
	// 台帳（読み取りだけ）
	if sheetID == "" {
		fmt.Fprintln(out, "--  台帳（SHEETS_LEDGER_ID）は未設定のため、確認しません")
	} else {
		if code, m := get(sheetsBase + "/" + url.PathEscape(sheetID) + "?fields=sheets.properties.title"); code == 200 {
			found := false
			var titles []string
			if sh, ok := m["sheets"].([]any); ok {
				for _, s := range sh {
					p, _ := s.(map[string]any)["properties"].(map[string]any)
					t, _ := p["title"].(string)
					titles = append(titles, t)
					if t == tab {
						found = true
					}
				}
			}
			say(found, fmt.Sprintf("台帳のタブ: %v（同期先は「%s」: %v）", titles, tab, map[bool]string{true: "あり", false: "なし"}[found]))
			if found {
				if code, v := get(sheetsBase + "/" + url.PathEscape(sheetID) + "/values/" + url.PathEscape(tab+"!A1:N1")); code == 200 {
					var hdr []string
					if rows, ok := v["values"].([]any); ok && len(rows) > 0 {
						for _, c := range rows[0].([]any) {
							hdr = append(hdr, fmt.Sprint(c))
						}
					}
					hasID := len(hdr) >= 14 && hdr[13] == "申請ID"
					fmt.Fprintf(out, "--  1行目の見出し（%d列）: %v\n", len(hdr), hdr)
					say(hasID, "N1が「申請ID」: "+map[bool]string{true: "あり（同期できます）", false: "なし（同期の前に、N列に見出し「申請ID」を追加してください。**これはシートの変更なので、承認を得て、まずテスト用のコピーで**）"}[hasID])
				} else {
					say(false, fmt.Sprintf("台帳の見出しを読めません（HTTP %d）", code))
				}
			}
		} else {
			say(false, fmt.Sprintf("台帳を開けません（HTTP %d。spreadsheetsスコープ・共有・IDを確認）", code))
		}
	}
	if write {
		fid, err := c.EnsureFolder(ctx, "", "nu_app接続テスト（削除してよい）")
		if err != nil {
			say(false, "テスト用フォルダを作れません: "+err.Error())
			return false
		}
		file, err := c.Upload(ctx, fid, "connection-test.txt", "text/plain", []byte("nu_app connection test\n"))
		if err != nil {
			say(false, "テスト用ファイルを保存できません: "+err.Error())
			return false
		}
		exists, err := c.Exists(ctx, file)
		say(err == nil && exists, "書き込みテスト: フォルダとファイルを作成し、存在を確認しました（DriveのUIで手動で削除してください）")
	}
	return good
}

func gb(v any) string {
	s, _ := v.(string)
	if s == "" {
		return "（上限なし）"
	}
	var n float64
	_, _ = fmt.Sscan(s, &n)
	return fmt.Sprintf("%.1fGB", n/1e9)
}

var _ = os.Stdout
