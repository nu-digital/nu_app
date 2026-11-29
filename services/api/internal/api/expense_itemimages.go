package api

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nu-digital/nu_app/services/api/internal/assist"
	"github.com/nu-digital/nu_app/services/api/internal/media"
	"github.com/nu-digital/nu_app/services/api/internal/mediaingest"
	"github.com/nu-digital/nu_app/services/api/internal/store"
)

// 画像補完ジョブ（kind=item_images）の1回あたりの上限（費用と時間の対策。残りは次回に続きから行う）。
const itemImagesPerRun = 25

// imageFinder は画像を探すAI。Assist が ImageFinder を満たすときだけ使える（偽物の差し替えも同じ）。
func (s *server) imageFinder() assist.ImageFinder {
	if f, ok := s.Assist.(assist.ImageFinder); ok {
		return f
	}
	return nil
}

// runItemImages は、**画像の無い**物品・デジタルアセットだけに、Web検索で見つけた商品画像を保存する。
//   - メンバーが登録した写真・既に画像のあるものには触れない（対象の選定と、書き込み時の再確認の両方）。
//   - 予算は申請のAI補助と同じ（ぬるとの合算が90%・補助の月額上限）。足りなくなったら止まる（途中までの成果は残る）。
//   - 画像は safefetch（SSRF対策）で取得し、mediaingest（形式・構造の検査と再エンコード）を通す。出典URLと利用条件のメモを記録する。暫定の画像で、後から差し替えられる。
//   - dry_run は対象の一覧だけ作り、AIを呼ばない（費用なし）。
func (s *server) runItemImages(ctx context.Context, dry bool, actor pgtype.UUID) (map[string]any, string) {
	q := store.New(s.Pool)
	items, err := q.ListItemsWithoutImage(ctx)
	if err != nil {
		return map[string]any{"error": "物品を読めません"}, "failed"
	}
	assets, err := q.ListAssetsWithoutImage(ctx)
	if err != nil {
		return map[string]any{"error": "アセットを読めません"}, "failed"
	}
	rep := map[string]any{"itemsWithoutImage": len(items), "assetsWithoutImage": len(assets), "perRun": itemImagesPerRun}
	if dry {
		names := []string{}
		for _, it := range items {
			names = append(names, it.Name)
		}
		for _, a := range assets {
			names = append(names, a.Name)
		}
		if len(names) > 60 {
			names = names[:60]
		}
		rep["targets"] = names
		rep["applied"] = false
		return rep, "done"
	}
	f := s.imageFinder()
	if f == nil || s.Media == nil {
		rep["error"] = "AI補助（APIキー）または画像の保存先が設定されていません"
		return rep, "held"
	}
	stored, notFound, failed, calls := 0, 0, 0, 0
	stopped := ""
	notes := []string{}
	type target struct {
		id       pgtype.UUID
		name, hn string
		asset    bool
	}
	var ts []target
	for _, it := range items {
		ts = append(ts, target{id: it.ID, name: it.Name})
	}
	for _, a := range assets {
		ts = append(ts, target{id: a.ID, name: a.Name, hn: a.Vendor, asset: true})
	}
	for _, t := range ts {
		if calls >= itemImagesPerRun {
			stopped = "1回の上限に達しました（続きは次回）"
			break
		}
		ok, err := s.assistBudgetOK(ctx)
		if err != nil || !ok {
			stopped = "AIの月額予算の上限に近いため停止しました（ぬるのために残します）"
			break
		}
		calls++
		cand, usage, model, ferr := f.FindProductImage(ctx, t.name, t.hn)
		if usage.InputTokens+usage.OutputTokens+usage.WebSearches > 0 {
			s.recordItemImageUsage(ctx, model, usage)
		}
		if ferr != nil {
			if errors.Is(ferr, assist.ErrCreditExhausted) || errors.Is(ferr, assist.ErrDisabled) {
				stopped = ferr.Error()
				break
			}
			failed++
			continue
		}
		if cand.ImageURL == "" {
			notFound++
			continue
		}
		res, err := s.fetcher().Fetch(ctx, cand.ImageURL, "image/jpeg", "image/png", "image/webp", "image/gif")
		if err != nil {
			failed++
			notes = append(notes, "画像を取得できませんでした: "+trunc(t.name, 30))
			continue
		}
		if err := s.storeFoundImage(ctx, res.Body, t.id, t.asset, cand, actor); err != nil {
			failed++
			notes = append(notes, "画像を保存できませんでした: "+trunc(t.name, 30))
			continue
		}
		stored++
	}
	rep["applied"] = true
	rep["stored"], rep["notFound"], rep["failed"], rep["aiCalls"], rep["notes"] = stored, notFound, failed, calls, notes
	if stopped != "" {
		rep["stopped"] = stopped
	}
	return rep, "done"
}

// recordItemImageUsage はAIの使用量を、ぬるとの合算の台帳（agent.api_usage。purpose='expense_assist'）へ記録する。本文は保存しない。
func (s *server) recordItemImageUsage(ctx context.Context, model string, u assist.Usage) {
	model = trunc(model, 64)
	if model == "" {
		model = "unknown"
	}
	_, _ = s.Pool.Exec(ctx, `INSERT INTO agent.api_usage (model, purpose, input_tokens, output_tokens, cost_micro_usd) VALUES ($1, 'expense_assist', $2, $3, $4)`,
		model, u.InputTokens, u.OutputTokens, assist.CostMicroUSD(model, u))
}

// storeFoundImage は、検査済みの画像を1つのトランザクションで保存・関連付けする。書き込み時にもう一度「画像が無い」ことを確認し、メンバーの写真を上書きしない。
func (s *server) storeFoundImage(ctx context.Context, data []byte, id pgtype.UUID, asset bool, c assist.ImageCandidate, actor pgtype.UUID) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)
	a, err := mediaingest.Ingest(ctx, q, s.Media, data, media.Inventory, actor)
	if err != nil {
		return err
	}
	cleanup := func() { _ = s.Media.Remove(a.StorageKey) }
	src := c.PageURL
	if src == "" {
		src = c.ImageURL
	}
	note := trunc(strings.TrimSpace("Webで収集（暫定）。"+c.Note), 500)
	if asset {
		n, err := q.SetAssetImageIfEmpty(ctx, store.SetAssetImageIfEmptyParams{ID: id, ImageMediaID: a.ID, ImageSourceUrl: pgtype.Text{String: trunc(src, 2000), Valid: true}, ImageNote: pgtype.Text{String: note, Valid: true}})
		if err != nil || n == 0 {
			cleanup()
			if err == nil {
				err = errors.New("画像が既にある")
			}
			return err
		}
	} else {
		cur, err := q.GetInventoryItemForUpdate(ctx, id)
		if err != nil {
			cleanup()
			return err
		}
		imgs, err := q.ListItemImages(ctx, id)
		if err != nil || cur.CoverMediaID.Valid || len(imgs) > 0 {
			cleanup()
			if err == nil {
				err = errors.New("画像が既にある")
			}
			return err
		}
		if err := q.InsertOwnerMediaReference(ctx, store.InsertOwnerMediaReferenceParams{MediaID: a.ID, OwnerType: "inventory_item", OwnerID: id, Purpose: "photo"}); err != nil {
			cleanup()
			return err
		}
		if err := q.InsertItemImage(ctx, store.InsertItemImageParams{ItemID: id, MediaID: a.ID, SortOrder: 0}); err != nil {
			cleanup()
			return err
		}
		if err := q.SetItemPhoto(ctx, store.SetItemPhotoParams{ID: id, CoverMediaID: a.ID}); err != nil {
			cleanup()
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		cleanup()
		return err
	}
	return nil
}
