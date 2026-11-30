package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/authz"
	"github.com/nu-digital/nu_app/services/api/internal/expense"
	"github.com/nu-digital/nu_app/services/api/internal/expenseclass"
	"github.com/nu-digital/nu_app/services/api/internal/httpx"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 購入品の分類・物品管理への登録・デジタルアセット管理。設計: docs/design/phase3-accounting.md §23。
//   - 分類は「提案」（キーワードの規則）。確定は管理者。判断できないものは未分類のまま。
//   - 承認時に**登録の準備**（`register_plan`）を決めておき、**受領を確認してから**物品・アセットとして登録する（貸出可能になるのは登録後）。
//   - 1つの申請から物品・アセットが**二重に作られない**（`expense_inventory_links`・`digital_assets.request_id`が一意）。
//   - ライセンスキー・パスワードなどの秘密は保存しない。

// registerPlan は登録の準備（承認時に決める内容）。
type registerPlan struct {
	Name        string `json:"name"`
	CategoryID  string `json:"categoryId"`
	Quantity    int    `json:"quantity"`
	Location    string `json:"location"`
	Description string `json:"description"`
}

func receivedStatus(s string) bool {
	switch expense.Status(s) {
	case expense.Purchased, expense.ReceiptSubmitted, expense.ReceiptVerified, expense.Settled:
		return true
	}
	return false
}

// classifyRequest は POST /expense/requests/{id}/classify（Admin）。購入品の分類と、登録の準備を決める（承認時の「物品管理に追加しますか？」に当たる）。
func (s *server) classifyRequest(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.classify", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind string        `json:"kind"`
		Plan *registerPlan `json:"plan"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	var kind pgtype.Text
	switch in.Kind {
	case expenseclass.Inventory, expenseclass.DigitalAsset, expenseclass.ExpenseOnly:
		kind = pgtype.Text{String: in.Kind, Valid: true}
	case "": // 分類を外す（未分類に戻す）
	default:
		s.writeTxErr(w, r, invalid("分類が正しくありません"))
		return
	}
	var plan []byte
	if in.Plan != nil && in.Kind != expenseclass.ExpenseOnly && in.Kind != "" {
		p := *in.Plan
		var err error
		if p.Name, err = checkText(p.Name, "名前", 1, 100); err == nil {
			p.Description, err = checkText(p.Description, "説明", 0, 1000)
		}
		if err == nil {
			p.Location, err = checkText(p.Location, "保管場所", 0, 50)
		}
		if err == nil && (p.Quantity < 1 || p.Quantity > maxQuantity) {
			err = invalid("数量は1〜" + itoa(maxQuantity) + "で入力してください")
		}
		if err == nil {
			_, err = parseOptUUID(p.CategoryID)
		}
		if err != nil {
			s.writeTxErr(w, r, err)
			return
		}
		plan, _ = json.Marshal(p)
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
		if cur.Status == string(expense.Draft) || cur.Status == string(expense.Cancelled) || cur.Status == string(expense.Rejected) {
			return &errTx{http.StatusConflict, "INVALID_STATE", "申請中以降の申請だけ分類できます"}
		}
		if _, e := q.GetInventoryLink(r.Context(), id); e == nil && in.Kind != expenseclass.Inventory {
			return &errTx{http.StatusConflict, "ALREADY_REGISTERED", "物品管理に登録済みの申請の分類は変えられません"}
		}
		if out, err = q.SetClassification(r.Context(), store.SetClassificationParams{ID: id, Classification: kind, RegisterPlan: plan}); err != nil {
			return err
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "classify", FromStatus: pgtype.Text{String: cur.Status, Valid: true},
			ToStatus: pgtype.Text{String: out.Status, Valid: true}, Diff: []byte(`{}`), Note: "分類: " + in.Kind}); err != nil {
			return err
		}
		return s.requestAudit(r.Context(), q, a.Identity.UserID, id, "expense.request_classified", map[string]any{"number": requestNumber(cur.Seq), "kind": in.Kind})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toRequestView(out, "", expense.Actor{IsAdmin: true, IsRequester: out.RequesterID == a.Identity.UserID}))
}

// classificationInfo は管理者向けの分類の情報（提案・準備・重複の候補・登録済みの物品/アセット）。
func (s *server) classificationInfo(ctx context.Context, q *store.Queries, req store.ExpenseRequest) map[string]any {
	catName := ""
	if req.CategoryID.Valid {
		cats, _ := q.ListExpenseCategories(ctx)
		for _, c := range cats {
			if c.ID == req.CategoryID {
				catName = c.Name
			}
		}
	}
	sg := expenseclass.Suggest(req.Title, catName, req.Vendor)
	info := map[string]any{"classification": req.Classification.String, "suggestion": sg, "registerPlan": json.RawMessage(nilIfEmpty(req.RegisterPlan)), "linkedItemId": "", "assetId": "", "duplicates": []map[string]string{}}
	if l, err := q.GetInventoryLink(ctx, req.ID); err == nil {
		info["linkedItemId"] = l.ItemID.String()
	}
	if a, err := q.GetDigitalAssetByRequest(ctx, req.ID); err == nil {
		info["assetId"] = a.ID.String()
	}
	dups := []map[string]string{}
	if names, err := q.ListActiveInventoryNames(ctx); err == nil {
		for _, n := range names {
			if expenseclass.Similar(req.Title, n.Name) {
				dups = append(dups, map[string]string{"itemId": n.ID.String(), "name": n.Name})
			}
		}
	}
	info["duplicates"] = dups
	return info
}

func nilIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}

// registerInventory は POST /expense/requests/{id}/register-inventory（Admin）。**受領を確認してから**、購入品を物品管理に登録する（貸出可能になる）。
// 既存の物品へ数量を追加する（`existingItemId`）か、新しい物品を作る。1つの申請から二重に登録されない。
func (s *server) registerInventory(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.register_inventory", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Received       bool   `json:"received"` // 実物を受け取ったことを管理者が確認した
		ExistingItemID string `json:"existingItemId"`
		registerPlan
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if !in.Received {
		s.writeTxErr(w, r, invalid("実物を受け取ったことを確認してください（受領が確認できてから貸出可能になります）"))
		return
	}
	var out map[string]any
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		req, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if !receivedStatus(req.Status) {
			return &errTx{http.StatusConflict, "INVALID_STATE", "購入報告の後（購入・受領の後）に登録できます"}
		}
		if _, e := q.GetInventoryLink(r.Context(), id); e == nil {
			return &errTx{http.StatusConflict, "ALREADY_REGISTERED", "この申請は物品管理に登録済みです（二重には登録しません）"}
		}
		p := in.registerPlan
		if len(req.RegisterPlan) > 0 { // 承認時の準備を既定にして、この要求の指定で上書きする
			var base registerPlan
			if json.Unmarshal(req.RegisterPlan, &base) == nil {
				if p.Name == "" {
					p.Name = base.Name
				}
				if p.CategoryID == "" {
					p.CategoryID = base.CategoryID
				}
				if p.Quantity == 0 {
					p.Quantity = base.Quantity
				}
				if p.Location == "" {
					p.Location = base.Location
				}
				if p.Description == "" {
					p.Description = base.Description
				}
			}
		}
		if p.Name == "" {
			p.Name = req.Title
		}
		if p.Quantity == 0 {
			p.Quantity = int(req.Quantity)
		}
		if p.Name, err = checkText(p.Name, "名前", 1, 100); err == nil {
			p.Description, err = checkText(p.Description, "説明", 0, 1000)
		}
		if err == nil {
			p.Location, err = checkText(p.Location, "保管場所", 0, 50)
		}
		if err == nil && (p.Quantity < 1 || p.Quantity > maxQuantity) {
			err = invalid("数量は1〜" + itoa(maxQuantity) + "で入力してください")
		}
		if err != nil {
			return err
		}
		var itemID pgtype.UUID
		kind := "created"
		reason := "購入申請 " + requestNumber(req.Seq) + " による追加"
		if in.ExistingItemID != "" { // 既存の物品へ数量を追加（新規作成と区別する）
			exID, e := parseOptUUID(in.ExistingItemID)
			if e != nil {
				return e
			}
			cur, e := q.GetInventoryItemForUpdate(r.Context(), exID)
			if errors.Is(e, pgx.ErrNoRows) || (e == nil && cur.ArchivedAt.Valid) {
				return invalid("追加先の物品が見つかりません")
			}
			if e != nil {
				return e
			}
			if cur.Mode != "quantity" {
				return &errTx{http.StatusConflict, "NOT_QUANTITY_MODE", "個体管理の物品には、数量を追加できません（個体を登録してください）"}
			}
			total := int(cur.TotalQuantity) + p.Quantity
			if total > maxQuantity {
				return invalid("総数が上限を超えます")
			}
			if err := q.InsertInventoryAdjustment(r.Context(), store.InsertInventoryAdjustmentParams{ItemID: exID, ActorUserID: a.Identity.UserID, BeforeQuantity: cur.TotalQuantity, AfterQuantity: int32(total), Reason: reason}); err != nil {
				return err
			}
			if _, err := q.UpdateInventoryItem(r.Context(), store.UpdateInventoryItemParams{ID: exID, Name: cur.Name, Description: cur.Description, Category: cur.Category, CategoryID: cur.CategoryID, Location: cur.Location,
				TotalQuantity: int32(total), ArchivedAt: cur.ArchivedAt, Mode: cur.Mode}); err != nil {
				return err
			}
			itemID, kind = exID, "added"
		} else {
			cat, err := resolveCategory(r.Context(), q, p.CategoryID, "")
			if err != nil {
				return err
			}
			it, err := q.CreateInventoryItem(r.Context(), store.CreateInventoryItemParams{Name: p.Name, Description: p.Description, Category: cat.Name, CategoryID: cat.ID, Location: p.Location, Mode: "quantity", TotalQuantity: int32(p.Quantity)})
			if err != nil {
				return err
			}
			itemID = it.ID
			if req.ImageMediaID.Valid { // 申請に保存済みの商品画像を、新しい物品の写真に引き継ぐ（同じ画像を入れ直さない）
				if err := q.InsertOwnerMediaReference(r.Context(), store.InsertOwnerMediaReferenceParams{MediaID: req.ImageMediaID, OwnerType: "inventory_item", OwnerID: it.ID, Purpose: "photo"}); err != nil {
					return err
				}
				if err := q.InsertItemImage(r.Context(), store.InsertItemImageParams{ItemID: it.ID, MediaID: req.ImageMediaID, SortOrder: 0}); err != nil {
					return err
				}
				if err := q.SetItemPhoto(r.Context(), store.SetItemPhotoParams{ID: it.ID, CoverMediaID: req.ImageMediaID}); err != nil {
					return err
				}
			}
		}
		if err := q.InsertInventoryLink(r.Context(), store.InsertInventoryLinkParams{RequestID: id, ItemID: itemID, Kind: kind, Quantity: int32(p.Quantity), RegisteredBy: a.Identity.UserID}); err != nil {
			return err
		}
		if req.Classification.String != expenseclass.Inventory {
			if _, err := q.SetClassification(r.Context(), store.SetClassificationParams{ID: id, Classification: pgtype.Text{String: expenseclass.Inventory, Valid: true}, RegisterPlan: req.RegisterPlan}); err != nil {
				return err
			}
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "register_inventory", FromStatus: pgtype.Text{String: req.Status, Valid: true},
			ToStatus: pgtype.Text{String: req.Status, Valid: true}, Diff: []byte(`{}`), Note: fmt.Sprintf("物品管理に登録（%s・数量%d）", map[string]string{"created": "新規", "added": "既存へ追加"}[kind], p.Quantity)}); err != nil {
			return err
		}
		if err := s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "inventory.item_from_expense", map[string]any{"itemId": itemID.String(), "request": requestNumber(req.Seq), "kind": kind, "quantity": p.Quantity}); err != nil {
			return err
		}
		out = map[string]any{"itemId": itemID.String(), "kind": kind, "quantity": p.Quantity}
		return nil
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

// ---- デジタルアセット ----

type assetInput struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Vendor      string `json:"vendor"`
	URL         string `json:"url"`
	LicenseType string `json:"licenseType"`
	Seats       *int   `json:"seats"`
	PurchasedOn string `json:"purchasedOn"`
	PriceYen    *int64 `json:"priceYen"`
	ExpiresOn   string `json:"expiresOn"`
	AutoRenew   *bool  `json:"autoRenew"`
	Note        string `json:"note"`
	Received    bool   `json:"received"` // 申請からの登録のとき: 購入・受領を確認した
	// 利用形態（空＝変えない。作成時は未確認）。project_only のときは scopeProjectId が必須
	UsageScope     string `json:"usageScope"`
	ScopeProjectID string `json:"scopeProjectId"`
}

type checkedAsset struct {
	name, vendor, url, note string
	seats                   pgtype.Int4
	price                   pgtype.Int8
	purchased, expires      pgtype.Date
	renew                   pgtype.Bool
}

func checkAsset(in assetInput) (c checkedAsset, err error) {
	if c.name, err = checkText(in.Name, "名前", 1, 200); err != nil {
		return
	}
	if c.vendor, err = checkText(in.Vendor, "購入元", 0, 200); err != nil {
		return
	}
	if c.note, err = checkText(in.Note, "備考", 0, 1000); err != nil {
		return
	}
	if c.url, err = checkURL(in.URL); err != nil {
		return
	}
	switch in.Kind {
	case "asset", "software", "subscription", "other":
	default:
		return c, invalid("種類が正しくありません")
	}
	switch in.LicenseType {
	case "perpetual", "subscription", "personal", "team", "seat", "unknown":
	default:
		return c, invalid("ライセンス形態が正しくありません")
	}
	if in.Seats != nil {
		if *in.Seats < 1 || *in.Seats > 10000 {
			return c, invalid("利用可能人数は1〜10000です")
		}
		c.seats = pgtype.Int4{Int32: int32(*in.Seats), Valid: true}
	}
	if in.PriceYen != nil {
		if *in.PriceYen < 0 || *in.PriceYen > expense.MaxTotalYen {
			return c, invalid("金額が正しくありません")
		}
		c.price = pgtype.Int8{Int64: *in.PriceYen, Valid: true}
	}
	parse := func(v, label string) (pgtype.Date, error) {
		if v == "" {
			return pgtype.Date{}, nil
		}
		t, e := time.Parse("2006-01-02", v)
		if e != nil {
			return pgtype.Date{}, invalid(label + "の形式が正しくありません（YYYY-MM-DD）")
		}
		return pgtype.Date{Time: t, Valid: true}, nil
	}
	if c.purchased, err = parse(in.PurchasedOn, "購入日"); err != nil {
		return
	}
	if c.expires, err = parse(in.ExpiresOn, "契約期限"); err != nil {
		return
	}
	if in.AutoRenew != nil {
		c.renew = pgtype.Bool{Bool: *in.AutoRenew, Valid: true}
	}
	return
}

type assetView struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Kind             string   `json:"kind"`
	Vendor           string   `json:"vendor"`
	URL              string   `json:"url"`
	LicenseType      string   `json:"licenseType"`
	Seats            *int32   `json:"seats"`
	PurchasedOn      *string  `json:"purchasedOn"`
	PriceYen         *int64   `json:"priceYen"`
	ExpiresOn        *string  `json:"expiresOn"`
	AutoRenew        *bool    `json:"autoRenew"`
	Purchaser        string   `json:"purchaser"`
	RequestID        string   `json:"requestId"`
	Note             string   `json:"note"`
	ImageMediaID     string   `json:"imageMediaId"`
	ImageSourceURL   string   `json:"imageSourceUrl"`
	ImageNote        string   `json:"imageNote"`
	EnrichmentStatus string   `json:"enrichmentStatus"` // identified＝確認済み／provisional＝暫定／空＝未補完
	UserCount        int      `json:"userCount"`
	Users            []assetU `json:"users,omitempty"`
	// ライセンスの利用形態（ライセンス条件に応じて管理者が設定。未設定は unconfirmed＝未確認）
	UsageScope       string     `json:"usageScope"`
	ScopeProjectID   string     `json:"scopeProjectId"`
	ScopeProjectName string     `json:"scopeProjectName"`
	SeatsRemaining   *int       `json:"seatsRemaining"` // seats があるとき、残りの席数（seats − 割り当て人数）
	Buyer            *personRef `json:"buyer"`          // 実際の購入者（アイコン・名前。未紐付けは台帳の表記）
	Manager          *personRef `json:"manager"`        // 現在の管理担当者
	// 一覧のカード用: 利用できるメンバー（先頭から）と、使っている作品・イベント名
	Members  []assetU `json:"members,omitempty"`
	Projects []string `json:"projects,omitempty"`
	History  []assetH `json:"history,omitempty"` // 購入者・管理担当者・利用形態の変更履歴（管理者のみ）
}

type assetH struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actorName"`
	Field  string    `json:"field"`
	Before string    `json:"before"`
	After  string    `json:"after"`
	Note   string    `json:"note"`
}

type assetU struct {
	UserID        string `json:"userId"`
	DisplayName   string `json:"displayName"`
	AvatarMediaID string `json:"avatarMediaId"`
	ProjectID     string `json:"projectId"`
	ProjectName   string `json:"projectName"`
}

func dateStr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	v := d.Time.Format("2006-01-02")
	return &v
}

func assetFrom(a store.DigitalAsset, purchaser string, n int) assetView {
	v := assetView{ID: a.ID.String(), Name: a.Name, Kind: a.Kind, Vendor: a.Vendor, URL: a.Url, LicenseType: a.LicenseType, PurchasedOn: dateStr(a.PurchasedOn), ExpiresOn: dateStr(a.ExpiresOn),
		Purchaser: purchaser, RequestID: uuidStr(a.RequestID), Note: a.Note, UserCount: n,
		ImageMediaID: uuidStr(a.ImageMediaID), ImageSourceURL: a.ImageSourceUrl.String, ImageNote: a.ImageNote.String, EnrichmentStatus: a.EnrichmentStatus.String,
		UsageScope: a.UsageScope, ScopeProjectID: uuidStr(a.ScopeProjectID)}
	if a.Seats.Valid {
		x := a.Seats.Int32
		v.Seats = &x
		left := int(x) - n
		v.SeatsRemaining = &left
	}
	if a.PriceYen.Valid {
		x := a.PriceYen.Int64
		v.PriceYen = &x
	}
	if a.AutoRenew.Valid {
		x := a.AutoRenew.Bool
		v.AutoRenew = &x
	}
	return v
}

// listAssets は GET /assets（Member）。購入済みのアセット・ソフトウェアの一覧。**秘密（ライセンスキー等）は保存していないので表示しない**。ファイル自体の配布ではない。
func (s *server) listAssets(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorize(w, r, "assets.list", authz.Resource{}); !ok {
		return
	}
	rows, err := store.New(s.Pool).ListDigitalAssets(r.Context())
	if err != nil {
		s.internal(w, r)
		return
	}
	items := make([]assetView, 0, len(rows))
	for _, x := range rows {
		items = append(items, assetFrom(store.DigitalAsset{ID: x.ID, Name: x.Name, Kind: x.Kind, Vendor: x.Vendor, Url: x.Url, LicenseType: x.LicenseType, Seats: x.Seats, PurchasedOn: x.PurchasedOn, PriceYen: x.PriceYen,
			ExpiresOn: x.ExpiresOn, AutoRenew: x.AutoRenew, PurchasedBy: x.PurchasedBy, RequestID: x.RequestID, Note: x.Note,
			ImageMediaID: x.ImageMediaID, ImageSourceUrl: x.ImageSourceUrl, ImageNote: x.ImageNote, EnrichmentStatus: x.EnrichmentStatus,
			UsageScope: x.UsageScope, ScopeProjectID: x.ScopeProjectID, ManagerID: x.ManagerID, LegacyBuyerName: x.LegacyBuyerName}, x.PurchaserName, int(x.UserCount)))
		v := &items[len(items)-1]
		v.ScopeProjectName = x.ScopeProjectName
		// 購入申請に紐付いたアセットは、申請の購入者を正とする（SQLで eff_* に解決済み）
		if x.EffBuyer.Valid {
			v.Buyer = &personRef{UserID: x.EffBuyer.String(), DisplayName: x.PurchaserName, AvatarMediaID: uuidStr(x.PurchaserAvatar), Linked: true}
			v.Purchaser = x.PurchaserName
		} else if x.EffLegacy != "" {
			v.Buyer = &personRef{DisplayName: x.EffLegacy}
			v.Purchaser = x.EffLegacy
		}
		if x.EffManager.Valid {
			v.Manager = &personRef{UserID: x.EffManager.String(), DisplayName: x.ManagerName, AvatarMediaID: uuidStr(x.ManagerAvatar), Linked: true}
		}
	}
	// カード用: 利用できるメンバー（先頭6人）と使っている作品・イベント名
	if us, err := store.New(s.Pool).ListAllAssetUsers(r.Context()); err == nil {
		byAsset := map[string]*assetView{}
		for i := range items {
			byAsset[items[i].ID] = &items[i]
		}
		seenProj := map[string]map[string]bool{}
		for _, u := range us {
			v := byAsset[u.AssetID.String()]
			if v == nil {
				continue
			}
			if len(v.Members) < 6 {
				v.Members = append(v.Members, assetU{UserID: u.UserID.String(), DisplayName: u.DisplayName, AvatarMediaID: uuidStr(u.AvatarMediaID)})
			}
			if u.ProjectName != "" {
				if seenProj[v.ID] == nil {
					seenProj[v.ID] = map[string]bool{}
				}
				if !seenProj[v.ID][u.ProjectName] {
					seenProj[v.ID][u.ProjectName] = true
					v.Projects = append(v.Projects, u.ProjectName)
				}
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) getAsset(w http.ResponseWriter, r *http.Request) {
	au, ok := s.authorize(w, r, "assets.get", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	q := store.New(s.Pool)
	a, err := q.GetDigitalAsset(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, r, http.StatusNotFound, "NOT_FOUND", "見つかりません")
		return
	}
	if err != nil {
		s.internal(w, r)
		return
	}
	v := assetFrom(a, s.displayName(r.Context(), q, a.PurchasedBy), 0)
	us, _ := q.ListAllAssetUsers(r.Context())
	for _, u := range us {
		if u.AssetID != id {
			continue
		}
		v.Users = append(v.Users, assetU{UserID: u.UserID.String(), DisplayName: u.DisplayName, AvatarMediaID: uuidStr(u.AvatarMediaID), ProjectID: uuidStr(u.ProjectID), ProjectName: u.ProjectName})
	}
	v.UserCount = len(v.Users)
	if a.Seats.Valid {
		left := int(a.Seats.Int32) - v.UserCount
		v.SeatsRemaining = &left
	}
	// 購入申請に紐付いたアセットは、申請の購入者・管理担当者を正とする
	buyerID, legacy, managerID := a.PurchasedBy, a.LegacyBuyerName, a.ManagerID
	if a.RequestID.Valid {
		if rq, err := q.GetExpenseRequest(r.Context(), a.RequestID); err == nil {
			buyerID, legacy, managerID = rq.RequesterID, rq.LegacyBuyerName, rq.ManagerID
		}
	}
	v.Buyer = s.buyerRef(r.Context(), buyerID, legacy.String)
	if v.Buyer != nil {
		v.Purchaser = v.Buyer.DisplayName
	}
	v.Manager = s.personByID(r.Context(), managerID)
	if a.ScopeProjectID.Valid {
		v.ScopeProjectName, _ = s.projectName(r.Context(), a.ScopeProjectID)
	}
	if isAdminRoles(au) {
		hs, _ := q.ListAssetHistory(r.Context(), id)
		for _, h := range hs {
			v.History = append(v.History, assetH{At: h.At.Time, Actor: h.ActorName, Field: h.Field, Before: h.Before, After: h.After, Note: h.Note})
		}
	}
	httpx.JSON(w, http.StatusOK, v)
}

// createAsset は POST /assets（Admin）。申請と関係なく登録する場合。
func (s *server) createAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "assets.create", authz.Resource{})
	if !ok {
		return
	}
	var in assetInput
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := checkAsset(in)
	scope, scopeProject, scopeSet, serr := checkScope(in)
	if err == nil {
		err = serr
	}
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.DigitalAsset
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		out, err = q.CreateDigitalAsset(r.Context(), store.CreateDigitalAssetParams{Name: c.name, Kind: in.Kind, Vendor: c.vendor, Url: c.url, LicenseType: in.LicenseType, Seats: c.seats, PurchasedOn: c.purchased,
			PriceYen: c.price, ExpiresOn: c.expires, AutoRenew: c.renew, Note: c.note, CreatedBy: a.Identity.UserID})
		if err != nil {
			return err
		}
		if scopeSet {
			if err := s.applyScope(r.Context(), q, a.Identity.UserID, out, scope, scopeProject); err != nil {
				return err
			}
			out.UsageScope, out.ScopeProjectID = scope, scopeProject
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.created", map[string]any{"assetId": out.ID.String()})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, assetFrom(out, "", 0))
}

func (s *server) updateAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "assets.update", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in assetInput
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := checkAsset(in)
	scope, scopeProject, scopeSet, serr := checkScope(in)
	if err == nil {
		err = serr
	}
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	var out store.DigitalAsset
	err = s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		before, err := q.GetDigitalAsset(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		out, err = q.UpdateDigitalAsset(r.Context(), store.UpdateDigitalAssetParams{ID: id, Name: c.name, Kind: in.Kind, Vendor: c.vendor, Url: c.url, LicenseType: in.LicenseType, Seats: c.seats, PurchasedOn: c.purchased,
			PriceYen: c.price, ExpiresOn: c.expires, AutoRenew: c.renew, Note: c.note})
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if before.Seats != c.seats {
			if err := q.InsertAssetHistory(r.Context(), store.InsertAssetHistoryParams{AssetID: id, ActorID: a.Identity.UserID, Field: "seats", Before: seatText(before.Seats), After: seatText(c.seats)}); err != nil {
				return err
			}
		}
		if scopeSet {
			if err := s.applyScope(r.Context(), q, a.Identity.UserID, before, scope, scopeProject); err != nil {
				return err
			}
			out.UsageScope, out.ScopeProjectID = scope, scopeProject
		} else {
			out.UsageScope, out.ScopeProjectID = before.UsageScope, before.ScopeProjectID
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.updated", map[string]any{"assetId": id.String()})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, assetFrom(out, "", 0))
}

// setAssetUsers は PUT /assets/{id}/users（Admin）。誰が・どの制作で使っているか。利用可能人数（seats）を超える登録は警告（422）。
func (s *server) setAssetUsers(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "assets.users", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in struct {
		Users []struct {
			UserID    string `json:"userId"`
			ProjectID string `json:"projectId"`
		} `json:"users"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	seen := map[string]bool{}
	type pair struct{ u, p pgtype.UUID }
	var ps []pair
	for _, x := range in.Users {
		u, e1 := parseOptUUID(x.UserID)
		p, e2 := parseOptUUID(x.ProjectID)
		if e1 != nil || e2 != nil || !u.Valid || seen[u.String()] {
			s.writeTxErr(w, r, invalid("利用者の指定が正しくありません（重複・ID）"))
			return
		}
		seen[u.String()] = true
		ps = append(ps, pair{u, p})
	}
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		as, err := q.GetDigitalAsset(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if as.Seats.Valid && len(ps) > int(as.Seats.Int32) {
			return &errTx{http.StatusUnprocessableEntity, "SEATS_EXCEEDED", fmt.Sprintf("利用可能人数（%d人）を超えています。ライセンス条件を確認してください", as.Seats.Int32)}
		}
		if as.UsageScope == "project_only" {
			for i := range ps {
				ps[i].p = as.ScopeProjectID // 作品限定のアセットは、対象の作品・イベントでの利用に固定する
			}
		}
		if err := q.DeleteAssetUsers(r.Context(), id); err != nil {
			return err
		}
		for _, p := range ps {
			if err := q.InsertAssetUser(r.Context(), store.InsertAssetUserParams{AssetID: id, UserID: p.u, ProjectID: p.p, AddedBy: a.Identity.UserID}); err != nil {
				return invalid("利用者または作品・イベントが見つかりません")
			}
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.users_set", map[string]any{"assetId": id.String(), "count": len(ps)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(ps)})
}

// registerAsset は POST /expense/requests/{id}/register-asset（Admin）。購入申請からデジタルアセットとして登録する（購入・受領の確認後。二重に登録しない）。
func (s *server) registerAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := s.authorize(w, r, "expense.register_asset", authz.Resource{})
	if !ok {
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	var in assetInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if !in.Received {
		s.writeTxErr(w, r, invalid("購入・受領（入手）を確認してください"))
		return
	}
	var out store.DigitalAsset
	err := s.inTx(r.Context(), func(q *store.Queries, tx pgx.Tx) error {
		req, err := q.GetExpenseRequestForUpdate(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &errTx{http.StatusNotFound, "NOT_FOUND", "見つかりません"}
		}
		if err != nil {
			return err
		}
		if !receivedStatus(req.Status) {
			return &errTx{http.StatusConflict, "INVALID_STATE", "購入報告の後に登録できます"}
		}
		if _, e := q.GetDigitalAssetByRequest(r.Context(), id); e == nil {
			return &errTx{http.StatusConflict, "ALREADY_REGISTERED", "この申請は登録済みです（二重には登録しません）"}
		}
		if in.Name == "" {
			in.Name = req.Title
		}
		if in.Vendor == "" {
			in.Vendor = req.Vendor
		}
		if in.URL == "" {
			in.URL = req.Url
		}
		if in.PriceYen == nil {
			p := req.PlannedTotalYen
			if req.ActualTotalYen.Valid {
				p = req.ActualTotalYen.Int64
			}
			in.PriceYen = &p
		}
		if in.PurchasedOn == "" && req.PurchasedOn.Valid {
			in.PurchasedOn = req.PurchasedOn.Time.Format("2006-01-02")
		}
		if in.Kind == "" {
			in.Kind = "asset"
		}
		if in.LicenseType == "" {
			in.LicenseType = "unknown" // 確認できないライセンス形態は確定しない
		}
		c, err := checkAsset(in)
		if err != nil {
			return err
		}
		out, err = q.CreateDigitalAsset(r.Context(), store.CreateDigitalAssetParams{Name: c.name, Kind: in.Kind, Vendor: c.vendor, Url: c.url, LicenseType: in.LicenseType, Seats: c.seats, PurchasedOn: c.purchased,
			PriceYen: c.price, ExpiresOn: c.expires, AutoRenew: c.renew, PurchasedBy: req.RequesterID, RequestID: pgtype.UUID{Bytes: req.ID.Bytes, Valid: true}, Note: c.note, CreatedBy: a.Identity.UserID})
		if err != nil {
			return err
		}
		if req.Classification.String != expenseclass.DigitalAsset {
			if _, err := q.SetClassification(r.Context(), store.SetClassificationParams{ID: id, Classification: pgtype.Text{String: expenseclass.DigitalAsset, Valid: true}, RegisterPlan: req.RegisterPlan}); err != nil {
				return err
			}
		}
		if err := q.InsertExpenseHistory(r.Context(), store.InsertExpenseHistoryParams{RequestID: id, ActorID: a.Identity.UserID, Action: "register_asset", FromStatus: pgtype.Text{String: req.Status, Valid: true},
			ToStatus: pgtype.Text{String: req.Status, Valid: true}, Diff: []byte(`{}`), Note: "デジタルアセットとして登録"}); err != nil {
			return err
		}
		return s.auditEvent(r.Context(), q, a.Identity.UserID, a.Identity.UserID, "assets.from_expense", map[string]any{"assetId": out.ID.String(), "request": requestNumber(req.Seq)})
	})
	if err != nil {
		s.writeTxErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, assetFrom(out, "", 0))
}

func seatText(x pgtype.Int4) string {
	if !x.Valid {
		return "（制限なし・不明）"
	}
	return fmt.Sprintf("%d席", x.Int32)
}
