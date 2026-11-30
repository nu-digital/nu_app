package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/expense"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 会計（支出申請・予算）。設計: docs/design/phase3-accounting.md。ルール（金額計算・状態遷移・集計）は internal/expense に置く。
// 会計管理者は Admin/Owner（DECISIONS ACC-1）。自分の申請の承認・確認・精算は、管理者でもできない。

func isAdminRoles(a authCtx) bool {
	for _, r := range a.Identity.Roles {
		if r == authz.RoleAdmin || r == authz.RoleOwner {
			return true
		}
	}
	return false
}

func requestNumber(seq int64) string { return fmt.Sprintf("E-%05d", seq) }

func parseOptUUID(v string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if strings.TrimSpace(v) == "" {
		return id, nil
	}
	if err := id.Scan(strings.TrimSpace(v)); err != nil || !id.Valid {
		return id, invalid("IDの形式が正しくありません")
	}
	return id, nil
}

func uuidStr(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return id.String()
}

type requestView struct {
	ID               string     `json:"id"`
	Number           string     `json:"number"`
	FiscalYearID     string     `json:"fiscalYearId"`
	Kind             string     `json:"kind"`
	Status           string     `json:"status"`
	RequesterID      string     `json:"requesterId"`
	RequesterName    string     `json:"requesterName,omitempty"`
	CategoryID       string     `json:"categoryId"`
	PurposeKind      string     `json:"purposeKind"`
	ProjectID        string     `json:"projectId"`
	Title            string     `json:"title"`
	Vendor           string     `json:"vendor"`
	URL              string     `json:"url"`
	Quantity         int32      `json:"quantity"`
	UnitPriceYen     int64      `json:"unitPriceYen"`
	ShippingYen      int64      `json:"shippingYen"`
	DiscountYen      int64      `json:"discountYen"`
	PlannedTotalYen  int64      `json:"plannedTotalYen"`
	ActualTotalYen   *int64     `json:"actualTotalYen"`
	Reason           string     `json:"reason"`
	ReceiptConfirmed bool       `json:"receiptConfirmed"`
	ReapprovalNeeded bool       `json:"reapprovalNeeded"`
	PurchasedOn      *string    `json:"purchasedOn"`
	SubmittedAt      *time.Time `json:"submittedAt"`
	DecidedAt        *time.Time `json:"decidedAt"`
	SettledAt        *time.Time `json:"settledAt"`
	Version          int32      `json:"version"`
	CreatedAt        time.Time  `json:"createdAt"`
	ImageMediaID     string     `json:"imageMediaId"` // 商品画像（保存したコピー）。出典は imageSourceUrl
	ImageSourceURL   string     `json:"imageSourceUrl"`
	ImageNote        string     `json:"imageNote"`
	PaperReceipt     string     `json:"paperReceipt"` // "" / promised（紙で提出予定）/ received（管理者が原本を受領）
	PaperReceivedAt  *time.Time `json:"paperReceivedAt"`
	NextAction       string     `json:"nextAction"` // いまの操作者にとっての「次にやること」
}

func tsPtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func toRequestView(r store.ExpenseRequest, name string, actor expense.Actor) requestView {
	v := requestView{ID: r.ID.String(), Number: requestNumber(r.Seq), FiscalYearID: uuidStr(r.FiscalYearID), Kind: r.Kind, Status: r.Status,
		RequesterID: uuidStr(r.RequesterID), RequesterName: name, CategoryID: uuidStr(r.CategoryID), PurposeKind: r.PurposeKind,
		ProjectID: uuidStr(r.ProjectID), Title: r.Title, Vendor: r.Vendor, URL: r.Url, Quantity: r.Quantity, UnitPriceYen: r.UnitPriceYen,
		ShippingYen: r.ShippingYen, DiscountYen: r.DiscountYen, PlannedTotalYen: r.PlannedTotalYen, Reason: r.Reason,
		ReceiptConfirmed: r.ReceiptConfirmed, ReapprovalNeeded: r.ReapprovalNeeded, SubmittedAt: tsPtr(r.SubmittedAt), DecidedAt: tsPtr(r.DecidedAt),
		SettledAt: tsPtr(r.SettledAt), ImageMediaID: uuidStr(r.ImageMediaID), ImageSourceURL: r.ImageSourceUrl.String, ImageNote: r.ImageNote.String, PaperReceipt: r.PaperReceipt.String, PaperReceivedAt: tsPtr(r.PaperReceivedAt), Version: r.Version, CreatedAt: r.CreatedAt.Time, NextAction: expense.NextAction(expense.Status(r.Status), actor)}
	if r.ActualTotalYen.Valid {
		x := r.ActualTotalYen.Int64
		v.ActualTotalYen = &x
	}
	if r.PurchasedOn.Valid {
		x := r.PurchasedOn.Time.Format("2006-01-02")
		v.PurchasedOn = &x
	}
	return v
}

// requestInput は申請の入力（下書きの作成・編集）。合計は受け取らず、サーバーが計算する。
type requestInput struct {
	FiscalYearID     string `json:"fiscalYearId"`
	Kind             string `json:"kind"`
	PurposeKind      string `json:"purposeKind"`
	CategoryID       string `json:"categoryId"`
	ProjectID        string `json:"projectId"`
	Title            string `json:"title"`
	Vendor           string `json:"vendor"`
	URL              string `json:"url"`
	Quantity         int    `json:"quantity"`
	UnitPriceYen     int64  `json:"unitPriceYen"`
	ShippingYen      int64  `json:"shippingYen"`
	DiscountYen      int64  `json:"discountYen"`
	Reason           string `json:"reason"`
	ReceiptConfirmed bool   `json:"receiptConfirmed"`
}

type checkedRequest struct {
	category, project pgtype.UUID
	title, vendor     string
	url, reason       string
	total             int64
}

// checkRequestInput は入力を検証して、保存する形にする（金額はexpenseパッケージで計算）。
func checkRequestInput(in requestInput) (checkedRequest, error) {
	var c checkedRequest
	var err error
	switch in.Kind {
	case "purchase", "transport", "other":
	default:
		return c, invalid("種別が正しくありません")
	}
	switch in.PurposeKind {
	case "work", "event", "learning", "operation", "other":
	default:
		return c, invalid("目的の区分が正しくありません")
	}
	if c.category, err = parseOptUUID(in.CategoryID); err != nil {
		return c, err
	}
	if c.project, err = parseOptUUID(in.ProjectID); err != nil {
		return c, err
	}
	if c.title, err = checkText(in.Title, "件名", 0, 200); err != nil {
		return c, err
	}
	if c.vendor, err = checkText(in.Vendor, "購入先", 0, 200); err != nil {
		return c, err
	}
	if c.reason, err = checkText(in.Reason, "購入理由", 0, 2000); err != nil {
		return c, err
	}
	if c.url, err = checkURL(in.URL); err != nil {
		return c, err
	}
	if c.total, err = (expense.Amounts{Quantity: in.Quantity, UnitYen: in.UnitPriceYen, Shipping: in.ShippingYen, DiscountY: in.DiscountYen}).Total(); err != nil {
		return c, invalid(strings.TrimPrefix(err.Error(), expense.ErrAmount.Error()+": "))
	}
	return c, nil
}

// checkURL は商品URL（任意）。http/httpsだけ。ユーザー名・パスワード付きは拒否（秘密の混入防止）。
func checkURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if len(v) > 2000 {
		return "", invalid("URLは2000文字以内にしてください")
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", invalid("URLはhttp://またはhttps://で始まる形式で入力してください")
	}
	return v, nil
}

// requestAudit は会計の変更を監査ログ（audit_logs）に残す。金額・件名などの内容は入れず、IDと状態だけ。
func (s *server) requestAudit(ctx context.Context, q *store.Queries, actor pgtype.UUID, id pgtype.UUID, action string, summary map[string]any) error {
	b, _ := json.Marshal(summary)
	return q.InsertAuditLog(ctx, store.InsertAuditLogParams{ActorUserID: actor, Action: action, TargetType: pgtype.Text{String: "expense_request", Valid: true},
		TargetID: pgtype.Text{String: id.String(), Valid: true}, SummaryJson: b})
}

func historyDiff(before, after store.ExpenseRequest) map[string]any {
	d := map[string]any{}
	add := func(k string, a, b any) {
		if fmt.Sprint(a) != fmt.Sprint(b) {
			d[k] = map[string]any{"from": a, "to": b}
		}
	}
	add("title", before.Title, after.Title)
	add("vendor", before.Vendor, after.Vendor)
	add("url", before.Url, after.Url)
	add("quantity", before.Quantity, after.Quantity)
	add("unitPriceYen", before.UnitPriceYen, after.UnitPriceYen)
	add("shippingYen", before.ShippingYen, after.ShippingYen)
	add("discountYen", before.DiscountYen, after.DiscountYen)
	add("plannedTotalYen", before.PlannedTotalYen, after.PlannedTotalYen)
	add("reason", before.Reason, after.Reason)
	add("purposeKind", before.PurposeKind, after.PurposeKind)
	add("categoryId", uuidStr(before.CategoryID), uuidStr(after.CategoryID))
	add("projectId", uuidStr(before.ProjectID), uuidStr(after.ProjectID))
	add("receiptConfirmed", before.ReceiptConfirmed, after.ReceiptConfirmed)
	return d
}

// ---- メタ情報（フォーム用） ----

func (s *server) expenseMeta(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.meta", authz.Resource{}); !ok {
		return
	}
	q := store.New(s.Pool)
	ctx := r.Context()
	years, e1 := q.ListFiscalYears(ctx)
	cats, e2 := q.ListExpenseCategories(ctx)
	rules, e3 := q.ListExpenseRules(ctx)
	projs, e4 := q.ListProjects(ctx)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		s.internal(w, r)
		return
	}
	type ymeta struct {
		ID, Label, StartsOn, EndsOn string
	}
	out := map[string]any{}
	ys := []map[string]any{}
	for _, y := range years {
		ys = append(ys, map[string]any{"id": y.ID.String(), "label": y.Label, "startsOn": y.StartsOn.Time.Format("2006-01-02"), "endsOn": y.EndsOn.Time.Format("2006-01-02")})
	}
	cs := []map[string]any{}
	for _, c := range cats {
		cs = append(cs, map[string]any{"id": c.ID.String(), "name": c.Name})
	}
	rs := []map[string]any{}
	for _, x := range rules {
		if x.Active { // 無効な規則はフォームに出さない
			rs = append(rs, map[string]any{"id": x.ID.String(), "name": x.Name, "description": x.Description, "kind": x.Kind, "keywords": x.Keywords})
		}
	}
	ps := []map[string]any{}
	for _, p := range projs {
		ps = append(ps, map[string]any{"id": p.ID.String(), "name": p.Name, "kind": p.Kind, "status": p.Status, "contentId": uuidStr(p.ContentID)})
	}
	out["years"], out["categories"], out["rules"], out["projects"] = ys, cs, rs, ps
	_ = ymeta{}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- 年度・予算（Admin） ----

func (s *server) createFiscalYear(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.years.create", authz.Resource{})
	if !ok {
		return
	}
	var req struct {
		Label     string `json:"label"`
		StartsOn  string `json:"startsOn"`
		EndsOn    string `json:"endsOn"`
		BudgetYen int64  `json:"budgetYen"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	label, err := checkText(req.Label, "年度の名前", 1, 30)
	st, e1 := time.Parse("2006-01-02", req.StartsOn)
	en, e2 := time.Parse("2006-01-02", req.EndsOn)
	switch {
	case err != nil:
		s.writeTxErr(w, r, err)
		return
	case e1 != nil || e2 != nil || !en.After(st):
		s.writeTxErr(w, r, invalid("期間（開始日・終了日）が正しくありません"))
		return
	case req.BudgetYen < 0 || req.BudgetYen > expense.MaxTotalYen:
		s.writeTxErr(w, r, invalid("使用可能額が正しくありません"))
		return
	}
	var out store.FiscalYear
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		y, err := q.CreateFiscalYear(r.Context(), store.CreateFiscalYearParams{Label: label, StartsOn: pgtype.Date{Time: st, Valid: true}, EndsOn: pgtype.Date{Time: en, Valid: true}, BudgetYen: req.BudgetYen})
		if err != nil {
			return nameTaken(err)
		}
		out = y
		return s.requestAudit(r.Context(), q, a.Identity.UserID, y.ID, "expense.year_created", map[string]any{"label": label})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": out.ID.String(), "label": out.Label, "budgetYen": out.BudgetYen})
}

func (s *server) setFiscalYearBudget(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.years.budget", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var req struct {
		BudgetYen   int64 `json:"budgetYen"`
		Allocations []struct {
			CategoryID string `json:"categoryId"`
			AmountYen  int64  `json:"amountYen"`
		} `json:"allocations"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.BudgetYen < 0 || req.BudgetYen > expense.MaxTotalYen {
		s.writeTxErr(w, r, invalid("使用可能額が正しくありません"))
		return
	}
	cats := make([]pgtype.UUID, 0, len(req.Allocations))
	seen := map[string]bool{}
	for _, al := range req.Allocations {
		c, err := parseOptUUID(al.CategoryID)
		if err != nil || !c.Valid || seen[c.String()] || al.AmountYen < 0 || al.AmountYen > expense.MaxTotalYen {
			s.writeTxErr(w, r, invalid("予算枠が正しくありません（カテゴリの重複・金額）"))
			return
		}
		seen[c.String()] = true
		cats = append(cats, c)
	}
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		if _, err := q.GetFiscalYear(r.Context(), id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
			}
			return err
		}
		if _, err := q.UpdateFiscalYearBudget(r.Context(), store.UpdateFiscalYearBudgetParams{ID: id, BudgetYen: req.BudgetYen}); err != nil {
			return err
		}
		for i, al := range req.Allocations {
			if err := q.UpsertAllocation(r.Context(), store.UpsertAllocationParams{FiscalYearID: id, CategoryID: cats[i], AmountYen: al.AmountYen}); err != nil {
				return invalid("カテゴリが見つかりません")
			}
		}
		if err := q.DeleteAllocationsNotIn(r.Context(), store.DeleteAllocationsNotInParams{FiscalYearID: id, Column2: cats}); err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.budget_updated", map[string]any{"budgetYen": req.BudgetYen, "allocations": len(req.Allocations)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 作品・イベント / 規則 ----

type projectInput struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	ContentID string `json:"contentId"`
	StartsOn  string `json:"startsOn"`
	EndsOn    string `json:"endsOn"`
	Note      string `json:"note"`
}

func checkProject(in projectInput) (name, note string, content pgtype.UUID, st, en pgtype.Date, err error) {
	if name, err = checkText(in.Name, "名前", 1, 80); err != nil {
		return
	}
	if note, err = checkText(in.Note, "メモ", 0, 500); err != nil {
		return
	}
	if in.Kind != "work" && in.Kind != "event" && in.Kind != "other" {
		err = invalid("種別が正しくありません")
		return
	}
	if in.Status != "planning" && in.Status != "active" && in.Status != "done" {
		err = invalid("状態が正しくありません")
		return
	}
	if content, err = parseOptUUID(in.ContentID); err != nil {
		return
	}
	parse := func(v string) (pgtype.Date, error) {
		if v == "" {
			return pgtype.Date{}, nil
		}
		t, e := time.Parse("2006-01-02", v)
		if e != nil {
			return pgtype.Date{}, invalid("日付の形式が正しくありません")
		}
		return pgtype.Date{Time: t, Valid: true}, nil
	}
	if st, err = parse(in.StartsOn); err != nil {
		return
	}
	en, err = parse(in.EndsOn)
	return
}

func (s *server) createProject(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.projects.create", authz.Resource{})
	if !ok {
		return
	}
	var in projectInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Status == "" {
		in.Status = "active"
	}
	name, note, content, st, en, err := checkProject(in)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	if content.Valid && !isAdminRoles(a) {
		// 記事・作品への紐付けは、自分が作成者・共同編集者のものだけ（他人の下書きに勝手に紐付けない）
		var mine bool
		_ = s.Pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM contents c WHERE c.id = $1 AND (c.creator_user_id = $2 OR EXISTS (SELECT 1 FROM content_collaborators cc WHERE cc.content_id = c.id AND cc.user_id = $2)))`, content, a.Identity.UserID).Scan(&mine)
		if !mine {
			s.writeTxErr(w, r, invalid("紐付けられるのは、自分が作成者・共同編集者の記事・作品だけです"))
			return
		}
	}
	p, err := store.New(s.Pool).CreateProject(r.Context(), store.CreateProjectParams{Name: name, Kind: in.Kind, Status: in.Status, ContentID: content, StartsOn: st, EndsOn: en, Note: note, CreatedBy: a.Identity.UserID})
	if err != nil {
		s.writeTxErr(w, r, invalid("作品の紐付けが正しくありません"))
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": p.ID.String(), "name": p.Name, "kind": p.Kind, "status": p.Status})
}

func (s *server) updateProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.projects.update", authz.Resource{}); !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	// 送らなかった項目は変えない（記事・作品への紐付け・日付・メモが、名前の変更で消えないように）
	var patch struct {
		Name      *string `json:"name"`
		Kind      *string `json:"kind"`
		Status    *string `json:"status"`
		ContentID *string `json:"contentId"`
		StartsOn  *string `json:"startsOn"`
		EndsOn    *string `json:"endsOn"`
		Note      *string `json:"note"`
	}
	if !decodeJSON(w, r, &patch) {
		return
	}
	cur, err := store.New(s.Pool).GetProject(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	in := projectInput{Name: cur.Name, Kind: cur.Kind, Status: cur.Status, ContentID: uuidStr(cur.ContentID), Note: cur.Note}
	if d := dateStr(cur.StartsOn); d != nil {
		in.StartsOn = *d
	}
	if d := dateStr(cur.EndsOn); d != nil {
		in.EndsOn = *d
	}
	for _, f := range []struct {
		dst *string
		src *string
	}{{&in.Name, patch.Name}, {&in.Kind, patch.Kind}, {&in.Status, patch.Status}, {&in.ContentID, patch.ContentID}, {&in.StartsOn, patch.StartsOn}, {&in.EndsOn, patch.EndsOn}, {&in.Note, patch.Note}} {
		if f.src != nil {
			*f.dst = *f.src
		}
	}
	name, note, content, st, en, err := checkProject(in)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	p, err := store.New(s.Pool).UpdateProject(r.Context(), store.UpdateProjectParams{ID: id, Name: name, Kind: in.Kind, Status: in.Status, ContentID: content, StartsOn: st, EndsOn: en, Note: note})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": p.ID.String(), "name": p.Name, "kind": p.Kind, "status": p.Status})
}

type ruleInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Kind        string   `json:"kind"`
	Keywords    []string `json:"keywords"`
	Active      *bool    `json:"active"`
}

func checkRule(in ruleInput) (name, desc string, kw []string, err error) {
	if name, err = checkText(in.Name, "規則の名前", 1, 80); err != nil {
		return
	}
	if desc, err = checkText(in.Description, "説明", 0, 1000); err != nil {
		return
	}
	if len(in.Keywords) > 50 {
		err = invalid("キーワードは50個までです")
		return
	}
	kw = []string{}
	for _, k := range in.Keywords {
		k = strings.TrimSpace(k)
		if k == "" || len([]rune(k)) > 30 {
			err = invalid("キーワードは1〜30文字で入力してください")
			return
		}
		kw = append(kw, k)
	}
	return
}

func (s *server) createExpenseRule(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.rules.create", authz.Resource{})
	if !ok {
		return
	}
	var in ruleInput
	if !decodeJSON(w, r, &in) {
		return
	}
	name, desc, kw, err := checkRule(in)
	if err == nil && in.Kind != "confirm" && in.Kind != "ai_hint" && in.Kind != "info" {
		err = invalid("種類が正しくありません")
	}
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.ExpenseRule
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		x, err := q.CreateExpenseRule(r.Context(), store.CreateExpenseRuleParams{Name: name, Description: desc, Kind: in.Kind, Keywords: kw})
		if err != nil {
			return err
		}
		out = x
		return s.requestAudit(r.Context(), q, a.Identity.UserID, x.ID, "expense.rule_created", map[string]any{"kind": in.Kind})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": out.ID.String(), "name": out.Name, "kind": out.Kind, "active": out.Active})
}

func (s *server) updateExpenseRule(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.rules.update", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in ruleInput
	if !decodeJSON(w, r, &in) {
		return
	}
	name, desc, kw, err := checkRule(in)
	if err != nil || in.Active == nil {
		if err == nil {
			err = invalid("有効/無効を指定してください")
		}
		s.writeTxErr(w, r, err)
		return
	}
	var out store.ExpenseRule
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		x, err := q.UpdateExpenseRule(r.Context(), store.UpdateExpenseRuleParams{ID: id, Name: name, Description: desc, Keywords: kw, Active: *in.Active})
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		out = x
		return s.requestAudit(r.Context(), q, a.Identity.UserID, x.ID, "expense.rule_updated", map[string]any{"active": x.Active})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": out.ID.String(), "name": out.Name, "kind": out.Kind, "active": out.Active})
}

// ---- 申請 ----

// resolveYear は申請の年度（指定が無ければ今日を含む年度）。
func (s *server) resolveYear(ctx context.Context, q *store.Queries, id string) (pgtype.UUID, error) {
	y, err := parseOptUUID(id)
	if err != nil {
		return y, err
	}
	if y.Valid {
		if _, err := q.GetFiscalYear(ctx, y); err != nil {
			return y, invalid("年度が見つかりません")
		}
		return y, nil
	}
	fy, err := q.FiscalYearForDate(ctx, pgtype.Date{Time: time.Now().In(jstTZ()), Valid: true})
	if err != nil {
		return y, &errTx{http.StatusConflict, "NO_FISCAL_YEAR", "今日を含む年度がまだ作られていません。管理者に年度の作成を依頼してください"}
	}
	return fy.ID, nil
}

func jstTZ() *time.Location { return time.FixedZone("JST", 9*3600) }

func (s *server) createExpenseRequest(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.requests.create", authz.Resource{})
	if !ok {
		return
	}
	var in requestInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Kind == "" {
		in.Kind = "purchase"
	}
	if in.PurposeKind == "" {
		in.PurposeKind = "work"
	}
	c, err := checkRequestInput(in)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.ExpenseRequest
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		year, err := s.resolveYear(r.Context(), q, in.FiscalYearID)
		if err != nil {
			return err
		}
		if err := s.checkRefs(r.Context(), q, c); err != nil {
			return err
		}
		row, err := q.CreateExpenseRequest(r.Context(), store.CreateExpenseRequestParams{FiscalYearID: year, Kind: in.Kind, RequesterID: a.Identity.UserID, CategoryID: c.category,
			PurposeKind: in.PurposeKind, ProjectID: c.project, Title: c.title, Vendor: c.vendor, Url: c.url, Quantity: int32(in.Quantity), UnitPriceYen: in.UnitPriceYen,
			ShippingYen: in.ShippingYen, DiscountYen: in.DiscountYen, PlannedTotalYen: c.total, Reason: c.reason, ReceiptConfirmed: in.ReceiptConfirmed})
		if err != nil {
			return err
		}
		out = row
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: row.ID, ActorID: a.Identity.UserID, Action: "create", ToStatus: pgtype.Text{String: "draft", Valid: true}, Diff: []byte(`{}`)}); err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, row.ID, "expense.request_created", map[string]any{"number": requestNumber(row.Seq)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, toRequestView(out, "", expense.Actor{IsRequester: true, IsAdmin: isAdminRoles(a)}))
}

// checkRefs は、カテゴリと作品/イベントが存在するか確認する。
func (s *server) checkRefs(ctx context.Context, q *store.Queries, c checkedRequest) error {
	if c.category.Valid {
		cats, err := q.ListExpenseCategories(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, x := range cats {
			if x.ID == c.category {
				found = true
			}
		}
		if !found {
			return invalid("カテゴリが見つかりません")
		}
	}
	if c.project.Valid {
		if _, err := q.GetProject(ctx, c.project); err != nil {
			return invalid("作品・イベントが見つかりません")
		}
	}
	return nil
}

func (s *server) listExpenseRequests(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.requests.list", authz.Resource{})
	if !ok {
		return
	}
	all := r.URL.Query().Get("scope") == "all"
	if all && !isAdminRoles(a) {
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "この操作を行う権限がありません")
		return
	}
	q := store.New(s.Pool)
	year, err := s.resolveYear(r.Context(), q, r.URL.Query().Get("fiscalYearId"))
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var who pgtype.UUID
	if !all {
		who = a.Identity.UserID
	}
	rows, err := q.ListExpenseRequests(r.Context(), store.ListExpenseRequestsParams{FiscalYearID: year, Column2: who, Column3: r.URL.Query().Get("status")})
	if err != nil {
		s.internal(w, r)
		return
	}
	items := make([]requestView, 0, len(rows))
	for _, row := range rows {
		er := store.ExpenseRequest{ID: row.ID, Seq: row.Seq, FiscalYearID: row.FiscalYearID, Kind: row.Kind, Status: row.Status, RequesterID: row.RequesterID, CategoryID: row.CategoryID,
			PurposeKind: row.PurposeKind, ProjectID: row.ProjectID, Title: row.Title, Vendor: row.Vendor, Url: row.Url, Quantity: row.Quantity, UnitPriceYen: row.UnitPriceYen,
			ShippingYen: row.ShippingYen, DiscountYen: row.DiscountYen, PlannedTotalYen: row.PlannedTotalYen, ActualTotalYen: row.ActualTotalYen, Reason: row.Reason,
			ReceiptConfirmed: row.ReceiptConfirmed, ReapprovalNeeded: row.ReapprovalNeeded, SubmittedAt: row.SubmittedAt, DecidedAt: row.DecidedAt, PurchasedOn: row.PurchasedOn,
			SettledAt: row.SettledAt, ImageMediaID: row.ImageMediaID, ImageSourceUrl: row.ImageSourceUrl, ImageNote: row.ImageNote, PaperReceipt: row.PaperReceipt, PaperReceivedAt: row.PaperReceivedAt, Version: row.Version, CreatedAt: row.CreatedAt}
		act := expense.Actor{IsRequester: row.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}
		items = append(items, toRequestView(er, row.RequesterName, act))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) getExpenseRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q := store.New(s.Pool)
	row, err := q.GetExpenseRequest(r.Context(), id)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.internal(w, r)
		return
	}
	a0, _ := authFrom(r.Context())
	a, ok := s.authorize(w, r, "expense.requests.get", authz.Resource{IsRequester: found && row.RequesterID == a0.Identity.UserID})
	if !ok {
		return
	}
	if !found {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	hist, err := q.ListExpenseHistory(r.Context(), id)
	if err != nil {
		s.internal(w, r)
		return
	}
	type hv struct {
		At         time.Time       `json:"at"`
		Actor      string          `json:"actorName"`
		Action     string          `json:"action"`
		FromStatus string          `json:"fromStatus"`
		ToStatus   string          `json:"toStatus"`
		Diff       json.RawMessage `json:"diff"`
		Note       string          `json:"note"`
	}
	hs := make([]hv, 0, len(hist))
	for _, h := range hist {
		hs = append(hs, hv{h.At.Time, h.ActorName, h.Action, h.FromStatus.String, h.ToStatus.String, json.RawMessage(h.Diff), h.Note})
	}
	act := expense.Actor{IsRequester: row.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}
	res := map[string]any{"request": toRequestView(row, "", act), "history": hs,
		"buyer": s.buyerRef(r.Context(), row.RequesterID, row.LegacyBuyerName.String), "manager": s.personByID(r.Context(), row.ManagerID)}
	if isAdminRoles(a) {
		res["classification"] = s.classificationInfo(r.Context(), q, row) // 分類の提案・登録の準備・重複の候補（管理者のみ）
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (s *server) updateExpenseRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q0 := store.New(s.Pool)
	cur, err := q0.GetExpenseRequest(r.Context(), id)
	found := err == nil
	a0, _ := authFrom(r.Context())
	a, ok := s.authorize(w, r, "expense.requests.update", authz.Resource{IsRequester: found && cur.RequesterID == a0.Identity.UserID})
	if !ok {
		return
	}
	if !found {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	var in requestInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Kind == "" {
		in.Kind = cur.Kind
	}
	c, err := checkRequestInput(in)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.ExpenseRequest
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		before, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if err != nil {
			return err
		}
		if !expense.Status(before.Status).Editable() {
			return &errTx{http.StatusConflict, "NOT_EDITABLE", "申請後は内容を直せません（差し戻されたときに直せます）"}
		}
		if err := s.checkRefs(r.Context(), q, c); err != nil {
			return err
		}
		row, err := q.UpdateExpenseRequestDraft(r.Context(), store.UpdateExpenseRequestDraftParams{ID: id, CategoryID: c.category, PurposeKind: in.PurposeKind, ProjectID: c.project,
			Title: c.title, Vendor: c.vendor, Url: c.url, Quantity: int32(in.Quantity), UnitPriceYen: in.UnitPriceYen, ShippingYen: in.ShippingYen, DiscountYen: in.DiscountYen,
			PlannedTotalYen: c.total, Reason: c.reason, ReceiptConfirmed: in.ReceiptConfirmed})
		if err != nil {
			return err
		}
		out = row
		diff, _ := json.Marshal(historyDiff(before, row))
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "update", FromStatus: pgtype.Text{String: before.Status, Valid: true}, ToStatus: pgtype.Text{String: row.Status, Valid: true}, Diff: diff}); err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.request_updated", map[string]any{"number": requestNumber(row.Seq)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: true, IsAdmin: isAdminRoles(a)}))
}

type transitionInput struct {
	To          string `json:"to"`
	Note        string `json:"note"`
	ActualYen   *int64 `json:"actualYen"`
	PurchasedOn string `json:"purchasedOn"`
}

func (s *server) transitionExpenseRequest(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.requests.transition", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in transitionInput
	if !decodeJSON(w, r, &in) {
		return
	}
	note, err := checkText(in.Note, "メモ", 0, 1000)
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	to := expense.Status(in.To)
	switch to {
	case expense.Submitted, expense.Approved, expense.Returned, expense.Rejected, expense.Purchased, expense.Cancelled, expense.Settled:
	case expense.ReceiptSubmitted, expense.ReceiptVerified:
		httpx.Error(w, r, http.StatusConflict, "RECEIPT_REQUIRED", "領収書のアップロード（Google Driveへの保存）が必要です。この操作はまだ使えません")
		return
	default:
		s.writeTxErr(w, r, invalid("状態が正しくありません"))
		return
	}
	var out store.ExpenseRequest
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		actor := expense.Actor{IsRequester: cur.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}
		if !actor.IsRequester && !actor.IsAdmin {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		from := expense.Status(cur.Status)
		if err := expense.CanTransition(from, to, actor); err != nil {
			code, status := "INVALID_TRANSITION", http.StatusConflict
			if strings.Contains(err.Error(), "自分の申請") || strings.Contains(err.Error(), "許可されていません") {
				code, status = "FORBIDDEN", http.StatusForbidden
			}
			return &errTx{status, code, err.Error()}
		}
		p := store.SetExpenseRequestStatusParams{ID: id, Status: string(to), ReapprovalNeeded: false}
		now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
		switch to {
		case expense.Submitted:
			if err := validateForSubmit(cur); err != nil {
				return err
			}
			p.SubmittedAt = now
		case expense.Approved, expense.Rejected, expense.Returned:
			if (to == expense.Rejected || to == expense.Returned) && note == "" {
				return invalid("差し戻し・却下の理由（メモ）を入力してください")
			}
			p.DecidedAt, p.DecidedBy = now, a.Identity.UserID
		case expense.Purchased:
			if in.ActualYen == nil || *in.ActualYen < 0 || *in.ActualYen > expense.MaxTotalYen {
				return invalid("実際の購入金額（円）を入力してください")
			}
			d, e := time.Parse("2006-01-02", in.PurchasedOn)
			if e != nil || d.After(time.Now().In(jstTZ()).AddDate(0, 0, 1)) {
				return invalid("購入日が正しくありません（未来の日付は指定できません）")
			}
			p.ActualTotalYen = pgtype.Int8{Int64: *in.ActualYen, Valid: true}
			p.PurchasedOn = pgtype.Date{Time: d, Valid: true}
			if next, re := expense.ReportPurchase(cur.PlannedTotalYen, *in.ActualYen); re {
				p.Status, p.ReapprovalNeeded, p.SubmittedAt = string(next), true, now // 予定額を大きく超えた: 再承認へ
			}
		case expense.Settled:
			p.SettledAt = now
		}
		row, err := q.SetExpenseRequestStatus(r.Context(), p)
		if err != nil {
			return err
		}
		out = row
		diff := map[string]any{}
		if p.ActualTotalYen.Valid {
			diff["actualTotalYen"] = p.ActualTotalYen.Int64
			diff["plannedTotalYen"] = cur.PlannedTotalYen
		}
		db, _ := json.Marshal(diff)
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "transition",
			FromStatus: pgtype.Text{String: cur.Status, Valid: true}, ToStatus: pgtype.Text{String: row.Status, Valid: true}, Diff: db, Note: note}); err != nil {
			return err
		}
		if err := s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.request_"+row.Status, map[string]any{"number": requestNumber(row.Seq), "from": cur.Status}); err != nil {
			return err
		}
		if err := sheetsync.Enqueue(r.Context(), tx, id.String(), row.Version); err != nil {
			return err
		}
		return s.notifyExpense(r.Context(), q, a, row, cur, actor)
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: out.RequesterID == a.Identity.UserID, IsAdmin: isAdminRoles(a)}))
}

// validateForSubmit は、申請（提出）に必要な項目がそろっているか。領収書が発行されることの確認は必須（大学の規則）。
func validateForSubmit(r store.ExpenseRequest) error {
	switch {
	case strings.TrimSpace(r.Title) == "":
		return invalid("件名を入力してください")
	case strings.TrimSpace(r.Reason) == "":
		return invalid("購入理由を入力してください")
	case !r.CategoryID.Valid:
		return invalid("カテゴリを選んでください")
	case !r.ReceiptConfirmed:
		return invalid("領収書が発行されることを確認してください（領収書が発行されない支出は認められません）")
	case (r.PurposeKind == "work" || r.PurposeKind == "event") && !r.ProjectID.Valid:
		return invalid("作品制作・イベントの支出は、対象の作品・イベントを選んでください")
	}
	return nil
}

// ---- 予算集計 ----

func (s *server) expenseSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.summary", authz.Resource{}); !ok {
		return
	}
	q := store.New(s.Pool)
	year, err := s.resolveYear(r.Context(), q, r.URL.Query().Get("fiscalYearId"))
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	fy, err := q.GetFiscalYear(r.Context(), year)
	if err != nil {
		s.internal(w, r)
		return
	}
	rows, e1 := q.ExpenseSummaryItems(r.Context(), year)
	allocs, e2 := q.ListAllocations(r.Context(), year)
	cats, e3 := q.ListExpenseCategories(r.Context())
	projs, e4 := q.ListProjects(r.Context())
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		s.internal(w, r)
		return
	}
	items := make([]expense.Item, 0, len(rows))
	for _, x := range rows {
		it := expense.Item{Status: expense.Status(x.Status), PlannedYen: x.PlannedTotalYen, Category: x.Category, Project: x.Project}
		if x.ActualTotalYen.Valid {
			v := x.ActualTotalYen.Int64
			it.ActualYen = &v
		}
		items = append(items, it)
	}
	alloc := map[string]int64{}
	for _, al := range allocs {
		alloc[al.CategoryID.String()] = al.AmountYen
	}
	sum := expense.Summarize(fy.BudgetYen, alloc, items)
	type bk struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		BudgetYen    *int64 `json:"budgetYen,omitempty"`
		PurchasedYen int64  `json:"purchasedYen"`
		ScheduledYen int64  `json:"scheduledYen"`
		Unapproved   int64  `json:"unapprovedYen"`
		Count        int    `json:"count"`
	}
	catName := map[string]string{}
	for _, c := range cats {
		catName[c.ID.String()] = c.Name
	}
	projName := map[string]string{}
	for _, p := range projs {
		projName[p.ID.String()] = p.Name
	}
	mk := func(m map[string]expense.Breakdown, names map[string]string, empty string, withBudget bool) []bk {
		out := []bk{}
		for _, k := range expense.SortedKeys(m) {
			b := m[k]
			name := names[k]
			if k == "" {
				name = empty
			}
			e := bk{ID: k, Name: name, PurchasedYen: b.PurchasedYen, ScheduledYen: b.ScheduledYen, Unapproved: b.UnapprovedYen, Count: b.Count}
			if withBudget {
				if v, ok := alloc[k]; ok {
					e.BudgetYen = &v
				}
			}
			out = append(out, e)
		}
		return out
	}
	res := map[string]any{
		"fiscalYear": map[string]any{"id": fy.ID.String(), "label": fy.Label},
		"budgetYen":  sum.BudgetYen, "purchasedYen": sum.PurchasedYen, "scheduledYen": sum.ScheduledYen, "unapprovedYen": sum.UnapprovedYen,
		"remainingYen": sum.RemainingYen, "afterScheduledYen": sum.AfterScheduled, "unsettledYen": sum.UnsettledYen, "unallocatedYen": sum.UnallocatedYen,
		"receiptMissing": sum.ReceiptMissing, "receiptPending": sum.ReceiptPending, "settlePending": sum.SettlePending, "consumptionRate": sum.ConsumptionRate,
		"byCategory": mk(sum.ByCategory, catName, "（カテゴリなし）", true), "byProject": mk(sum.ByProject, projName, "（紐付けなし）", false),
	}
	s.addBudgetViews(r.Context(), q, year, items, alloc, catName, res)
	httpx.JSON(w, http.StatusOK, res)
}

// notifyExpense は状態遷移に合わせて通知をoutboxに積む（同じトランザクション。Discordの障害で業務は戻らない）。
// 本文は申請番号・件名（短縮）・金額・リンク・操作した人の表示名だけ（購入理由・URL・支払先・領収書は送らない）。
func (s *server) notifyExpense(ctx context.Context, q *store.Queries, a authCtx, row, before store.ExpenseRequest, actor expense.Actor) error {
	var ev string
	amount := row.PlannedTotalYen
	outcome := ""
	switch expense.Status(row.Status) {
	case expense.Submitted:
		ev = EventExpenseRequested
		if row.ReapprovalNeeded && row.ActualTotalYen.Valid {
			amount = row.ActualTotalYen.Int64
		}
	case expense.Approved:
		ev = EventExpenseApproved
	case expense.Returned, expense.Rejected:
		ev, outcome = EventExpenseDeclined, row.Status
	case expense.Purchased:
		ev = EventExpensePurchased
		if row.ActualTotalYen.Valid {
			amount = row.ActualTotalYen.Int64
		}
	case expense.Settled:
		ev = EventExpenseSettled
		if row.ActualTotalYen.Valid {
			amount = row.ActualTotalYen.Int64
		}
	default:
		return nil
	}
	link := strings.TrimRight(s.Cfg.AppBaseURL, "/") + "/expense/requests/" + row.ID.String()
	key := fmt.Sprintf("expense:%s:%s:v%d", row.ID.String(), row.Status, row.Version)
	if err := s.enqueueNotification(ctx, q, ev, key, NotificationPayload{ItemName: row.Title, Number: requestNumber(row.Seq), AmountYen: amount, Outcome: outcome,
		Link: link, Actor: s.displayName(ctx, q, a.Identity.UserID)}); err != nil {
		return err
	}
	if expense.Status(row.Status) != expense.Approved {
		return nil
	}
	// 承認で、購入済み＋購入予定の合計が使用可能額を超えたら、予算超過の警告を積む（年度・日ごとに1回）
	over, err := s.budgetOverrun(ctx, q, row.FiscalYearID)
	if err != nil || over <= 0 {
		return err
	}
	day := time.Now().In(jstTZ()).Format("2006-01-02")
	return s.enqueueNotification(ctx, q, EventBudgetWarning, "budget:"+row.FiscalYearID.String()+":"+day, NotificationPayload{Number: requestNumber(row.Seq), AmountYen: over, Link: strings.TrimRight(s.Cfg.AppBaseURL, "/") + "/expense"})
}

// budgetOverrun は、使用可能額を超えた金額（超えていなければ0以下）。購入済み・購入予定の合計（二重計上なし）を使う。
func (s *server) budgetOverrun(ctx context.Context, q *store.Queries, year pgtype.UUID) (int64, error) {
	fy, err := q.GetFiscalYear(ctx, year)
	if err != nil {
		return 0, err
	}
	rows, err := q.ExpenseSummaryItems(ctx, year)
	if err != nil {
		return 0, err
	}
	items := make([]expense.Item, 0, len(rows))
	for _, x := range rows {
		it := expense.Item{Status: expense.Status(x.Status), PlannedYen: x.PlannedTotalYen}
		if x.ActualTotalYen.Valid {
			v := x.ActualTotalYen.Int64
			it.ActualYen = &v
		}
		items = append(items, it)
	}
	sum := expense.Summarize(fy.BudgetYen, nil, items)
	return -sum.AfterScheduled, nil
}
