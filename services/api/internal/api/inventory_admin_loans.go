package api

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 管理者による貸出の一括登録（運用開始前から借りられている物品を、まとめて登録する）。
// 通常の貸出（createLoan）と違い、借り手を管理者が指定する。全件を1トランザクションで検証・記録し、
// 1件でも不正（在庫不足・無効な借り手など）なら全体を巻き戻す。物品行は物品IDの昇順でロックする（デッドロック回避）。
// Discord通知は送らない（初期登録で通知が大量に流れないように）。監査ログには残す。

const maxBulkLoans = 100

type bulkLoanEntry struct {
	ItemID         string `json:"itemId"`
	BorrowerUserID string `json:"borrowerUserId"`
	Quantity       int    `json:"quantity"`
}

func (s *server) createBulkLoans(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "inventory.loans.bulk_create", authz.Resource{})
	if !ok {
		return
	}
	var req struct {
		Loans []bulkLoanEntry `json:"loans"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Loans) < 1 || len(req.Loans) > maxBulkLoans {
		httpx.Error(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", "登録する貸出を1〜"+strconv.Itoa(maxBulkLoans)+"件で指定してください")
		return
	}
	type entry struct {
		item, borrower pgtype.UUID
		qty            int32
		idx            int
	}
	entries := make([]entry, len(req.Loans))
	for i, l := range req.Loans {
		e := entry{idx: i, qty: int32(l.Quantity)}
		if e.item.Scan(l.ItemID) != nil || !e.item.Valid || e.borrower.Scan(l.BorrowerUserID) != nil || !e.borrower.Valid {
			httpx.Error(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", strconv.Itoa(i+1)+"行目: 物品と借りている人を指定してください")
			return
		}
		if l.Quantity < 1 || l.Quantity > maxQuantity {
			httpx.Error(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", strconv.Itoa(i+1)+"行目: 数量は1以上で指定してください")
			return
		}
		entries[i] = e
	}
	// ロック順を固定する（物品ID昇順）
	order := make([]entry, len(entries))
	copy(order, entries)
	sort.SliceStable(order, func(i, j int) bool { return order[i].item.String() < order[j].item.String() })

	created := 0
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		locked := map[string]store.InventoryItem{}
		for _, e := range order {
			key := e.item.String()
			if _, done := locked[key]; done {
				continue
			}
			it, err := q.GetInventoryItemForUpdate(r.Context(), e.item)
			if err != nil {
				if err == pgx.ErrNoRows {
					return invalid(strconv.Itoa(e.idx+1) + "行目: 物品が見つかりません")
				}
				return err
			}
			if it.ArchivedAt.Valid {
				return invalid(strconv.Itoa(e.idx+1) + "行目: 「" + it.Name + "」は廃止されています")
			}
			if it.Mode != "quantity" {
				return invalid(strconv.Itoa(e.idx+1) + "行目: 「" + it.Name + "」は数量で管理されていません")
			}
			locked[key] = it
		}
		// 借り手は有効なメンバーだけ
		for _, e := range entries {
			var active bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND status = 'active')`, e.borrower).Scan(&active); err != nil {
				return err
			}
			if !active {
				return invalid(strconv.Itoa(e.idx+1) + "行目: 借りている人は、有効なメンバーを選んでください")
			}
		}
		now := pgtype.Timestamptz{Time: s.Now(), Valid: true}
		requested := map[string]int64{}
		for _, e := range entries {
			requested[e.item.String()] += int64(e.qty)
		}
		for key, want := range requested {
			it := locked[key]
			outstanding, err := q.ItemOutstanding(r.Context(), it.ID)
			if err != nil {
				return err
			}
			if free := int64(it.TotalQuantity) - outstanding; want > free {
				return &errTx{http.StatusConflict, "INSUFFICIENT_STOCK", "「" + it.Name + "」は残り" + strconv.FormatInt(free, 10) + "個です。登録しようとしている合計" + strconv.FormatInt(want, 10) + "個には足りません"}
			}
		}
		for _, e := range entries {
			loan, err := q.CreateInventoryLoan(r.Context(), store.CreateInventoryLoanParams{ItemID: e.item, BorrowerUserID: e.borrower, Quantity: e.qty, BorrowedAt: now})
			if err != nil {
				return err
			}
			if err := s.auditEvent(r.Context(), q, a.Identity.UserID, e.borrower, "inventory.loan_registered_by_admin", map[string]any{"itemId": e.item.String(), "loanId": loan.ID.String(), "quantity": e.qty}); err != nil {
				return err
			}
			created++
		}
		return nil
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]int{"created": created})
}

// reassignLoan は POST /admin/inventory/loans/{id}/reassign。貸出の借り手を別のメンバーに変える。
// 貸出は追記専用なので、元の貸出を取消（void）し、同じ数量・同じ貸出日時で新しい貸出を追加する（1トランザクション）。
// 一部でも返却済みの貸出は変えられない（返却の履歴と借り手が食い違うため）。通知は送らない。
func (s *server) reassignLoan(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "inventory.loans.reassign", authz.Resource{})
	if !ok {
		return
	}
	loanID, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var req struct {
		BorrowerUserID string `json:"borrowerUserId"`
		Reason         string `json:"reason"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var borrower pgtype.UUID
	if borrower.Scan(req.BorrowerUserID) != nil || !borrower.Valid {
		httpx.Error(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", "新しく借りる人を指定してください")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "借り手の変更"
	}
	if utf8.RuneCountInString(reason) > 200 {
		httpx.Error(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", "理由は200文字以内にしてください")
		return
	}
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		raw, err := q.GetInventoryLoan(r.Context(), loanID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
			}
			return err
		}
		item, err := q.GetInventoryItemForUpdate(r.Context(), raw.ItemID)
		if err != nil {
			return err
		}
		eff, err := q.GetLoanEff(r.Context(), loanID)
		if err != nil {
			return err
		}
		if eff.Quantity == 0 {
			return &errTx{http.StatusConflict, "ALREADY_VOIDED", "この貸出は既に取り消されています"}
		}
		out, err := q.LoanOutstanding(r.Context(), loanID)
		if err != nil {
			return err
		}
		if out != eff.Quantity {
			return &errTx{http.StatusConflict, "CORRECTION_INVALID", "一部が返却済みの貸出は、借り手を変えられません"}
		}
		if raw.BorrowerUserID == borrower {
			return invalid("いまと同じ人です")
		}
		var active bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND status = 'active')`, borrower).Scan(&active); err != nil {
			return err
		}
		if !active {
			return invalid("借りる人は、有効なメンバーを選んでください")
		}
		now := pgtype.Timestamptz{Time: s.Now(), Valid: true}
		key := "reassign:" + loanID.String()
		if _, err := q.InsertCorrection(r.Context(), store.InsertCorrectionParams{
			ItemID: item.ID, TargetType: "loan", TargetID: loanID, Kind: "void", Reason: reason,
			ActorUserID: a.Identity.UserID, IdempotencyKey: key, RequestFingerprint: key, CreatedAt: now,
		}); err != nil {
			return err
		}
		nl, err := q.CreateInventoryLoan(r.Context(), store.CreateInventoryLoanParams{ItemID: item.ID, BorrowerUserID: borrower, Quantity: eff.Quantity, BorrowedAt: raw.BorrowedAt})
		if err != nil {
			return err
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, borrower, "inventory.loan_reassigned", map[string]any{"itemId": item.ID.String(), "fromLoanId": loanID.String(), "loanId": nl.ID.String(), "quantity": eff.Quantity})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}
