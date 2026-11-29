package expenseimport

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ParseBuyerMap は「購入者名,ログインID」のCSVを読む（購入者名は台帳の表記。ログインIDはnu_appのもの）。
func ParseBuyerMap(r io.Reader) (map[string]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for i, rec := range recs {
		if len(rec) < 2 || strings.TrimSpace(rec[0]) == "" {
			continue
		}
		if i == 0 && strings.TrimSpace(rec[1]) == "login_id" {
			continue
		}
		m[strings.TrimSpace(rec[0])] = strings.TrimSpace(rec[1])
	}
	return m, nil
}

// Options は取り込みの設定。
type Options struct {
	AsLoginID string            // 履歴・監査ログに記録する、有効なAdmin/Ownerのログインid
	YearLabel string            // 購入日が無い・年度外の行に使う年度（任意）
	BuyerMap  map[string]string // 購入者名 → ログインID
	Apply     bool              // falseならdry-run（最後までやってROLLBACK）
	ActorID   pgtype.UUID       // AsLoginIDの代わりに、操作した管理者のユーザーIDを直接渡す（管理画面から実行するとき）
	Expect    *int64            // 任意: 購入済額の合計がこの値と違えば何も書かずに失敗（既存シートの正しい合計との突き合わせ）
}

// Report は結果。
type Report struct {
	Applied          bool
	Totals           Totals
	Created, Skipped int
	UnmappedBuyers   []string
	Problems         []string
	FlagCounts       map[string]int
}

// Run は取り込みを行う。dry-runでも同じ処理を最後まで実行して巻き戻す。問題が1件でもあれば何も書かない。
func Run(ctx context.Context, pool *pgxpool.Pool, items []Item, planProblems []string, o Options) (Report, error) {
	rep := Report{FlagCounts: map[string]int{}, Problems: append([]string{}, planProblems...), Totals: Summarize(items)}
	if len(rep.Problems) > 0 {
		return rep, nil
	}
	if o.Expect != nil && rep.Totals.PurchasedYen != *o.Expect {
		rep.Problems = append(rep.Problems, fmt.Sprintf("購入済額の合計が期待と違います（取り込み候補 %d円・期待 %d円）", rep.Totals.PurchasedYen, *o.Expect))
		return rep, nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var actor string
	if o.ActorID.Valid {
		actor = o.ActorID.String()
	} else if err := tx.QueryRow(ctx, `SELECT u.id::text FROM users u JOIN user_roles r ON r.user_id = u.id AND r.role IN ('admin','owner')
	  WHERE u.login_id = $1 AND u.status = 'active' LIMIT 1`, o.AsLoginID).Scan(&actor); err != nil {
		return rep, errors.New("--as は有効なAdmin/Ownerのログインidを指定してください")
	}
	cats := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT name, id::text FROM expense_categories`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			return rep, err
		}
		cats[n] = id
	}
	rows.Close()
	users := map[string]string{}
	// 管理画面で対応付けた購入者名（別名）は自動で使う。アカウントが無い購入者は、名前を保持したまま未紐付けで取り込む
	if ar, err := tx.Query(ctx, `SELECT name, user_id::text FROM buyer_aliases`); err == nil {
		for ar.Next() {
			var n, id string
			if ar.Scan(&n, &id) == nil {
				users[n] = id
			}
		}
		ar.Close()
	}
	for name, login := range o.BuyerMap {
		var id string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM users WHERE login_id = $1`, login).Scan(&id); err == nil {
			users[name] = id
		}
	}
	unmapped := map[string]bool{}
	for _, it := range items {
		cid, ok := cats[AppCategory(it.Category)]
		if !ok {
			rep.Problems = append(rep.Problems, fmt.Sprintf("行%d: カテゴリ %q が会計のカテゴリにありません（先に管理画面で追加してください）", it.Line, it.Category))
			continue
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM expense_requests WHERE legacy_row_key = $1)`, it.Key).Scan(&exists); err != nil {
			return rep, err
		}
		if exists {
			rep.Skipped++ // 取り込み済み。上書きしない
			continue
		}
		yearID, err := yearFor(ctx, tx, it, o.YearLabel)
		if err != nil {
			rep.Problems = append(rep.Problems, fmt.Sprintf("行%d: %v", it.Line, err))
			continue
		}
		flags := append([]string{}, it.Flags...)
		var requester any
		if uid, ok := users[it.Buyer]; ok {
			requester = uid
		} else {
			flags = append(flags, FlagBuyerUnmapped)
			unmapped[it.Buyer] = true
		}
		for _, f := range flags {
			rep.FlagCounts[f]++
		}
		var actual any
		var purchasedOn any
		if it.Status != "approved" {
			actual = it.PlannedYen
		}
		if it.PurchasedOn != nil {
			purchasedOn = it.PurchasedOn.Format("2006-01-02")
		}
		var settledAt any
		if it.Status == "settled" {
			settledAt = time.Now() // 実際の精算日は台帳に無い（取り込み日を入れない方針もあるが、状態の整合のため）。履歴の備考に「精算日は不明」と明記する
		}
		var id string
		err = tx.QueryRow(ctx, `INSERT INTO expense_requests (fiscal_year_id, kind, status, requester_id, category_id, purpose_kind, title, vendor,
		    quantity, unit_price_yen, planned_total_yen, actual_total_yen, reason, purchased_on, settled_at,
		    legacy_row_key, legacy_buyer_name, legacy_receipt_note, legacy_sheet_total_yen, legacy_flags)
		  VALUES ($1,$2,$3,$4,$5,'other',$6,$7,$8,$9,$10,$11,$12,$13::date,$14,$15,$16,$17,$18,$19) RETURNING id::text`,
			yearID, it.Kind, it.Status, requester, cid, trunc(it.Name, 200), trunc(it.Vendor, 200), it.Quantity, it.UnitYen, it.PlannedYen, actual,
			trunc(it.Reason, 2000), purchasedOn, settledAt, it.Key, it.Buyer, nullable(it.Receipt), nullableInt(it.SheetTotalYen), flags).Scan(&id)
		if err != nil {
			return rep, fmt.Errorf("行%d: 書き込みに失敗しました: %w", it.Line, err)
		}
		note := fmt.Sprintf("既存スプレッドシートから取り込み（シートの行%d）。承認・領収書の確認・精算日は台帳に記録がなく未確認", it.Line)
		if it.Note != "" {
			note += "。備考: " + trunc(it.Note, 600)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO expense_history (request_id, actor_id, action, to_status, note) VALUES ($1,$2,'legacy_import',$3,$4)`, id, actor, it.Status, trunc(note, 1000)); err != nil {
			return rep, err
		}
		rep.Created++
	}
	if len(rep.Problems) > 0 {
		return rep, nil
	}
	for n := range unmapped {
		rep.UnmappedBuyers = append(rep.UnmappedBuyers, n)
	}
	if rep.Created > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (actor_user_id, action, target_type, summary_json) VALUES ($1,'expense.legacy_import','expense_request',jsonb_build_object('created',$2::int,'applied',$3::boolean))`, actor, rep.Created, o.Apply); err != nil && o.Apply {
			return rep, err
		}
	}
	if !o.Apply {
		return rep, nil // dry-run: 巻き戻す
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	rep.Applied = true
	return rep, nil
}

func yearFor(ctx context.Context, tx pgx.Tx, it Item, label string) (string, error) {
	var id string
	if it.PurchasedOn != nil {
		if err := tx.QueryRow(ctx, `SELECT id::text FROM fiscal_years WHERE starts_on <= $1::date AND ends_on >= $1::date ORDER BY starts_on DESC LIMIT 1`, it.PurchasedOn.Format("2006-01-02")).Scan(&id); err == nil {
			return id, nil
		}
	}
	if label == "" {
		return "", errors.New("購入日が無い（または年度が未作成）の行です。--year で年度を指定するか、年度を作成してください")
	}
	if err := tx.QueryRow(ctx, `SELECT id::text FROM fiscal_years WHERE label = $1`, label).Scan(&id); err != nil {
		return "", fmt.Errorf("年度 %q が見つかりません", label)
	}
	return id, nil
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

// AppCategory は、既存の台帳の費目名を、nu_appの費目名（大学の区分）に直す（物品→物品費・印刷→印刷費・通信費→通信運搬費。交通費はそのまま）。
func AppCategory(sheet string) string {
	switch sheet {
	case "物品":
		return "物品費"
	case "印刷":
		return "印刷費"
	case "通信費":
		return "通信運搬費"
	}
	return sheet
}
