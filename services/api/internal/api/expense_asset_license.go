package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// アセットの利用形態（usage_scope）。購入元（Unity Asset Storeなど）だけで全員が使えると判断せず、ライセンス条件に応じて管理者が設定する。
var scopeLabels = map[string]string{
	"unconfirmed":   "未確認",
	"org_shared":    "団体内で共有",
	"seat_limited":  "人数（席）に上限あり",
	"named_members": "特定のメンバーのみ",
	"project_only":  "特定の作品・イベントに限定",
}

func (s *server) projectName(ctx context.Context, id pgtype.UUID) (string, error) {
	var n string
	err := s.Pool.QueryRow(ctx, `SELECT name FROM projects WHERE id = $1`, id).Scan(&n)
	return n, err
}

// checkScope は利用形態の入力を検査する。scope が空なら「変えない」（ok=false）。
func checkScope(in assetInput) (scope string, project pgtype.UUID, ok bool, err error) {
	if in.UsageScope == "" {
		return "", pgtype.UUID{}, false, nil
	}
	if _, valid := scopeLabels[in.UsageScope]; !valid {
		return "", pgtype.UUID{}, false, invalid("利用形態が正しくありません")
	}
	project, perr := parseOptUUID(in.ScopeProjectID)
	if perr != nil {
		return "", pgtype.UUID{}, false, invalid("作品・イベントの指定が正しくありません")
	}
	switch in.UsageScope {
	case "project_only":
		if !project.Valid {
			return "", pgtype.UUID{}, false, invalid("「特定の作品・イベントに限定」では、対象の作品・イベントを選んでください")
		}
	default:
		project = pgtype.UUID{}
	}
	if in.UsageScope == "seat_limited" && in.Seats == nil {
		return "", pgtype.UUID{}, false, invalid("「人数（席）に上限あり」では、利用可能人数を入力してください")
	}
	return in.UsageScope, project, true, nil
}

// applyScope は利用形態を設定し、変更があれば履歴を残す（トランザクション内）。
func (s *server) applyScope(ctx context.Context, q *store.Queries, actor pgtype.UUID, cur store.DigitalAsset, scope string, project pgtype.UUID) error {
	if cur.UsageScope == scope && cur.ScopeProjectID == project {
		return nil
	}
	if _, err := q.SetAssetScope(ctx, store.SetAssetScopeParams{ID: cur.ID, UsageScope: scope, ScopeProjectID: project}); err != nil {
		return invalid("作品・イベントが見つかりません")
	}
	if cur.UsageScope != scope {
		if err := q.InsertAssetHistory(ctx, store.InsertAssetHistoryParams{AssetID: cur.ID, ActorID: actor, Field: "usage_scope", Before: scopeLabels[cur.UsageScope], After: scopeLabels[scope]}); err != nil {
			return err
		}
	}
	if cur.ScopeProjectID != project {
		before, after := "（なし）", "（なし）"
		if cur.ScopeProjectID.Valid {
			before, _ = s.projectName(ctx, cur.ScopeProjectID)
		}
		if project.Valid {
			after, _ = s.projectName(ctx, project)
		}
		return q.InsertAssetHistory(ctx, store.InsertAssetHistoryParams{AssetID: cur.ID, ActorID: actor, Field: "scope_project", Before: before, After: after})
	}
	return nil
}

// assignAssetMembers は POST /assets/{id}/assign-members（Admin）`{all:true}`または`{userIds:[…]}`。
// 利用形態が「未確認」でないアセットに、有効なメンバーを**追加**で一括割り当てする（外さない）。人数（席）の上限を超えるときは422で、何も変えない。
// 個別の貸出・返却は不要（団体で共有できるアセット向け）。「特定の作品・イベントに限定」では、割り当てが対象の作品に紐付く。
func (s *server) assignAssetMembers(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "assets.assign", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		All     bool     `json:"all"`
		UserIDs []string `json:"userIds"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.All == (len(in.UserIDs) > 0) {
		s.writeTxErr(w, r, invalid("all:true かuserIdsのどちらか一方を指定してください"))
		return
	}
	var added, total int
	var remaining *int
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		as, err := q.GetDigitalAsset(r.Context(), id)
		if err == pgx.ErrNoRows {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `SELECT 1 FROM digital_assets WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if as.UsageScope == "unconfirmed" {
			return &errTx{http.StatusConflict, "LICENSE_UNCONFIRMED", "ライセンス条件が未確認です。利用形態を設定してから割り当ててください"}
		}
		existing := map[string]bool{}
		us, err := q.ListAssetUsers(r.Context(), id)
		if err != nil {
			return err
		}
		for _, u := range us {
			existing[u.UserID.String()] = true
		}
		var want []pgtype.UUID
		if in.All {
			ids, err := q.ListActiveUserIDs(r.Context())
			if err != nil {
				return err
			}
			want = ids
		} else {
			for _, x := range in.UserIDs {
				u, e := parseOptUUID(x)
				if e != nil || !u.Valid {
					return invalid("メンバーの指定が正しくありません")
				}
				want = append(want, u)
			}
		}
		var add []pgtype.UUID
		seen := map[string]bool{}
		for _, u := range want {
			k := u.String()
			if !existing[k] && !seen[k] {
				seen[k] = true
				add = append(add, u)
			}
		}
		total = len(existing) + len(add)
		if as.Seats.Valid && total > int(as.Seats.Int32) {
			left := int(as.Seats.Int32) - len(existing)
			if left < 0 {
				left = 0
			}
			return &errTx{http.StatusUnprocessableEntity, "SEATS_EXCEEDED", fmt.Sprintf("利用可能人数（%d人）を超えます。残りは%d席です（追加しようとした人数: %d）", as.Seats.Int32, left, len(add))}
		}
		for _, u := range add {
			if err := q.InsertAssetUser(r.Context(), store.InsertAssetUserParams{AssetID: id, UserID: u, ProjectID: as.ScopeProjectID, AddedBy: a.Identity.UserID}); err != nil {
				return invalid("メンバーが見つかりません")
			}
		}
		added = len(add)
		if as.Seats.Valid {
			left := int(as.Seats.Int32) - total
			remaining = &left
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.members_assigned", map[string]any{"assetId": id.String(), "added": added})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"added": added, "total": total, "seatsRemaining": remaining})
}
