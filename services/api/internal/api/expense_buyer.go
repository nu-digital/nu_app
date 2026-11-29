package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/expense"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/sheetsync"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// personRef は、メンバーの表示用の参照（アイコン・名前）。アカウントに紐付いていない購入者は userId が空で、名前（台帳の表記）だけを持つ。
type personRef struct {
	UserID        string `json:"userId"`
	DisplayName   string `json:"displayName"`
	AvatarMediaID string `json:"avatarMediaId"`
	Linked        bool   `json:"linked"`
}

// personByID はユーザーIDから personRef を作る（見つからなければ nil）。
func (s *server) personByID(ctx context.Context, id pgtype.UUID) *personRef {
	if !id.Valid {
		return nil
	}
	var name string
	var avatar pgtype.UUID
	if err := s.Pool.QueryRow(ctx, `SELECT COALESCE(display_name, ''), avatar_media_id FROM profiles WHERE user_id = $1`, id).Scan(&name, &avatar); err != nil {
		return &personRef{UserID: id.String(), DisplayName: "（不明）", Linked: true}
	}
	return &personRef{UserID: id.String(), DisplayName: name, AvatarMediaID: uuidStr(avatar), Linked: true}
}

// buyerRef は、購入者の表示（紐付け済みならメンバー、未紐付けなら台帳の表記）。どちらも無ければ nil。
func (s *server) buyerRef(ctx context.Context, id pgtype.UUID, legacyName string) *personRef {
	if p := s.personByID(ctx, id); p != nil {
		return p
	}
	if legacyName != "" {
		return &personRef{DisplayName: legacyName}
	}
	return nil
}

// buyerInput は購入者・管理担当者の変更の入力。指定したものだけを変える（nil＝変えない。空文字＝解除）。
type buyerInput struct {
	BuyerUserID   *string `json:"buyerUserId"`
	BuyerName     *string `json:"buyerName"`
	ManagerUserID *string `json:"managerUserId"`
	Note          string  `json:"note"`
}

type buyerState struct {
	Buyer      pgtype.UUID
	LegacyName pgtype.Text
	Manager    pgtype.UUID
}

func (s *server) buyerLabel(ctx context.Context, st buyerState) string {
	if st.Buyer.Valid {
		return s.displayName(ctx, store.New(s.Pool), st.Buyer)
	}
	if st.LegacyName.Valid && st.LegacyName.String != "" {
		return st.LegacyName.String + "（未紐付け）"
	}
	return "（未設定）"
}

func (s *server) managerLabel(ctx context.Context, id pgtype.UUID) string {
	if !id.Valid {
		return "（未設定）"
	}
	return s.displayName(ctx, store.New(s.Pool), id)
}

// resolveBuyer は入力を現在の状態に当てはめ、新しい状態を返す。紐付けの解除（アカウント未割当）は、既存台帳から取り込んだ申請だけに許す。
func (s *server) resolveBuyer(ctx context.Context, cur buyerState, in buyerInput, legacyRow bool) (buyerState, error) {
	next := cur
	if in.BuyerUserID != nil {
		if *in.BuyerUserID == "" {
			name := ""
			if in.BuyerName != nil {
				name = *in.BuyerName
			}
			name, err := checkText(name, "購入者名", 0, 100)
			if err != nil {
				return next, err
			}
			if name == "" && cur.LegacyName.Valid {
				name = cur.LegacyName.String
			}
			if name == "" {
				return next, invalid("アカウントを外すときは、購入者名（台帳の表記）を入力してください")
			}
			if !legacyRow {
				return next, invalid("このデータはアカウントを外せません（購入者は必ずメンバーです）。別のメンバーを選んでください")
			}
			next.Buyer = pgtype.UUID{}
			next.LegacyName = pgtype.Text{String: name, Valid: true}
		} else {
			u, err := parseOptUUID(*in.BuyerUserID)
			if err != nil || !u.Valid {
				return next, invalid("購入者の指定が正しくありません")
			}
			var ok bool
			if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, u).Scan(&ok); err != nil || !ok {
				return next, invalid("購入者のメンバーが見つかりません")
			}
			next.Buyer = u
		}
	}
	if in.ManagerUserID != nil {
		if *in.ManagerUserID == "" {
			next.Manager = pgtype.UUID{}
		} else {
			u, err := parseOptUUID(*in.ManagerUserID)
			if err != nil || !u.Valid {
				return next, invalid("管理担当者の指定が正しくありません")
			}
			var ok bool
			if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, u).Scan(&ok); err != nil || !ok {
				return next, invalid("管理担当者のメンバーが見つかりません")
			}
			next.Manager = u
		}
	}
	return next, nil
}

// changeBuyerTx は、購入申請（と、それに紐付いたデジタルアセット）の購入者・管理担当者を変更し、履歴を残す。トランザクション内で呼ぶ。
// 実際の購入者（requester_id）は会計記録、管理担当者（manager_id）は「いま面倒を見ている人」で、別々に持つ。
func (s *server) changeBuyerTx(ctx context.Context, q *store.Queries, tx pgx.Tx, actor pgtype.UUID, reqID pgtype.UUID, in buyerInput) (store.ExpenseRequest, error) {
	row, err := q.LockRequestForBuyer(ctx, reqID)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
	}
	if err != nil {
		return row, err
	}
	note, err := checkText(in.Note, "変更の理由", 1, 300)
	if err != nil {
		return row, err
	}
	cur := buyerState{Buyer: row.RequesterID, LegacyName: row.LegacyBuyerName, Manager: row.ManagerID}
	next, err := s.resolveBuyer(ctx, cur, in, row.LegacyRowKey.Valid)
	if err != nil {
		return row, err
	}
	if next == cur {
		return row, &errTx{http.StatusConflict, "NO_CHANGE", "変更がありません"}
	}
	out, err := q.SetRequestBuyer(ctx, store.SetRequestBuyerParams{ID: reqID, RequesterID: next.Buyer, LegacyBuyerName: next.LegacyName, ManagerID: next.Manager})
	if err != nil {
		return row, err
	}
	diff, _ := json.Marshal(map[string]any{
		"buyer":   map[string]string{"before": s.buyerLabel(ctx, cur), "after": s.buyerLabel(ctx, next)},
		"manager": map[string]string{"before": s.managerLabel(ctx, cur.Manager), "after": s.managerLabel(ctx, next.Manager)},
	})
	if err := q.InsertExpenseHistory(ctx, store.InsertExpenseHistoryParams{RequestID: reqID, ActorID: actor, Action: "change_buyer", Diff: diff, Note: note}); err != nil {
		return row, err
	}
	// 紐付いたデジタルアセットにも反映（購入者・管理担当者が食い違わないように）
	if as, err := q.GetAssetByRequestForUpdate(ctx, reqID); err == nil {
		if _, err := q.SetAssetBuyer(ctx, store.SetAssetBuyerParams{ID: as.ID, PurchasedBy: next.Buyer, LegacyBuyerName: next.LegacyName, ManagerID: next.Manager}); err != nil {
			return row, err
		}
		if err := s.recordAssetBuyerHistory(ctx, q, actor, as.ID, cur, next, note); err != nil {
			return row, err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return row, err
	}
	// 台帳（Google Sheets）の購入者欄に反映する（既存台帳から取り込んだ行は書かない）
	if !out.LegacyRowKey.Valid && sheetsync.Syncable(out.Status) {
		if err := sheetsync.Enqueue(ctx, tx, out.ID.String(), out.Version); err != nil {
			return row, err
		}
	}
	return out, s.auditEvent(ctx, q, actor, actor, "expense.buyer_changed", map[string]any{"requestId": reqID.String()})
}

func (s *server) recordAssetBuyerHistory(ctx context.Context, q *store.Queries, actor, assetID pgtype.UUID, cur, next buyerState, note string) error {
	if cur.Buyer != next.Buyer || cur.LegacyName != next.LegacyName {
		if err := q.InsertAssetHistory(ctx, store.InsertAssetHistoryParams{AssetID: assetID, ActorID: actor, Field: "buyer", Before: s.buyerLabel(ctx, cur), After: s.buyerLabel(ctx, next), Note: note}); err != nil {
			return err
		}
	}
	if cur.Manager != next.Manager {
		if err := q.InsertAssetHistory(ctx, store.InsertAssetHistoryParams{AssetID: assetID, ActorID: actor, Field: "manager", Before: s.managerLabel(ctx, cur.Manager), After: s.managerLabel(ctx, next.Manager), Note: note}); err != nil {
			return err
		}
	}
	return nil
}

// changeRequestBuyer は PATCH /expense/requests/{id}/buyer（Admin）。
func (s *server) changeRequestBuyer(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.buyer.set", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in buyerInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var out store.ExpenseRequest
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) (e error) {
		out, e = s.changeBuyerTx(r.Context(), q, tx, a.Identity.UserID, id, in)
		return e
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"request": toRequestView(out, "", expense.Actor{IsAdmin: true, IsRequester: out.RequesterID == a.Identity.UserID}), "buyer": s.buyerRef(r.Context(), out.RequesterID, out.LegacyBuyerName.String), "manager": s.personByID(r.Context(), out.ManagerID)})
}

// changeAssetBuyer は PATCH /assets/{id}/buyer（Admin）。購入申請に紐付いたアセットは、申請と同じ変更を行う（食い違わない）。
func (s *server) changeAssetBuyer(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "assets.buyer", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in buyerInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var out store.DigitalAsset
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		as, err := q.GetDigitalAsset(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if as.RequestID.Valid {
			if _, err := s.changeBuyerTx(r.Context(), q, tx, a.Identity.UserID, as.RequestID, in); err != nil {
				return err
			}
			out, err = q.GetDigitalAsset(r.Context(), id)
			return err
		}
		note, err := checkText(in.Note, "変更の理由", 1, 300)
		if err != nil {
			return err
		}
		cur := buyerState{Buyer: as.PurchasedBy, LegacyName: as.LegacyBuyerName, Manager: as.ManagerID}
		next, err := s.resolveBuyer(r.Context(), cur, in, true) // 申請に紐付かないアセットは、購入者を未紐付けにもできる
		if err != nil {
			return err
		}
		if next == cur {
			return &errTx{http.StatusConflict, "NO_CHANGE", "変更がありません"}
		}
		if out, err = q.SetAssetBuyer(r.Context(), store.SetAssetBuyerParams{ID: id, PurchasedBy: next.Buyer, LegacyBuyerName: next.LegacyName, ManagerID: next.Manager}); err != nil {
			return err
		}
		if err := s.recordAssetBuyerHistory(r.Context(), q, a.Identity.UserID, id, cur, next, note); err != nil {
			return err
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.buyer_changed", map[string]any{"assetId": id.String()})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"buyer": s.buyerRef(r.Context(), out.PurchasedBy, out.LegacyBuyerName.String), "manager": s.personByID(r.Context(), out.ManagerID)})
}
