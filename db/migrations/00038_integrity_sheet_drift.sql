-- +goose Up
-- 台帳（Google Sheets）の手編集・行の欠落・申請IDの重複を、定期チェック（読み取りだけ）で検知する（#253）。前進のみ。
ALTER TABLE integrity_issues DROP CONSTRAINT integrity_issues_kind_valid;
ALTER TABLE integrity_issues ADD CONSTRAINT integrity_issues_kind_valid CHECK (kind IN ('receipt_missing_in_drive', 'verified_without_receipt', 'sync_stuck', 'receipt_pending_long', 'sheet_manual_edit', 'sheet_row_missing', 'sheet_row_duplicate'));

-- +goose Down
DELETE FROM integrity_issues WHERE kind IN ('sheet_manual_edit', 'sheet_row_missing', 'sheet_row_duplicate');
ALTER TABLE integrity_issues DROP CONSTRAINT integrity_issues_kind_valid;
ALTER TABLE integrity_issues ADD CONSTRAINT integrity_issues_kind_valid CHECK (kind IN ('receipt_missing_in_drive', 'verified_without_receipt', 'sync_stuck', 'receipt_pending_long'));
