-- 会計機能（支出申請）。docs/design/phase3-accounting.md。金額は整数円。

-- name: ListFiscalYears :many
SELECT * FROM fiscal_years ORDER BY starts_on DESC;

-- name: GetFiscalYear :one
SELECT * FROM fiscal_years WHERE id = $1;

-- name: FiscalYearForDate :one
SELECT * FROM fiscal_years WHERE starts_on <= $1 AND ends_on >= $1 ORDER BY starts_on DESC LIMIT 1;

-- name: CreateFiscalYear :one
INSERT INTO fiscal_years (label, starts_on, ends_on, budget_yen) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: UpdateFiscalYearBudget :one
UPDATE fiscal_years SET budget_yen = $2 WHERE id = $1 RETURNING *;

-- name: ListAllocations :many
SELECT a.fiscal_year_id, a.category_id, a.amount_yen, a.initial_yen, c.name AS category_name
FROM budget_allocations a JOIN expense_categories c ON c.id = a.category_id
WHERE a.fiscal_year_id = $1 ORDER BY c.sort_order, c.name;

-- 当初予算（initial_yen）を設定する。現在の予算枠（amount_yen）は、当初予算＋この年度のこのカテゴリの振替（受け取り−渡し）で再計算する。
-- name: UpsertAllocation :exec
INSERT INTO budget_allocations (fiscal_year_id, category_id, amount_yen, initial_yen)
VALUES ($1, $2, $3, $3)
ON CONFLICT (fiscal_year_id, category_id) DO UPDATE SET initial_yen = EXCLUDED.initial_yen,
  amount_yen = EXCLUDED.initial_yen + COALESCE((SELECT sum(CASE WHEN t.to_category_id = budget_allocations.category_id THEN t.amount_yen ELSE -t.amount_yen END)
    FROM budget_transfers t WHERE t.fiscal_year_id = budget_allocations.fiscal_year_id AND (t.to_category_id = budget_allocations.category_id OR t.from_category_id = budget_allocations.category_id)), 0);

-- name: DeleteAllocationsNotIn :exec
DELETE FROM budget_allocations WHERE fiscal_year_id = $1 AND NOT (category_id = ANY($2::uuid[]));

-- name: ListExpenseCategories :many
SELECT * FROM expense_categories ORDER BY sort_order, name;

-- name: ListExpenseRules :many
SELECT * FROM expense_rules ORDER BY created_at, name;

-- name: CreateExpenseRule :one
INSERT INTO expense_rules (name, description, kind, keywords) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: UpdateExpenseRule :one
UPDATE expense_rules SET name = $2, description = $3, keywords = $4, active = $5 WHERE id = $1 RETURNING *;

-- name: ListProjects :many
SELECT * FROM projects ORDER BY (status = 'done'), created_at DESC;

-- name: GetProject :one
SELECT * FROM projects WHERE id = $1;

-- name: CreateProject :one
INSERT INTO projects (name, kind, status, content_id, starts_on, ends_on, note, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: UpdateProject :one
UPDATE projects SET name = $2, kind = $3, status = $4, content_id = $5, starts_on = $6, ends_on = $7, note = $8
WHERE id = $1 RETURNING *;

-- name: CreateExpenseRequest :one
INSERT INTO expense_requests (fiscal_year_id, kind, requester_id, category_id, purpose_kind, project_id, title, vendor, url,
  quantity, unit_price_yen, shipping_yen, discount_yen, planned_total_yen, reason, receipt_confirmed)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING *;

-- name: GetExpenseRequest :one
SELECT * FROM expense_requests WHERE id = $1;

-- name: GetExpenseRequestForUpdate :one
SELECT * FROM expense_requests WHERE id = $1 FOR UPDATE;

-- name: UpdateExpenseRequestDraft :one
UPDATE expense_requests SET category_id = $2, purpose_kind = $3, project_id = $4, title = $5, vendor = $6, url = $7,
  quantity = $8, unit_price_yen = $9, shipping_yen = $10, discount_yen = $11, planned_total_yen = $12, reason = $13,
  receipt_confirmed = $14, version = version + 1, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: SetExpenseRequestStatus :one
UPDATE expense_requests SET status = $2, submitted_at = COALESCE($3, submitted_at), decided_at = COALESCE($4, decided_at),
  decided_by = COALESCE($5, decided_by), purchased_on = COALESCE($6, purchased_on), actual_total_yen = COALESCE($7, actual_total_yen),
  reapproval_needed = $8, settled_at = COALESCE($9, settled_at), version = version + 1, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: ListExpenseRequests :many
SELECT r.*, COALESCE(p.display_name, '') AS requester_name
FROM expense_requests r LEFT JOIN profiles p ON p.user_id = r.requester_id
WHERE r.fiscal_year_id = $1 AND ($2::uuid IS NULL OR r.requester_id = $2) AND ($3::text = '' OR r.status = $3)
ORDER BY r.created_at DESC LIMIT 500;

-- name: InsertExpenseHistory :exec
INSERT INTO expense_history (request_id, actor_id, action, from_status, to_status, diff, note) VALUES ($1,$2,$3,$4,$5,$6,$7);

-- name: ListExpenseHistory :many
SELECT h.*, COALESCE(p.display_name, '') AS actor_name FROM expense_history h LEFT JOIN profiles p ON p.user_id = h.actor_id
WHERE h.request_id = $1 ORDER BY h.id;

-- name: ExpenseSummaryItems :many
SELECT status, planned_total_yen, actual_total_yen, COALESCE(category_id::text, '')::text AS category, COALESCE(project_id::text, '')::text AS project
FROM expense_requests WHERE fiscal_year_id = $1;

-- name: ListReceipts :many
SELECT * FROM expense_receipts WHERE request_id = $1 ORDER BY seq;

-- name: GetReceipt :one
SELECT * FROM expense_receipts WHERE id = $1;

-- name: NextReceiptSeq :one
SELECT (COALESCE(max(seq), 0) + 1)::int FROM expense_receipts WHERE request_id = $1;

-- name: InsertReceipt :one
INSERT INTO expense_receipts (request_id, seq, drive_file_id, file_name, original_name, mime, size_bytes, sha256, uploaded_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING *;

-- name: SetReceiptStatus :exec
UPDATE expense_receipts SET status = $2, decided_by = $3, decided_at = now(), note = $4 WHERE id = $1;

-- name: SupersedeReceipt :execrows
UPDATE expense_receipts SET status = 'superseded', decided_by = $3, decided_at = now() WHERE id = $1 AND request_id = $2 AND status <> 'superseded';

-- name: ActiveReceiptWithHash :one
SELECT count(*) FROM expense_receipts WHERE request_id = $1 AND sha256 = $2 AND status IN ('submitted', 'verified');

-- name: SetRequestStatusSimple :one
UPDATE expense_requests SET status = $2, version = version + 1, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetClassification :one
UPDATE expense_requests SET classification = $2, register_plan = $3, version = version + 1, updated_at = now() WHERE id = $1 RETURNING *;

-- name: GetInventoryLink :one
SELECT * FROM expense_inventory_links WHERE request_id = $1;

-- name: InsertInventoryLink :exec
INSERT INTO expense_inventory_links (request_id, item_id, kind, quantity, registered_by) VALUES ($1,$2,$3,$4,$5);

-- name: ListActiveInventoryNames :many
SELECT id, name, category FROM inventory_items WHERE archived_at IS NULL;

-- name: ListDigitalAssets :many
-- 購入者・管理担当者は、購入申請に紐付いたアセットでは**申請を正**とする（取り込み・紐付けの変更が、アセットにも自動で反映される）。
SELECT a.*,
       (CASE WHEN a.request_id IS NOT NULL THEN rq.requester_id ELSE a.purchased_by END)::uuid AS eff_buyer,
       COALESCE((CASE WHEN a.request_id IS NOT NULL THEN rq.legacy_buyer_name ELSE a.legacy_buyer_name END), '')::text AS eff_legacy,
       (CASE WHEN a.request_id IS NOT NULL THEN rq.manager_id ELSE a.manager_id END)::uuid AS eff_manager,
       COALESCE(p.display_name, '') AS purchaser_name, p.avatar_media_id AS purchaser_avatar,
       COALESCE(mp.display_name, '') AS manager_name, mp.avatar_media_id AS manager_avatar,
       COALESCE(sp.name, '') AS scope_project_name,
       (SELECT count(*) FROM digital_asset_users u WHERE u.asset_id = a.id)::int AS user_count
FROM digital_assets a
LEFT JOIN expense_requests rq ON rq.id = a.request_id
LEFT JOIN profiles p ON p.user_id = (CASE WHEN a.request_id IS NOT NULL THEN rq.requester_id ELSE a.purchased_by END)
LEFT JOIN profiles mp ON mp.user_id = (CASE WHEN a.request_id IS NOT NULL THEN rq.manager_id ELSE a.manager_id END)
LEFT JOIN projects sp ON sp.id = a.scope_project_id ORDER BY a.name;

-- name: ListAllAssetUsers :many
SELECT u.asset_id, u.user_id, COALESCE(p.display_name, '') AS display_name, p.avatar_media_id, u.project_id, COALESCE(pr.name, '') AS project_name
FROM digital_asset_users u LEFT JOIN profiles p ON p.user_id = u.user_id LEFT JOIN projects pr ON pr.id = u.project_id ORDER BY u.asset_id, display_name;

-- name: SetAssetScope :one
UPDATE digital_assets SET usage_scope = $2, scope_project_id = $3, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetAssetBuyer :one
UPDATE digital_assets SET purchased_by = $2, legacy_buyer_name = $3, manager_id = $4, updated_at = now() WHERE id = $1 RETURNING *;

-- name: InsertAssetHistory :exec
INSERT INTO asset_change_history (asset_id, actor_id, field, before, after, note) VALUES ($1,$2,$3,$4,$5,$6);

-- name: ListAssetHistory :many
SELECT h.at, COALESCE(p.display_name, '') AS actor_name, h.field, h.before, h.after, h.note
FROM asset_change_history h LEFT JOIN profiles p ON p.user_id = h.actor_id WHERE h.asset_id = $1 ORDER BY h.id DESC;

-- name: ListActiveUserIDs :many
SELECT u.id FROM users u WHERE u.status = 'active' ORDER BY u.id;

-- name: SetRequestBuyer :one
UPDATE expense_requests SET requester_id = $2, legacy_buyer_name = $3, manager_id = $4, version = version + 1, updated_at = now() WHERE id = $1 RETURNING *;

-- name: LockRequestForBuyer :one
SELECT * FROM expense_requests WHERE id = $1 FOR UPDATE;

-- name: GetAssetByRequestForUpdate :one
SELECT * FROM digital_assets WHERE request_id = $1 FOR UPDATE;

-- name: GetDigitalAsset :one
SELECT * FROM digital_assets WHERE id = $1;

-- name: GetDigitalAssetByRequest :one
SELECT * FROM digital_assets WHERE request_id = $1;

-- name: CreateDigitalAsset :one
INSERT INTO digital_assets (name, kind, vendor, url, license_type, seats, purchased_on, price_yen, expires_on, auto_renew, purchased_by, request_id, note, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING *;

-- name: UpdateDigitalAsset :one
UPDATE digital_assets SET name = $2, kind = $3, vendor = $4, url = $5, license_type = $6, seats = $7, purchased_on = $8, price_yen = $9, expires_on = $10, auto_renew = $11, note = $12, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: ListAssetUsers :many
SELECT u.user_id, COALESCE(p.display_name, '') AS display_name, u.project_id, COALESCE(pr.name, '') AS project_name
FROM digital_asset_users u LEFT JOIN profiles p ON p.user_id = u.user_id LEFT JOIN projects pr ON pr.id = u.project_id WHERE u.asset_id = $1 ORDER BY display_name;

-- name: DeleteAssetUsers :exec
DELETE FROM digital_asset_users WHERE asset_id = $1;

-- name: InsertAssetUser :exec
INSERT INTO digital_asset_users (asset_id, user_id, project_id, added_by) VALUES ($1,$2,$3,$4);
-- name: LockFiscalYear :one
SELECT * FROM fiscal_years WHERE id = $1 FOR UPDATE;

-- name: LockAllocation :one
SELECT * FROM budget_allocations WHERE fiscal_year_id = $1 AND category_id = $2 FOR UPDATE;

-- name: AddToAllocation :exec
UPDATE budget_allocations SET amount_yen = amount_yen + $3 WHERE fiscal_year_id = $1 AND category_id = $2;

-- name: TransferredOutOf :one
SELECT COALESCE(sum(amount_yen), 0)::bigint FROM budget_transfers WHERE fiscal_year_id = $1 AND from_category_id = $2;

-- name: InsertBudgetTransfer :one
INSERT INTO budget_transfers (fiscal_year_id, from_category_id, to_category_id, amount_yen, reason, over_limit_confirmed, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING *;

-- name: ListBudgetTransfers :many
SELECT t.*, f.name AS from_name, c.name AS to_name, COALESCE(p.display_name, '') AS actor_name
FROM budget_transfers t JOIN expense_categories f ON f.id = t.from_category_id JOIN expense_categories c ON c.id = t.to_category_id
LEFT JOIN profiles p ON p.user_id = t.created_by WHERE t.fiscal_year_id = $1 ORDER BY t.created_at DESC LIMIT 100;

-- name: MonthlyExpenses :many
-- 購入済み以降（実額）の月別の合計。月は購入日（無ければ申請日）のJST。
SELECT to_char(COALESCE(purchased_on::timestamptz, created_at) AT TIME ZONE 'Asia/Tokyo', 'YYYY-MM') AS month,
       COALESCE(sum(COALESCE(actual_total_yen, planned_total_yen)), 0)::bigint AS amount_yen, count(*)::bigint AS n
FROM expense_requests WHERE fiscal_year_id = $1 AND status IN ('purchased','receipt_submitted','receipt_verified','settled')
GROUP BY 1 ORDER BY 1;

-- name: RecentExpenseRequests :many
SELECT r.id, r.seq, r.title, r.status, r.planned_total_yen, r.actual_total_yen, r.created_at, COALESCE(p.display_name, r.legacy_buyer_name, '') AS requester_name
FROM expense_requests r LEFT JOIN profiles p ON p.user_id = r.requester_id WHERE r.fiscal_year_id = $1 AND r.status <> 'draft' ORDER BY r.created_at DESC LIMIT 10;

-- name: DeclarePaperReceipt :one
UPDATE expense_requests SET paper_receipt = 'promised', version = version + 1, updated_at = now()
WHERE id = $1 AND status = 'purchased' AND paper_receipt IS NULL RETURNING *;

-- name: ReceivePaperReceipt :one
UPDATE expense_requests SET paper_receipt = 'received', paper_received_by = $2, paper_received_at = now(), status = 'receipt_submitted', version = version + 1, updated_at = now()
WHERE id = $1 AND status = 'purchased' RETURNING *;

-- name: RejectPaperReceipt :exec
UPDATE expense_requests SET paper_receipt = 'promised', paper_received_by = NULL, paper_received_at = NULL WHERE id = $1;

-- name: SetRequestImage :one
UPDATE expense_requests SET image_media_id = $2, image_source_url = $3, image_note = $4, version = version + 1, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetRequestEnrichment :one
UPDATE expense_requests SET url = $2, enrichment_status = $3, classification = $4, version = version + 1, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetAssetImage :exec
UPDATE digital_assets SET image_media_id = $2, image_source_url = $3, image_note = $4, enrichment_status = $5, updated_at = now() WHERE id = $1;

-- name: ListLegacyRequestsByTitle :many
SELECT * FROM expense_requests WHERE legacy_row_key IS NOT NULL AND title = $1 ORDER BY created_at, seq;

-- name: ListInventoryCategoriesByName :one
SELECT * FROM inventory_categories WHERE name = $1;

-- name: UpdateTransferPolicy :one
UPDATE fiscal_years SET transfer_limit_pct = $2, transfer_limit_basis = $3 WHERE id = $1 RETURNING *;

-- name: ListBuyerAliases :many
SELECT name, user_id FROM buyer_aliases;

-- name: UpsertBuyerAlias :exec
INSERT INTO buyer_aliases (name, user_id, linked_by) VALUES ($1, $2, $3)
ON CONFLICT (name) DO UPDATE SET user_id = EXCLUDED.user_id, linked_by = EXCLUDED.linked_by, linked_at = now();

-- name: DeleteBuyerAlias :exec
DELETE FROM buyer_aliases WHERE name = $1;

-- 台帳から取り込んだ購入履歴を、購入者名ごとにまとめる（未紐付け＝requester_idがNULL）。未精算の金額も含める
-- name: LegacyBuyerSummary :many
SELECT legacy_buyer_name AS name, (requester_id IS NULL)::boolean AS unlinked, count(*)::bigint AS n,
       COALESCE(sum(COALESCE(actual_total_yen, planned_total_yen)) FILTER (WHERE status IN ('purchased','receipt_submitted','receipt_verified','settled')), 0)::bigint AS purchased_yen,
       COALESCE(sum(COALESCE(actual_total_yen, planned_total_yen)) FILTER (WHERE status IN ('purchased','receipt_submitted','receipt_verified')), 0)::bigint AS unsettled_yen
FROM expense_requests WHERE legacy_row_key IS NOT NULL AND legacy_buyer_name IS NOT NULL AND legacy_buyer_name <> ''
GROUP BY legacy_buyer_name, (requester_id IS NULL) ORDER BY unsettled_yen DESC, legacy_buyer_name;

-- name: LinkLegacyBuyer :execrows
UPDATE expense_requests SET requester_id = $2, version = version + 1, updated_at = now() WHERE legacy_row_key IS NOT NULL AND legacy_buyer_name = $1 AND requester_id IS NULL;

-- name: UnlinkLegacyBuyer :execrows
UPDATE expense_requests SET requester_id = NULL, version = version + 1, updated_at = now() WHERE legacy_row_key IS NOT NULL AND legacy_buyer_name = $1 AND requester_id IS NOT NULL;

-- name: ListLegacyRequestIDsByBuyer :many
SELECT id FROM expense_requests WHERE legacy_row_key IS NOT NULL AND legacy_buyer_name = $1;

-- 購入者別の未精算（購入済み・領収書未確認・未精算）。紐付け済み・未紐付けの両方。購入者のアカウントが停止していても失われない
-- name: UnsettledByBuyer :many
SELECT COALESCE(r.requester_id::text, '')::text AS user_id, COALESCE(p.display_name, '')::text AS display_name, COALESCE(u.status, '')::text AS user_status,
       COALESCE(NULLIF(r.legacy_buyer_name, ''), '')::text AS legacy_name, count(*)::bigint AS n,
       COALESCE(sum(COALESCE(r.actual_total_yen, r.planned_total_yen)), 0)::bigint AS unsettled_yen
FROM expense_requests r LEFT JOIN users u ON u.id = r.requester_id LEFT JOIN profiles p ON p.user_id = r.requester_id
WHERE r.fiscal_year_id = $1 AND r.status IN ('purchased','receipt_submitted','receipt_verified')
GROUP BY r.requester_id, p.display_name, u.status, r.legacy_buyer_name ORDER BY unsettled_yen DESC;

-- name: CreateImportJob :one
INSERT INTO import_jobs (kind, mode, input_hash, started_by) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: FinishImportJob :exec
UPDATE import_jobs SET status = $2, report = $3, finished_at = now() WHERE id = $1;

-- name: GetImportJob :one
SELECT * FROM import_jobs WHERE id = $1;

-- name: ListImportJobs :many
SELECT * FROM import_jobs ORDER BY started_at DESC LIMIT 20;

-- name: HasCleanDryRun :one
SELECT EXISTS (SELECT 1 FROM import_jobs WHERE kind = $1 AND input_hash = $2 AND mode = 'dry_run' AND status = 'done' AND started_at > now() - interval '24 hours' AND COALESCE((report->>'problems')::int, 0) = 0);

-- name: ListItemsWithoutImage :many
-- 画像の無い有効な物品（メンバーが登録した写真・複数画像があるものは含めない）。
SELECT i.id, i.name FROM inventory_items i
WHERE i.archived_at IS NULL AND i.cover_media_id IS NULL AND NOT EXISTS (SELECT 1 FROM inventory_item_images x WHERE x.item_id = i.id)
ORDER BY i.name, i.id;

-- name: ListAssetsWithoutImage :many
SELECT a.id, a.name, a.vendor FROM digital_assets a WHERE a.image_media_id IS NULL ORDER BY a.name, a.id;

-- name: SetAssetImageIfEmpty :execrows
UPDATE digital_assets SET image_media_id = $2, image_source_url = $3, image_note = $4, updated_at = now() WHERE id = $1 AND image_media_id IS NULL;
