-- +goose Up
-- 会計: 整合性の定期チェックの結果と、通知イベント（アセットの契約期限・整合性の問題）。docs/design/phase3-accounting.md §25。前進のみ。

-- 整合性の問題（開いている間は kind+ref で一意。解消したら resolved_at）。内容（金額・件名）は入れない
CREATE TABLE integrity_issues (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL,
    ref_id      text NOT NULL,        -- 対象の申請ID・領収書ID・ジョブIDなど
    detail      text NOT NULL DEFAULT '',
    first_seen  timestamptz NOT NULL DEFAULT now(),
    last_seen   timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    CONSTRAINT integrity_issues_kind_valid CHECK (kind IN ('receipt_missing_in_drive', 'verified_without_receipt', 'sync_stuck', 'receipt_pending_long')),
    CONSTRAINT integrity_issues_detail_valid CHECK (char_length(detail) <= 500)
);
CREATE UNIQUE INDEX integrity_issues_open_idx ON integrity_issues (kind, ref_id) WHERE resolved_at IS NULL;
CREATE TABLE integrity_runs (
    id            bigserial PRIMARY KEY,
    at            timestamptz NOT NULL DEFAULT now(),
    receipts_checked integer NOT NULL DEFAULT 0,
    drive_checked boolean NOT NULL DEFAULT false,
    new_issues    integer NOT NULL DEFAULT 0,
    open_issues   integer NOT NULL DEFAULT 0
);

ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning',
  'expense.receipt_submitted', 'expense.receipt_decided', 'expense.sync_failed', 'asset.expiring', 'expense.integrity'));
INSERT INTO notification_settings (event_type) VALUES ('asset.expiring'), ('expense.integrity');

-- +goose Down
DELETE FROM notification_outbox WHERE event_type IN ('asset.expiring', 'expense.integrity');
DELETE FROM notification_settings WHERE event_type IN ('asset.expiring', 'expense.integrity');
ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning',
  'expense.receipt_submitted', 'expense.receipt_decided', 'expense.sync_failed'));
DROP TABLE integrity_runs;
DROP TABLE integrity_issues;
