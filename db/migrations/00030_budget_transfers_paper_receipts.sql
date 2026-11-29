-- +goose Up
-- 会計: 大学の費目名への統一・予算振替・紙の領収書。docs/design/phase3-accounting.md §21・§22。前進のみ。

-- 費目名を大学の区分にそろえる（2026年度の予算: 物品費・印刷費・交通費・通信運搬費）。既存の申請・予算枠は同じIDのまま名前だけ変わる。
UPDATE expense_categories SET name = '物品費' WHERE name = '物品' AND NOT EXISTS (SELECT 1 FROM expense_categories WHERE name = '物品費');
UPDATE expense_categories SET name = '印刷費' WHERE name = '印刷' AND NOT EXISTS (SELECT 1 FROM expense_categories WHERE name = '印刷費');
UPDATE expense_categories SET name = '通信運搬費' WHERE name = '通信費' AND NOT EXISTS (SELECT 1 FROM expense_categories WHERE name = '通信運搬費');
-- 大学の費目に無い初期カテゴリは、**使われていなければ**消す（使われていれば残す。デジタルアセットの費目の扱いは運用責任者に確認中）
DELETE FROM expense_categories c WHERE c.name IN ('アセット・ソフトウェア', 'その他')
  AND NOT EXISTS (SELECT 1 FROM expense_requests r WHERE r.category_id = c.id) AND NOT EXISTS (SELECT 1 FROM budget_allocations a WHERE a.category_id = c.id);

-- 予算振替: 年度ごとの振替の上限（％。既定30）。基準・数え方の解釈は暫定（運用責任者に確認中）
ALTER TABLE fiscal_years ADD COLUMN transfer_limit_pct integer NOT NULL DEFAULT 30;
ALTER TABLE fiscal_years ADD CONSTRAINT fiscal_years_transfer_limit_valid CHECK (transfer_limit_pct BETWEEN 0 AND 100);
-- 当初予算（振替の基準）。amount_yen は振替を反映した現在の予算枠
ALTER TABLE budget_allocations ADD COLUMN initial_yen bigint;
UPDATE budget_allocations SET initial_yen = amount_yen;
ALTER TABLE budget_allocations ALTER COLUMN initial_yen SET NOT NULL;
ALTER TABLE budget_allocations ADD CONSTRAINT budget_allocations_initial_valid CHECK (initial_yen >= 0);

CREATE TABLE budget_transfers (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    fiscal_year_id       uuid NOT NULL REFERENCES fiscal_years (id),
    from_category_id     uuid NOT NULL REFERENCES expense_categories (id),
    to_category_id       uuid NOT NULL REFERENCES expense_categories (id),
    amount_yen           bigint NOT NULL,
    reason               text NOT NULL,
    over_limit_confirmed boolean NOT NULL DEFAULT false,   -- 上限（％）を超えるが、制度上問題ないと管理者が確認して実施した
    created_by           uuid NOT NULL REFERENCES users (id),
    created_at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT budget_transfers_amount_valid CHECK (amount_yen > 0 AND amount_yen <= 1000000000),
    CONSTRAINT budget_transfers_distinct CHECK (from_category_id <> to_category_id),
    CONSTRAINT budget_transfers_reason_valid CHECK (btrim(reason) <> '' AND char_length(reason) <= 500)
);
CREATE INDEX budget_transfers_year_idx ON budget_transfers (fiscal_year_id, created_at DESC);
CREATE TRIGGER budget_transfers_append_only BEFORE UPDATE OR DELETE ON budget_transfers FOR EACH ROW EXECUTE FUNCTION expense_forbid_change();

-- 紙の領収書: promised＝申請者が「紙で提出する」と申告 / received＝管理者が原本を受領。領収書が未提出（電子で保存・紙の受領のどちらも無い）のまま精算にはできない（状態遷移が確認済みを要求する）
ALTER TABLE expense_requests ADD COLUMN paper_receipt text;
ALTER TABLE expense_requests ADD COLUMN paper_received_by uuid REFERENCES users (id);
ALTER TABLE expense_requests ADD COLUMN paper_received_at timestamptz;
ALTER TABLE expense_requests ADD CONSTRAINT expense_requests_paper_valid CHECK (paper_receipt IS NULL OR paper_receipt IN ('promised', 'received'));
ALTER TABLE expense_requests ADD CONSTRAINT expense_requests_paper_received_consistent CHECK ((paper_receipt = 'received') = (paper_received_at IS NOT NULL));

-- +goose Down
ALTER TABLE expense_requests DROP CONSTRAINT expense_requests_paper_received_consistent;
ALTER TABLE expense_requests DROP CONSTRAINT expense_requests_paper_valid;
ALTER TABLE expense_requests DROP COLUMN paper_received_at;
ALTER TABLE expense_requests DROP COLUMN paper_received_by;
ALTER TABLE expense_requests DROP COLUMN paper_receipt;
DROP TRIGGER budget_transfers_append_only ON budget_transfers;
DROP TABLE budget_transfers;
ALTER TABLE budget_allocations DROP CONSTRAINT budget_allocations_initial_valid;
ALTER TABLE budget_allocations DROP COLUMN initial_yen;
ALTER TABLE fiscal_years DROP CONSTRAINT fiscal_years_transfer_limit_valid;
ALTER TABLE fiscal_years DROP COLUMN transfer_limit_pct;
UPDATE expense_categories SET name = '物品' WHERE name = '物品費';
UPDATE expense_categories SET name = '印刷' WHERE name = '印刷費';
UPDATE expense_categories SET name = '通信費' WHERE name = '通信運搬費';
