package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
)

// projectInvolved は、そのユーザーが作品・イベントの関係者か（管理者・作成者・紐付いた記事/作品の作成者・共同編集者・制作メンバー）。
// 支出の金額・購入申請の一覧は、管理者と関係者にだけ見せる（一般のメンバーには見せない）。
func (s *server) projectInvolved(ctx context.Context, projectID, userID pgtype.UUID) bool {
	var ok bool
	_ = s.Pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM projects p WHERE p.id = $1 AND (
    p.created_by = $2
    OR EXISTS (SELECT 1 FROM contents c WHERE c.id = p.content_id AND c.creator_user_id = $2)
    OR EXISTS (SELECT 1 FROM content_collaborators cc WHERE cc.content_id = p.content_id AND cc.user_id = $2)
    OR EXISTS (SELECT 1 FROM contents c JOIN work_contributors w ON w.content_id = c.id AND w.revision_id = c.working_revision_id WHERE c.id = p.content_id AND w.user_id = $2)
    OR EXISTS (SELECT 1 FROM digital_asset_users u WHERE u.project_id = p.id AND u.user_id = $2)
  ))`, projectID, userID).Scan(&ok)
	return ok
}

type projectMember struct {
	UserID        string `json:"userId"`
	DisplayName   string `json:"displayName"`
	AvatarMediaID string `json:"avatarMediaId"`
	Role          string `json:"role"`
}

type projectRequest struct {
	ID        string     `json:"id"`
	Number    string     `json:"number"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	AmountYen int64      `json:"amountYen"` // 購入報告後は実額、それまでは予定額
	Actual    bool       `json:"actual"`
	Buyer     *personRef `json:"buyer"`
	ItemID    string     `json:"itemId"`
	ItemName  string     `json:"itemName"`
	AssetID   string     `json:"assetId"`
	AssetName string     `json:"assetName"`
}

// getProject は GET /expense/projects/{id}（Member）。作品・イベントの詳細: 紐付いた記事・作品（下書きを含む。公開状態も）、制作メンバー、
// 使っているデジタルアセット、購入した物品。**金額・購入申請の一覧は、管理者と関係者だけ**（canSeeSpending）。公開サイトには出さない。
func (s *server) getProject(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.projects.get", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var p struct {
		Name, Kind, Status, Note string
		ContentID                pgtype.UUID
		StartsOn, EndsOn         pgtype.Date
		CreatedBy                pgtype.UUID
	}
	err := s.Pool.QueryRow(ctx, `SELECT name, kind, status, note, content_id, starts_on, ends_on, created_by FROM projects WHERE id = $1`, id).Scan(&p.Name, &p.Kind, &p.Status, &p.Note, &p.ContentID, &p.StartsOn, &p.EndsOn, &p.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	admin := isAdminRoles(a)
	canSee := admin || s.projectInvolved(ctx, id, a.Identity.UserID)
	out := map[string]any{"id": id.String(), "name": p.Name, "kind": p.Kind, "status": p.Status, "note": p.Note, "contentId": uuidStr(p.ContentID),
		"startsOn": dateStr(p.StartsOn), "endsOn": dateStr(p.EndsOn), "canSeeSpending": canSee, "createdBy": s.personByID(ctx, p.CreatedBy)}

	// 紐付いた記事・作品（作成途中の下書きも、ここでは内部の情報として見える）
	if p.ContentID.Valid {
		var c struct {
			Title, Type, Section, Slug string
			Published                  bool
			Unpublished                bool
		}
		if err := s.Pool.QueryRow(ctx, `SELECT r.title, c.type, c.section, c.slug, c.published_revision_id IS NOT NULL, c.working_revision_id IS DISTINCT FROM c.published_revision_id
		  FROM contents c JOIN content_revisions r ON r.id = c.working_revision_id WHERE c.id = $1 AND c.archived_at IS NULL`, p.ContentID).Scan(&c.Title, &c.Type, &c.Section, &c.Slug, &c.Published, &c.Unpublished); err == nil {
			out["content"] = map[string]any{"id": p.ContentID.String(), "title": c.Title, "type": c.Type, "section": c.Section, "isPublished": c.Published, "hasUnpublishedChanges": c.Unpublished}
		}
	}
	// 制作メンバー（作成者・共同編集者・作品の制作メンバー）
	members := []projectMember{}
	rows, err := s.Pool.Query(ctx, `
SELECT x.user_id, COALESCE(pr.display_name, ''), pr.avatar_media_id, x.role FROM (
  SELECT p.created_by AS user_id, 'この作品・イベントを登録' AS role, 1 AS ord FROM projects p WHERE p.id = $1
  UNION ALL SELECT c.creator_user_id, '記事・作品の作成者', 2 FROM projects p JOIN contents c ON c.id = p.content_id WHERE p.id = $1
  UNION ALL SELECT cc.user_id, '共同編集者', 3 FROM projects p JOIN content_collaborators cc ON cc.content_id = p.content_id WHERE p.id = $1
  UNION ALL SELECT w.user_id, w.role_label, 4 FROM projects p JOIN contents c ON c.id = p.content_id JOIN work_contributors w ON w.content_id = c.id AND w.revision_id = c.working_revision_id WHERE p.id = $1
) x LEFT JOIN profiles pr ON pr.user_id = x.user_id ORDER BY x.ord, 2`, id)
	if err != nil {
		s.internal(w, r)
		return
	}
	seen := map[string]bool{}
	for rows.Next() {
		var m projectMember
		var uid, av pgtype.UUID
		if err := rows.Scan(&uid, &m.DisplayName, &av, &m.Role); err != nil {
			rows.Close()
			s.internal(w, r)
			return
		}
		if seen[uid.String()] {
			continue
		}
		seen[uid.String()] = true
		m.UserID, m.AvatarMediaID = uid.String(), uuidStr(av)
		members = append(members, m)
	}
	rows.Close()
	out["members"] = members

	// 使っているデジタルアセット（利用者の割り当て、または作品限定のアセット）
	assets := []map[string]any{}
	ar, err := s.Pool.Query(ctx, `
SELECT a.id, a.name, a.vendor, a.url, a.usage_scope, (SELECT count(*) FROM digital_asset_users u WHERE u.asset_id = a.id AND u.project_id = $1)::int
FROM digital_assets a WHERE a.scope_project_id = $1 OR EXISTS (SELECT 1 FROM digital_asset_users u WHERE u.asset_id = a.id AND u.project_id = $1) ORDER BY a.name`, id)
	if err == nil {
		for ar.Next() {
			var aid pgtype.UUID
			var name, vendor, url, scope string
			var n int
			if ar.Scan(&aid, &name, &vendor, &url, &scope, &n) == nil {
				assets = append(assets, map[string]any{"id": aid.String(), "name": name, "vendor": vendor, "url": url, "usageScope": scope, "userCount": n})
			}
		}
		ar.Close()
	}
	out["assets"] = assets

	// 購入した物品（この作品・イベントの申請から物品管理へ登録されたもの）
	items := []map[string]any{}
	ir, err := s.Pool.Query(ctx, `
SELECT i.id, i.name, l.quantity FROM expense_inventory_links l JOIN expense_requests r ON r.id = l.request_id JOIN inventory_items i ON i.id = l.item_id
WHERE r.project_id = $1 AND i.archived_at IS NULL ORDER BY i.name`, id)
	if err == nil {
		for ir.Next() {
			var iid pgtype.UUID
			var name string
			var q int
			if ir.Scan(&iid, &name, &q) == nil {
				items = append(items, map[string]any{"id": iid.String(), "name": name, "quantity": q})
			}
		}
		ir.Close()
	}
	out["items"] = items

	// 支出（管理者と関係者だけ）。下書き・取り消しは数えない。承認前は「申請中」、承認以降を「予定」、購入報告以降を「実額」として分ける
	if canSee {
		reqs := []projectRequest{}
		var plannedYen, actualYen, settledYen int64
		rr, err := s.Pool.Query(ctx, `
SELECT r.id, r.seq, r.title, r.status, r.planned_total_yen, r.actual_total_yen, r.requester_id, COALESCE(r.legacy_buyer_name, ''),
       COALESCE(l.item_id::text, ''), COALESCE(i.name, ''), COALESCE(da.id::text, ''), COALESCE(da.name, '')
FROM expense_requests r
LEFT JOIN expense_inventory_links l ON l.request_id = r.id LEFT JOIN inventory_items i ON i.id = l.item_id
LEFT JOIN digital_assets da ON da.request_id = r.id
WHERE r.project_id = $1 AND r.status NOT IN ('draft', 'cancelled', 'rejected', 'returned') ORDER BY r.seq DESC`, id)
		if err != nil {
			s.internal(w, r)
			return
		}
		type row struct {
			pr    projectRequest
			buyer pgtype.UUID
			name  string
			seq   int64
		}
		var list []row
		for rr.Next() {
			var x row
			var rid pgtype.UUID
			var planned int64
			var actual pgtype.Int8
			if err := rr.Scan(&rid, &x.seq, &x.pr.Title, &x.pr.Status, &planned, &actual, &x.buyer, &x.name, &x.pr.ItemID, &x.pr.ItemName, &x.pr.AssetID, &x.pr.AssetName); err != nil {
				rr.Close()
				s.internal(w, r)
				return
			}
			x.pr.ID, x.pr.Number = rid.String(), requestNumber(x.seq)
			switch x.pr.Status {
			case "submitted", "approved":
				x.pr.AmountYen = planned
				plannedYen += planned
			default: // purchased 以降
				v := planned
				if actual.Valid {
					v = actual.Int64
				}
				x.pr.AmountYen, x.pr.Actual = v, true
				actualYen += v
				if x.pr.Status == "settled" {
					settledYen += v
				}
			}
			list = append(list, x)
		}
		rr.Close()
		for _, x := range list {
			x.pr.Buyer = s.buyerRef(ctx, x.buyer, x.name)
			reqs = append(reqs, x.pr)
		}
		out["requests"] = reqs
		out["spending"] = map[string]any{"pendingOrApprovedYen": plannedYen, "purchasedYen": actualYen, "settledYen": settledYen, "unsettledYen": actualYen - settledYen}
	}
	httpx.JSON(w, http.StatusOK, out)
}
