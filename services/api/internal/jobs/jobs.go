// Package jobs は、会計の定期の確認（アセットの契約期限の通知・Drive/DB/台帳の整合性のチェック）。冪等（何度実行しても同じ通知を重ねない）。
// 設計: docs/design/phase3-accounting.md §25。通知は共通のoutboxへ（通知先は管理者が設定。未設定の間は待機）。内容（金額・件名・氏名）は通知に入れない。
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/gdrive"
	"github.com/nu-digital/nu_app/services/api/internal/gsheets"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
)

// Runner は定期ジョブの実行。
type Runner struct {
	Pool       *pgxpool.Pool
	Drive      gdrive.Store // nilならDriveの存在確認はしない
	AppBaseURL string
	Log        *slog.Logger
	Now        func() time.Time
	// ReceiptPendingDays は、購入報告から領収書が未提出のまま何日たったら「提出が滞っている」と知らせるか。0なら無効（大学の提出期限が未確認のため、既定は無効）。
	ReceiptPendingDays int
	// Sheet は台帳（Google Sheets）。nilなら台帳の手編集の検知はしない（読み取りだけ。書き込まない）。
	Sheet             gsheets.Sheet
	SheetID, SheetTab string
	// MaxDriveChecks は1回の実行でDriveに問い合わせる領収書の上限（APIの利用制限への配慮）。
	MaxDriveChecks int
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

var jst = time.FixedZone("JST", 9*3600)

// Run は6時間ごとに両方のジョブを実行する。
func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if err := r.NotifyExpiringAssets(ctx); err != nil {
			r.log().Error("アセットの契約期限の確認に失敗しました")
		}
		if _, err := r.CheckIntegrity(ctx); err != nil {
			r.log().Error("整合性のチェックに失敗しました")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func link(base, path string) string { return strings.TrimRight(base, "/") + path }

// NotifyExpiringAssets は、契約期限（expires_on）が30日・14日・7日以内になったとき、と期限を過ぎたときに、管理者へ通知する（段階ごとに1回）。
func (r *Runner) NotifyExpiringAssets(ctx context.Context) error {
	today := r.now().In(jst).Truncate(24 * time.Hour)
	rows, err := r.Pool.Query(ctx, `SELECT id::text, name, expires_on FROM digital_assets WHERE expires_on IS NOT NULL AND expires_on <= $1::date + 30`, today)
	if err != nil {
		return err
	}
	type a struct {
		id, name string
		exp      time.Time
	}
	var as []a
	for rows.Next() {
		var x a
		if err := rows.Scan(&x.id, &x.name, &x.exp); err != nil {
			rows.Close()
			return err
		}
		as = append(as, x)
	}
	rows.Close()
	for _, x := range as {
		days := int(x.exp.Sub(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)).Hours() / 24)
		stage, label := "", ""
		switch {
		case days < 0:
			stage, label = "expired", "契約期限を過ぎています"
		case days <= 7:
			stage, label = "7d", fmt.Sprintf("契約期限まで%d日です", days)
		case days <= 14:
			stage, label = "14d", fmt.Sprintf("契約期限まで%d日です", days)
		default:
			stage, label = "30d", fmt.Sprintf("契約期限まで%d日です", days)
		}
		payload := fmt.Sprintf(`{"v":1,"itemName":%q,"kind":%q,"link":%q}`, trunc(x.name, 100), label, link(r.AppBaseURL, "/assets/"+x.id))
		_, err := r.Pool.Exec(ctx, `INSERT INTO notification_outbox (event_type, dedupe_key, payload_json)
		  SELECT 'asset.expiring', $1, $2::jsonb FROM notification_settings s WHERE s.event_type = 'asset.expiring' AND s.enabled ON CONFLICT (dedupe_key) DO NOTHING`,
			"asset-expiry:"+x.id+":"+x.exp.Format("2006-01-02")+":"+stage, payload)
		if err != nil {
			return err
		}
	}
	return nil
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Result は整合性のチェックの結果。
type Result struct{ ReceiptsChecked, NewIssues, OpenIssues int }

// CheckIntegrity は整合性をチェックして、問題を記録する（新しい問題は管理者へ通知。解消した問題は閉じる）。確認するのは次のとおり（読み取りだけ。勝手に直さない）:
//  1. 提出済み・確認済みの領収書のファイルが、Google Driveに存在し、ゴミ箱に入っていないか（Driveが設定されているときだけ。1回に最大MaxDriveChecks件）
//  2. 「領収書確認済み」「精算済み」なのに、有効な領収書（電子）も紙の受領も無い申請（既存の台帳からの取り込み分は除く）
//  3. 台帳（Sheets）への同期が競合・失敗で止まっているもの
//  4. 購入報告から領収書が未提出のまま長い申請（ReceiptPendingDays>0のときだけ）
func (r *Runner) CheckIntegrity(ctx context.Context) (Result, error) {
	var res Result
	type issue struct{ kind, ref, detail string }
	var found []issue
	driveChecked := false
	if r.Drive != nil {
		driveChecked = true
		max := r.MaxDriveChecks
		if max <= 0 {
			max = 200
		}
		rows, err := r.Pool.Query(ctx, `SELECT x.id::text, x.drive_file_id, 'E-' || lpad(q.seq::text, 5, '0') FROM expense_receipts x JOIN expense_requests q ON q.id = x.request_id
		  WHERE x.status IN ('submitted', 'verified') ORDER BY x.uploaded_at DESC LIMIT $1`, max)
		if err != nil {
			return res, err
		}
		type rc struct{ id, file, number string }
		var rs []rc
		for rows.Next() {
			var x rc
			if err := rows.Scan(&x.id, &x.file, &x.number); err != nil {
				rows.Close()
				return res, err
			}
			rs = append(rs, x)
		}
		rows.Close()
		for _, x := range rs {
			res.ReceiptsChecked++
			ok, err := r.Drive.Exists(ctx, x.file)
			if err != nil {
				driveChecked = false // 接続の問題は「存在しない」とは判断しない（誤検知しない）
				r.log().Warn("Driveの存在確認に失敗しました（この回の確認を中断します）")
				break
			}
			if !ok {
				found = append(found, issue{"receipt_missing_in_drive", x.id, "申請 " + x.number + " の領収書のファイルがDriveに見つかりません（削除・ゴミ箱・権限）"})
			}
		}
	}
	// 台帳の手編集・行の欠落・申請IDの重複（読み取りだけ）。読めなかった回は「問題なし」とは扱わず、既存の問題も閉じない
	sheetChecked := false
	if r.Sheet != nil {
		if drift, err := sheetsync.DetectDrift(ctx, r.Pool, r.Sheet, r.SheetID, r.SheetTab); err != nil {
			r.log().Warn("台帳の読み取りに失敗しました（この回の台帳の確認を中断します）")
		} else {
			sheetChecked = true
			for _, d := range drift {
				found = append(found, issue{d.Kind, d.Ref, d.Detail})
			}
		}
	}
	rows, err := r.Pool.Query(ctx, `SELECT q.id::text, 'E-' || lpad(q.seq::text, 5, '0'), q.status FROM expense_requests q
	  WHERE q.status IN ('receipt_verified', 'settled') AND q.legacy_row_key IS NULL AND COALESCE(q.paper_receipt, '') <> 'received'
	    AND NOT EXISTS (SELECT 1 FROM expense_receipts x WHERE x.request_id = q.id AND x.status IN ('submitted', 'verified'))`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var id, number, st string
		if err := rows.Scan(&id, &number, &st); err != nil {
			rows.Close()
			return res, err
		}
		found = append(found, issue{"verified_without_receipt", id, "申請 " + number + "（" + st + "）に、有効な領収書がありません"})
	}
	rows.Close()
	rows, err = r.Pool.Query(ctx, `SELECT j.request_id::text, 'E-' || lpad(q.seq::text, 5, '0'), j.status FROM sheet_sync_jobs j JOIN expense_requests q ON q.id = j.request_id WHERE j.status IN ('conflict', 'dead')`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var id, number, st string
		if err := rows.Scan(&id, &number, &st); err != nil {
			rows.Close()
			return res, err
		}
		found = append(found, issue{"sync_stuck", id, "申請 " + number + " の台帳への同期が止まっています（" + st + "）"})
	}
	rows.Close()
	if r.ReceiptPendingDays > 0 {
		rows, err = r.Pool.Query(ctx, `SELECT q.id::text, 'E-' || lpad(q.seq::text, 5, '0') FROM expense_requests q WHERE q.status = 'purchased' AND q.legacy_row_key IS NULL AND q.updated_at < $1`, r.now().AddDate(0, 0, -r.ReceiptPendingDays))
		if err != nil {
			return res, err
		}
		for rows.Next() {
			var id, number string
			if err := rows.Scan(&id, &number); err != nil {
				rows.Close()
				return res, err
			}
			found = append(found, issue{"receipt_pending_long", id, fmt.Sprintf("申請 %s は購入報告から%d日以上、領収書が未提出です", number, r.ReceiptPendingDays)})
		}
		rows.Close()
	}
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	seen := map[string]bool{}
	for _, f := range found {
		seen[f.kind+"|"+f.ref] = true
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO integrity_issues (kind, ref_id, detail) VALUES ($1,$2,$3) ON CONFLICT (kind, ref_id) WHERE resolved_at IS NULL DO UPDATE SET last_seen = now(), detail = EXCLUDED.detail RETURNING (CASE WHEN xmax = 0 THEN id ELSE 0 END)`, f.kind, f.ref, f.detail).Scan(&id)
		if err != nil {
			return res, err
		}
		if id != 0 { // 新しい問題
			res.NewIssues++
			payload := fmt.Sprintf(`{"v":1,"kind":%q,"itemName":%q,"link":%q}`, f.kind, trunc(f.detail, 200), link(r.AppBaseURL, "/expense/admin"))
			if _, err := tx.Exec(ctx, `INSERT INTO notification_outbox (event_type, dedupe_key, payload_json)
			  SELECT 'expense.integrity', $1, $2::jsonb FROM notification_settings s WHERE s.event_type = 'expense.integrity' AND s.enabled ON CONFLICT (dedupe_key) DO NOTHING`, fmt.Sprintf("integrity:%d", id), payload); err != nil {
				return res, err
			}
		}
	}
	// 解消した問題を閉じる（Driveの確認が中断した回は、Drive由来の問題を閉じない）
	open, err := tx.Query(ctx, `SELECT id, kind, ref_id FROM integrity_issues WHERE resolved_at IS NULL`)
	if err != nil {
		return res, err
	}
	type op struct {
		id        int64
		kind, ref string
	}
	var ops []op
	for open.Next() {
		var o op
		if err := open.Scan(&o.id, &o.kind, &o.ref); err != nil {
			open.Close()
			return res, err
		}
		ops = append(ops, o)
	}
	open.Close()
	for _, o := range ops {
		if seen[o.kind+"|"+o.ref] || (o.kind == "receipt_missing_in_drive" && !driveChecked) || (o.kind == "receipt_pending_long" && r.ReceiptPendingDays == 0) || (strings.HasPrefix(o.kind, "sheet_") && !sheetChecked) {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE integrity_issues SET resolved_at = now() WHERE id = $1`, o.id); err != nil {
			return res, err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM integrity_issues WHERE resolved_at IS NULL`).Scan(&res.OpenIssues); err != nil {
		return res, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO integrity_runs (receipts_checked, drive_checked, new_issues, open_issues) VALUES ($1,$2,$3,$4)`, res.ReceiptsChecked, driveChecked, res.NewIssues, res.OpenIssues); err != nil {
		return res, err
	}
	return res, tx.Commit(ctx)
}

var _ = pgx.ErrNoRows
