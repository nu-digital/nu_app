-- +goose Up
-- 予算振替の上限の「基準・数え方」を設定で切り替えられるようにする（大学の解釈が確定するまでの暫定。docs/design/phase3-accounting.md §21）。
--   initial_outflow : 振替元が年度内に渡した合計 ≤ 当初予算の○％（既定）
--   current_outflow : 振替元が年度内に渡した合計 ≤ 現在の予算枠（振替後）の○％
--   per_transfer    : 1回の振替 ≤ 当初予算の○％（累計は見ない）
ALTER TABLE fiscal_years ADD COLUMN transfer_limit_basis text NOT NULL DEFAULT 'initial_outflow';
ALTER TABLE fiscal_years ADD CONSTRAINT fiscal_years_transfer_basis_valid CHECK (transfer_limit_basis IN ('initial_outflow', 'current_outflow', 'per_transfer'));

-- +goose Down
ALTER TABLE fiscal_years DROP CONSTRAINT fiscal_years_transfer_basis_valid;
ALTER TABLE fiscal_years DROP COLUMN transfer_limit_basis;
