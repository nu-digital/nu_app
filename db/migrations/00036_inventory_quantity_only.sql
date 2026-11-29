-- +goose Up
-- 物品管理を数量管理に統一する（#248）。個体管理（inventory_units）は新規に使わない。前進のみ。
-- 既存の個体管理の物品: 有効な個体数を総数にして mode='quantity' へ。個体の貸出（unit_id付き・数量1）は、
-- 追記専用の貸出履歴のまま残り、返却・貸出中の集計は数量として扱える（loans.quantity=1）。
-- inventory_units の行は削除しない（管理番号・シリアルの履歴の保全。読み取り専用で残す）。

-- 総数の変更を履歴に残す（0→個体数。実行者は最初に作られたユーザー=運用責任者。ユーザーがいなければ残さない）
INSERT INTO inventory_adjustments (item_id, actor_user_id, before_quantity, after_quantity, reason)
SELECT i.id, (SELECT id FROM users ORDER BY created_at, id LIMIT 1), 0, c.n, '個体管理から数量管理へ移行（個体数を総数にした）'
FROM inventory_items i
JOIN LATERAL (SELECT count(*)::int AS n FROM inventory_units u WHERE u.item_id = i.id AND u.state = 'active') c ON true
WHERE i.mode = 'individual' AND c.n > 0 AND EXISTS (SELECT 1 FROM users);

UPDATE inventory_items i
SET mode = 'quantity',
    total_quantity = (SELECT count(*)::int FROM inventory_units u WHERE u.item_id = i.id AND u.state = 'active'),
    updated_at = now()
WHERE i.mode = 'individual';

-- +goose Down
-- 前進のみ（個体管理へは戻さない。mode列と inventory_units は残してある）。
SELECT 1;
