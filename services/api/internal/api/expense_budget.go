package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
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

// 予算振替・予算ダッシュボードの拡張・紙の領収書。設計: docs/design/phase3-accounting.md §21・§22。

// transferInput は予算振替の入力。
type transferInput struct {
	FromCategoryID   string `json:"fromCategoryId"`
	ToCategoryID     string `json:"toCategoryId"`
	AmountYen        int64  `json:"amountYen"`
	Reason           string `json:"reason"`
	ConfirmOverLimit bool   `json:"confirmOverLimit"`
}

// createBudgetTransfer は POST /expense/years/{id}/transfers（Admin）。カテゴリ間で予算を移す。
// **上限（暫定の解釈。DECISIONS ACC-6）**: 振替元のカテゴリが、その年度に他へ**渡した合計**が、**当初予算の○％（既定30）**以内。受け取る側には上限を設けない。
// 超える場合は、制度上問題ないと確認した管理者が`confirmOverLimit`を付けたときだけ実施し、履歴に残す。予算枠の合計（年度の使用可能額）は変わらない。
func (s *server) createBudgetTransfer(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.transfers.create", authz.Resource{})
	if !ok {
		return
	}
	year, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in transferInput
	if !decodeJSON(w, r, &in) {
		return
	}
	from, e1 := parseOptUUID(in.FromCategoryID)
	to, e2 := parseOptUUID(in.ToCategoryID)
	reason, e3 := checkText(in.Reason, "振替の理由", 1, 500)
	switch {
	case e1 != nil || e2 != nil || !from.Valid || !to.Valid || from == to:
		s.writeTxErr(w, r, invalid("振替元と振替先のカテゴリを、別々に選んでください"))
		return
	case e3 != nil:
		s.writeTxErr(w, r, e3)
		return
	case in.AmountYen < 1 || in.AmountYen > expense.MaxTotalYen:
		s.writeTxErr(w, r, invalid("振替の金額が正しくありません"))
		return
	}
	var out map[string]any
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		fy, err := q.LockFiscalYear(r.Context(), year)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		first, second := from, to // ロックの順序を固定してデッドロックを避ける
		if second.String() < first.String() {
			first, second = second, first
		}
		allocs := map[string]store.BudgetAllocation{}
		for _, c := range []pgtype.UUID{first, second} {
			al, err := q.LockAllocation(r.Context(), store.LockAllocationParams{FiscalYearID: year, CategoryID: c})
			if errors.Is(err, pgx.ErrNoRows) {
				return invalid("予算枠が設定されていないカテゴリです（先に年度の予算枠を設定してください）")
			}
			if err != nil {
				return err
			}
			allocs[c.String()] = al
		}
		src := allocs[from.String()]
		if src.AmountYen < in.AmountYen {
			return &errTx{http.StatusUnprocessableEntity, "INSUFFICIENT_BUDGET", fmt.Sprintf("振替元の予算枠（%s円）を超える金額は移せません", yenStr(src.AmountYen))}
		}
		outBefore, err := q.TransferredOutOf(r.Context(), store.TransferredOutOfParams{FiscalYearID: year, FromCategoryID: from})
		if err != nil {
			return err
		}
		// 上限の基準・数え方は年度の設定（大学の解釈が確定するまでの暫定。既定: 渡した合計 ≤ 当初予算の○％）
		base, used := src.InitialYen, outBefore+in.AmountYen
		switch fy.TransferLimitBasis {
		case "current_outflow":
			base = src.AmountYen
		case "per_transfer":
			used = in.AmountYen
		}
		limit := base * int64(fy.TransferLimitPct) / 100
		over := used > limit
		if over && !in.ConfirmOverLimit {
			return &errTx{http.StatusUnprocessableEntity, "TRANSFER_LIMIT", fmt.Sprintf("振替の上限（%s%s円の%d%%＝%s円）を超えます。これまでに渡した額 %s円・今回 %s円。制度上問題ないことを確認した場合だけ、確認のチェックを付けて実行してください",
				map[string]string{"initial_outflow": "当初予算", "current_outflow": "現在の予算枠", "per_transfer": "1回あたり・当初予算"}[fy.TransferLimitBasis], yenStr(base), fy.TransferLimitPct, yenStr(limit), yenStr(outBefore), yenStr(in.AmountYen))}
		}
		if err := q.AddToAllocation(r.Context(), store.AddToAllocationParams{FiscalYearID: year, CategoryID: from, AmountYen: -in.AmountYen}); err != nil {
			return err
		}
		if err := q.AddToAllocation(r.Context(), store.AddToAllocationParams{FiscalYearID: year, CategoryID: to, AmountYen: in.AmountYen}); err != nil {
			return err
		}
		t, err := q.InsertBudgetTransfer(r.Context(), store.InsertBudgetTransferParams{FiscalYearID: year, FromCategoryID: from, ToCategoryID: to, AmountYen: in.AmountYen, Reason: reason, OverLimitConfirmed: over, CreatedBy: a.Identity.UserID})
		if err != nil {
			return err
		}
		out = map[string]any{"id": t.ID.String(), "amountYen": t.AmountYen, "overLimit": over, "limitYen": limit, "transferredOutYen": outBefore + in.AmountYen,
			"fromBudgetYen": src.AmountYen - in.AmountYen, "toBudgetYen": allocs[to.String()].AmountYen + in.AmountYen}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, year, "expense.budget_transfer", map[string]any{"amountYen": in.AmountYen, "overLimit": over})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func yenStr(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	t := fmt.Sprint(n)
	for i := len(t) - 3; i > 0; i -= 3 {
		t = t[:i] + "," + t[i:]
	}
	if neg {
		return "-" + t
	}
	return t
}

// listBudgetTransfers は GET /expense/years/{id}/transfers（Admin）。予算振替の履歴。
func (s *server) listBudgetTransfers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "expense.transfers.list", authz.Resource{}); !ok {
		return
	}
	year, ok := parseItemID(w, r)
	if !ok {
		return
	}
	rows, err := store.New(s.Pool).ListBudgetTransfers(r.Context(), year)
	if err != nil {
		s.internal(w, r)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": transferViews(rows)})
}

func transferViews(rows []store.ListBudgetTransfersRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, t := range rows {
		out = append(out, map[string]any{"id": t.ID.String(), "at": t.CreatedAt.Time, "from": t.FromName, "to": t.ToName, "amountYen": t.AmountYen, "reason": t.Reason, "overLimitConfirmed": t.OverLimitConfirmed, "actor": t.ActorName})
	}
	return out
}

// addBudgetViews は、予算ダッシュボード（GET /expense/summary）に、状態別の金額・カテゴリ別の当初予算と残額・月別の推移・予算振替の履歴・最近の申請を足す。
// 状態別（二重計上なし）: 申請中＝未承認／承認済み＝購入予定／購入済み＝購入済みで未精算／精算済み。
func (s *server) addBudgetViews(ctx context.Context, q *store.Queries, year pgtype.UUID, items []expense.Item, alloc map[string]int64, catName map[string]string, res map[string]any) {
	var submitted, approved, purchased, settled int64
	for _, it := range items {
		amt := it.PlannedYen
		if it.ActualYen != nil {
			amt = *it.ActualYen
		}
		switch it.Status {
		case expense.Submitted:
			submitted += it.PlannedYen
		case expense.Approved:
			approved += it.PlannedYen
		case expense.Purchased, expense.ReceiptSubmitted, expense.ReceiptVerified:
			purchased += amt
		case expense.Settled:
			settled += amt
		}
	}
	res["byStatus"] = map[string]int64{"submittedYen": submitted, "approvedYen": approved, "purchasedYen": purchased, "settledYen": settled}
	fy, _ := q.GetFiscalYear(ctx, year)
	res["transferLimitPct"] = fy.TransferLimitPct
	res["transferLimitBasis"] = fy.TransferLimitBasis
	// カテゴリ別: 当初予算・現在の予算枠・使用額（購入済み以降）・購入予定・残額
	allocs, _ := q.ListAllocations(ctx, year)
	byCat := map[string]expense.Breakdown{}
	if cats, ok := res["byCategory"].([]any); ok {
		_ = cats
	}
	for _, it := range items {
		b := byCat[it.Category]
		amt := it.PlannedYen
		if it.ActualYen != nil {
			amt = *it.ActualYen
		}
		switch it.Status {
		case expense.Purchased, expense.ReceiptSubmitted, expense.ReceiptVerified, expense.Settled:
			b.PurchasedYen += amt
		case expense.Approved:
			b.ScheduledYen += it.PlannedYen
		case expense.Submitted:
			b.UnapprovedYen += it.PlannedYen
		}
		byCat[it.Category] = b
	}
	cv := []map[string]any{}
	for _, al := range allocs {
		b := byCat[al.CategoryID.String()]
		rate := 0.0
		if al.AmountYen > 0 {
			rate = float64(b.PurchasedYen) / float64(al.AmountYen)
		}
		cv = append(cv, map[string]any{"id": al.CategoryID.String(), "name": al.CategoryName, "initialYen": al.InitialYen, "budgetYen": al.AmountYen, "purchasedYen": b.PurchasedYen,
			"scheduledYen": b.ScheduledYen, "unapprovedYen": b.UnapprovedYen, "remainingYen": al.AmountYen - b.PurchasedYen, "afterScheduledYen": al.AmountYen - b.PurchasedYen - b.ScheduledYen, "usedRate": rate})
	}
	var others []map[string]any // 予算枠のないカテゴリの支出（予算外）
	for id, b := range byCat {
		if _, has := alloc[id]; has || (b.PurchasedYen == 0 && b.ScheduledYen == 0 && b.UnapprovedYen == 0) {
			continue
		}
		name := catName[id]
		if id == "" {
			name = "（カテゴリなし）"
		}
		others = append(others, map[string]any{"id": id, "name": name, "initialYen": 0, "budgetYen": 0, "purchasedYen": b.PurchasedYen, "scheduledYen": b.ScheduledYen, "unapprovedYen": b.UnapprovedYen,
			"remainingYen": -b.PurchasedYen, "afterScheduledYen": -b.PurchasedYen - b.ScheduledYen, "usedRate": 0.0})
	}
	sort.Slice(others, func(i, j int) bool { return fmt.Sprint(others[i]["name"]) < fmt.Sprint(others[j]["name"]) })
	res["categories"] = append(cv, others...)
	// 月別の推移（購入済み以降の実額。購入日のJST月）
	months := []map[string]any{}
	if rows, err := q.MonthlyExpenses(ctx, year); err == nil {
		for _, m := range rows {
			months = append(months, map[string]any{"month": m.Month, "amountYen": m.AmountYen, "count": m.N})
		}
	}
	res["monthly"] = months
	// 予算振替の履歴・最近の申請
	if rows, err := q.ListBudgetTransfers(ctx, year); err == nil {
		res["transfers"] = transferViews(rows)
	} else {
		res["transfers"] = []any{}
	}
	recent := []map[string]any{}
	if rows, err := q.RecentExpenseRequests(ctx, year); err == nil {
		for _, x := range rows {
			amt := x.PlannedTotalYen
			if x.ActualTotalYen.Valid {
				amt = x.ActualTotalYen.Int64
			}
			recent = append(recent, map[string]any{"id": x.ID.String(), "number": requestNumber(x.Seq), "title": x.Title, "status": x.Status, "amountYen": amt, "requester": x.RequesterName, "createdAt": x.CreatedAt.Time})
		}
	}
	res["recent"] = recent
}

// ---- 紙の領収書 ----

// declarePaperReceipt は POST /expense/requests/{id}/paper-receipt（申請者）。「紙の領収書を管理者に直接渡す」と申告する。
func (s *server) declarePaperReceipt(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q0 := store.New(s.Pool)
	_, a, ok := s.authorizeRequest(w, r, "expense.paper.declare", id, q0)
	if !ok {
		return
	}
	var out store.ExpenseRequest
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if err != nil {
			return err
		}
		if cur.Status != string(expense.Purchased) || cur.PaperReceipt.Valid {
			return &errTx{http.StatusConflict, "INVALID_STATE", "購入報告の後で、紙の領収書をまだ申告していないときだけ使えます"}
		}
		if out, err = q.DeclarePaperReceipt(r.Context(), id); err != nil {
			return err
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "paper_receipt_promised", FromStatus: pgtype.Text{String: cur.Status, Valid: true},
			ToStatus: pgtype.Text{String: out.Status, Valid: true}, Diff: []byte(`{}`), Note: "紙の領収書を管理者に直接渡す予定"}); err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.paper_receipt_promised", map[string]any{"number": requestNumber(cur.Seq)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: true, IsAdmin: isAdminRoles(a)}))
}

// receivePaperReceipt は POST /expense/requests/{id}/paper-receipt/received（Admin）。紙の原本を受領したと記録する（確認待ちになる）。自分の申請は不可（職務分掌）。
func (s *server) receivePaperReceipt(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.paper.received", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var out store.ExpenseRequest
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		cur, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if cur.RequesterID == a.Identity.UserID {
			return &errTx{http.StatusForbidden, "FORBIDDEN", "自分の申請の領収書は、自分では受領の記録ができません"}
		}
		if cur.Status != string(expense.Purchased) {
			return &errTx{http.StatusConflict, "INVALID_STATE", "購入報告の後で、領収書が未提出のときだけ記録できます"}
		}
		if out, err = q.ReceivePaperReceipt(r.Context(), store.ReceivePaperReceiptParams{ID: id, PaperReceivedBy: a.Identity.UserID}); err != nil {
			return err
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "paper_receipt_received", FromStatus: pgtype.Text{String: cur.Status, Valid: true},
			ToStatus: pgtype.Text{String: out.Status, Valid: true}, Diff: []byte(`{}`), Note: "紙の領収書の原本を受領"}); err != nil {
			return err
		}
		if err := sheetsync.Enqueue(r.Context(), tx, id.String(), out.Version); err != nil {
			return err
		}
		if err := s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.paper_receipt_received", map[string]any{"number": requestNumber(cur.Seq)}); err != nil {
			return err
		}
		return s.enqueueNotification(r.Context(), q, EventReceiptSubmitted, fmt.Sprintf("paper-receipt:%s:v%d", id.String(), out.Version), NotificationPayload{ItemName: cur.Title, Number: requestNumber(cur.Seq), Kind: "paper",
			Link: strings.TrimRight(s.Cfg.AppBaseURL, "/") + "/expense/requests/" + id.String(), Actor: s.displayName(r.Context(), q, a.Identity.UserID)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsRequester: false, IsAdmin: true}))
}

var _ = time.Now

// setTransferPolicy は PATCH /expense/years/{id}/transfer-policy（Admin）。予算振替の上限（％）と基準を変更する（大学の解釈が確定したら、ここで変える）。変更は監査ログに残る。
func (s *server) setTransferPolicy(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.years.transfer_policy", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Pct   int    `json:"pct"`
		Basis string `json:"basis"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Pct < 0 || in.Pct > 100 || (in.Basis != "initial_outflow" && in.Basis != "current_outflow" && in.Basis != "per_transfer") {
		s.writeTxErr(w, r, invalid("上限（0〜100%）と基準（initial_outflow・current_outflow・per_transfer）を指定してください"))
		return
	}
	var out store.FiscalYear
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		var err error
		out, err = q.UpdateTransferPolicy(r.Context(), store.UpdateTransferPolicyParams{ID: id, TransferLimitPct: int32(in.Pct), TransferLimitBasis: in.Basis})
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.transfer_policy_changed", map[string]any{"pct": in.Pct, "basis": in.Basis})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"transferLimitPct": out.TransferLimitPct, "transferLimitBasis": out.TransferLimitBasis})
}
