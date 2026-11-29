// Package enrichapply は、調査済みの商品情報（正式名・メーカー・説明・商品URL・画像と出典・分類）を、**取り込み済みの台帳の購入申請**に反映し、
// 物品管理・デジタルアセット管理へ登録する（既存の台帳の移行用。dry-run既定）。設計: docs/design/phase3-accounting.md §24。
//
// 方針:
//   - **会計上の事実（金額・数量・購入日・購入者）は変えない**。補足情報（商品URL・画像・分類・説明）だけを反映する。
//   - 確実に特定できたもの（identified）と暫定（provisional）を区別して記録する。判断できないもの（unset）は何も変えない。
//   - 画像は出典のページと利用条件の扱いを記録し、SSRF対策つきの取得→既存の画像処理で保存する。取得できなくても登録は止めない。
//   - 物品・アセットは**二重に作らない**（申請ID単位のリンク・同じ品名の複数の購入は1つの物品に数量を足す）。既存の物品と名前が似ていれば、新規作成せずそこへ数量を足す。
//   - 現物の保管場所・貸出状況は確定しない（保管場所は空・説明に「未確認」と書く）。
package enrichapply

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/api/internal/expenseclass"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/mediaingest"
	"github.com/nu-digital/nu_app/services/api/internal/safefetch"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// Entry は調査結果の1品目（台帳の品名ごと）。
type Entry struct {
	Title            string `json:"title"`
	Status           string `json:"status"` // identified | provisional | unset
	OfficialName     string `json:"officialName"`
	Maker            string `json:"maker"`
	Description      string `json:"description"`
	ProductURL       string `json:"productUrl"`
	ImageURL         string `json:"imageUrl"`
	ImagePageURL     string `json:"imagePageUrl"`
	ImageLicenseNote string `json:"imageLicenseNote"`
	Classification   string `json:"classification"` // inventory | digital_asset | expense_only
	InventoryCat     string `json:"inventoryCategory"`
	AssetKind        string `json:"assetKind"`
	LicenseType      string `json:"licenseType"`
	Notes            string `json:"notes"`
}

// Fetcher は商品画像の取得（safefetch.Fetcher が満たす。試験では偽物）。
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string, allowed ...string) (safefetch.Result, error)
}

// Options は実行の設定。
type Options struct {
	AsLoginID string      // 記録に残す有効なAdmin/Ownerのログインid
	ActorID   pgtype.UUID // AsLoginIDの代わりに、操作した管理者のユーザーIDを直接渡す（管理画面から実行するとき）
	Apply     bool        // falseならdry-run（最後までやって巻き戻す）
}

// Report は結果。
type Report struct {
	Applied                                                          bool
	Entries, Skipped, NoMatch                                        int
	RequestsUpdated, InventoryCreated, InventoryAdded, AssetsCreated int
	ImagesStored, ImagesFailed                                       int
	Problems, Notes                                                  []string
}

// Run は調査結果を反映する。画像の取得はトランザクションの外で先に行う（DBのロックを長く持たない）。
func Run(ctx context.Context, pool *pgxpool.Pool, ms *media.Store, f Fetcher, entries []Entry, o Options) (Report, error) {
	rep := Report{}
	// 1. 画像を先に取得して検査する（ファイルとして保存するのは、DBの書き込みと同じトランザクション内。失敗したらファイルを消す）
	type img struct {
		data []byte
		err  error
	}
	imgs := map[string]img{}
	for _, e := range entries {
		if e.Status == "unset" || e.ImageURL == "" {
			continue
		}
		r, err := f.Fetch(ctx, e.ImageURL, "image/jpeg", "image/png", "image/webp", "image/gif")
		if err != nil {
			imgs[e.Title] = img{err: err}
			continue
		}
		imgs[e.Title] = img{data: r.Body}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)
	var actor pgtype.UUID
	if o.ActorID.Valid {
		actor = o.ActorID
	} else if err := tx.QueryRow(ctx, `SELECT u.id FROM users u JOIN user_roles r ON r.user_id = u.id AND r.role IN ('admin','owner') WHERE u.login_id = $1 AND u.status = 'active' LIMIT 1`, o.AsLoginID).Scan(&actor); err != nil {
		return rep, errors.New("--as は有効なAdmin/Ownerのログインidを指定してください")
	}
	var stored []string // ロールバックしたとき、保存した画像のファイルを消す
	cleanup := func() {
		for _, k := range stored {
			_ = ms.Remove(k)
		}
	}
	commit := false
	defer func() {
		if !commit {
			cleanup()
		}
	}()
	existing, _ := q.ListActiveInventoryNames(ctx)
	for _, e := range entries {
		rep.Entries++
		// unset（商品を特定できない）は、商品情報・画像は反映しない。ただし分類（物品管理／アセット）が決まっているものは、台帳の品名のまま登録する（補完の状態は空のまま）
		if e.Status != "identified" && e.Status != "provisional" && e.Classification != expenseclass.Inventory && e.Classification != expenseclass.DigitalAsset {
			rep.Skipped++
			continue
		}
		known := e.Status == "identified" || e.Status == "provisional"
		if !known {
			e.OfficialName, e.Maker, e.ProductURL, e.ImageURL, e.ImagePageURL, e.ImageLicenseNote = "", "", "", "", "", ""
		}
		reqs, err := q.ListLegacyRequestsByTitle(ctx, e.Title)
		if err != nil {
			return rep, err
		}
		if len(reqs) == 0 {
			rep.NoMatch++
			rep.Notes = append(rep.Notes, "台帳に該当する取り込み済みの申請がありません: "+trunc(e.Title, 40))
			continue
		}
		// 画像（この品名の分は1回だけ保存して、同じ品名の申請で共有する）
		var mediaID pgtype.UUID
		imgNote := ""
		if im, ok := imgs[e.Title]; ok {
			if im.err != nil {
				rep.ImagesFailed++
				rep.Notes = append(rep.Notes, fmt.Sprintf("画像を取得できませんでした（%s）: %s", im.err.Error(), trunc(e.Title, 30)))
			} else if a, err := mediaingest.Ingest(ctx, q, ms, im.data, media.Inventory, actor); err != nil {
				rep.ImagesFailed++
				rep.Notes = append(rep.Notes, "画像を処理できませんでした（形式・構造の検査）: "+trunc(e.Title, 30))
			} else {
				mediaID = a.ID
				stored = append(stored, a.StorageKey)
				rep.ImagesStored++
			}
		}
		src := e.ImagePageURL
		if src == "" {
			src = e.ImageURL
		}
		imgNote = trunc(strings.TrimSpace(e.ImageLicenseNote), 500)
		name := strings.TrimSpace(e.OfficialName)
		if name == "" {
			name = e.Title
		}
		var itemID pgtype.UUID
		for i, rq := range reqs {
			cls := pgtype.Text{String: e.Classification, Valid: e.Classification != ""}
			if rq.Classification.Valid {
				cls = rq.Classification // 管理者が既に決めた分類は変えない
			}
			url := rq.Url
			if url == "" {
				url = e.ProductURL
			}
			if _, err := q.SetRequestEnrichment(ctx, store.SetRequestEnrichmentParams{ID: rq.ID, Url: trunc(url, 2000), EnrichmentStatus: pgtype.Text{String: e.Status, Valid: known}, Classification: cls}); err != nil {
				return rep, err
			}
			if mediaID.Valid && !rq.ImageMediaID.Valid {
				if _, err := q.SetRequestImage(ctx, store.SetRequestImageParams{ID: rq.ID, ImageMediaID: mediaID, ImageSourceUrl: pgtype.Text{String: trunc(src, 2000), Valid: true}, ImageNote: pgtype.Text{String: imgNote, Valid: true}}); err != nil {
					return rep, err
				}
			}
			rep.RequestsUpdated++
			_ = i
			switch e.Classification {
			case expenseclass.Inventory:
				if _, lerr := q.GetInventoryLink(ctx, rq.ID); lerr == nil {
					continue // 登録済み（二重に作らない）
				}
				kind := "added"
				if !itemID.Valid {
					// 既存の物品に似た名前があれば、新規作成せずそこへ数量を足す
					for _, ex := range existing {
						if expenseclass.Similar(name, ex.Name) || expenseclass.Similar(e.Title, ex.Name) {
							itemID = ex.ID
							break
						}
					}
				}
				if !itemID.Valid {
					cat, err := q.ListInventoryCategoriesByName(ctx, firstNonEmpty(e.InventoryCat, "機材"))
					if err != nil {
						cat, err = q.ListInventoryCategoriesByName(ctx, "その他")
						if err != nil {
							return rep, errors.New("物品のカテゴリ（機材・書籍・その他）がありません")
						}
					}
					desc := trunc(strings.TrimSpace(e.Description), 600)
					if e.ProductURL != "" {
						desc += "\n商品ページ: " + e.ProductURL
					}
					desc = trunc(desc+"\n（会計台帳から移行。保管場所・貸出状況は未確認）", 1000)
					it, err := q.CreateInventoryItem(ctx, store.CreateInventoryItemParams{Name: trunc(name, 100), Description: desc, Category: cat.Name, CategoryID: cat.ID, Location: "", Mode: "quantity", TotalQuantity: 0})
					if err != nil {
						return rep, err
					}
					itemID, kind = it.ID, "created"
					if mediaID.Valid {
						if err := q.InsertOwnerMediaReference(ctx, store.InsertOwnerMediaReferenceParams{MediaID: mediaID, OwnerType: "inventory_item", OwnerID: it.ID, Purpose: "photo"}); err != nil {
							return rep, err
						}
						if err := q.InsertItemImage(ctx, store.InsertItemImageParams{ItemID: it.ID, MediaID: mediaID, SortOrder: 0}); err != nil {
							return rep, err
						}
						if err := q.SetItemPhoto(ctx, store.SetItemPhotoParams{ID: it.ID, CoverMediaID: mediaID}); err != nil {
							return rep, err
						}
					}
				}
				cur, err := q.GetInventoryItemForUpdate(ctx, itemID)
				if err != nil {
					return rep, err
				}
				if cur.Mode != "quantity" {
					rep.Problems = append(rep.Problems, "個体管理の物品へは数量を足せません: "+trunc(name, 40))
					itemID = pgtype.UUID{}
					continue
				}
				total := cur.TotalQuantity + rq.Quantity
				if total > 10000 {
					return rep, errors.New("総数が上限を超えます: " + trunc(name, 40))
				}
				if err := q.InsertInventoryAdjustment(ctx, store.InsertInventoryAdjustmentParams{ItemID: itemID, ActorUserID: actor, BeforeQuantity: cur.TotalQuantity, AfterQuantity: total, Reason: "購入申請 " + fmt.Sprintf("E-%05d", rq.Seq) + "（台帳の移行）による追加"}); err != nil {
					return rep, err
				}
				if _, err := q.UpdateInventoryItem(ctx, store.UpdateInventoryItemParams{ID: itemID, Name: cur.Name, Description: cur.Description, Category: cur.Category, CategoryID: cur.CategoryID, Location: cur.Location,
					TotalQuantity: total, ArchivedAt: cur.ArchivedAt, Mode: cur.Mode}); err != nil {
					return rep, err
				}
				if err := q.InsertInventoryLink(ctx, store.InsertInventoryLinkParams{RequestID: rq.ID, ItemID: itemID, Kind: kind, Quantity: rq.Quantity, RegisteredBy: actor}); err != nil {
					return rep, err
				}
				if kind == "created" {
					rep.InventoryCreated++
				} else {
					rep.InventoryAdded++
				}
			case expenseclass.DigitalAsset:
				if _, aerr := q.GetDigitalAssetByRequest(ctx, rq.ID); aerr == nil {
					continue
				}
				kind := firstNonEmpty(e.AssetKind, "asset")
				lic := firstNonEmpty(e.LicenseType, "unknown")
				price := rq.PlannedTotalYen
				if rq.ActualTotalYen.Valid {
					price = rq.ActualTotalYen.Int64
				}
				note := trunc(strings.TrimSpace(e.Description), 600)
				note = trunc(note+"\n（会計台帳から移行。ライセンス形態・契約期限は未確認のものがあります）", 1000)
				as, err := q.CreateDigitalAsset(ctx, store.CreateDigitalAssetParams{Name: trunc(name, 200), Kind: kind, Vendor: trunc(firstNonEmpty(e.Maker, rq.Vendor), 200), Url: trunc(e.ProductURL, 2000), LicenseType: lic,
					PurchasedOn: rq.PurchasedOn, PriceYen: pgtype.Int8{Int64: price, Valid: true}, PurchasedBy: rq.RequesterID, RequestID: pgtype.UUID{Bytes: rq.ID.Bytes, Valid: true}, Note: note, CreatedBy: actor})
				if err != nil {
					rep.Problems = append(rep.Problems, "デジタルアセットを登録できませんでした（種類・ライセンス形態の値）: "+trunc(name, 40))
					continue
				}
				if err := q.SetAssetImage(ctx, store.SetAssetImageParams{ID: as.ID, ImageMediaID: mediaID, ImageSourceUrl: pgtype.Text{String: trunc(src, 2000), Valid: mediaID.Valid}, ImageNote: pgtype.Text{String: imgNote, Valid: mediaID.Valid}, EnrichmentStatus: pgtype.Text{String: e.Status, Valid: known}}); err != nil {
					return rep, err
				}
				rep.AssetsCreated++
			}
		}
		// 履歴（会計の記録として、補完したことを残す。内容は要点だけ）
		for _, rq := range reqs {
			note := "分類・登録（台帳の品名のまま。商品は特定できていません）"
			if known {
				note = fmt.Sprintf("商品情報を補完（%s）。出典: %s", map[string]string{"identified": "確認済み", "provisional": "暫定"}[e.Status], e.ProductURL)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO expense_history (request_id, actor_id, action, from_status, to_status, note) VALUES ($1,$2,'enrich',$3,$3,$4)`, rq.ID, actor, rq.Status, trunc(note, 1000)); err != nil {
				return rep, err
			}
		}
	}
	if len(rep.Problems) > 0 && !o.Apply {
		return rep, nil
	}
	if !o.Apply {
		return rep, nil // dry-run: 巻き戻す（保存した画像のファイルも消す）
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	commit = true
	rep.Applied = true
	return rep, nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

var _ = pgx.ErrNoRows
