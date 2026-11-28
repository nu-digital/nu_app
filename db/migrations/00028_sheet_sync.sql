-- +goose Up
-- 会計P4: Google Sheets（既存の会計台帳）への片方向の同期。docs/design/phase3-accounting.md §19。
-- 正本はnu_appのDB。シートへは「承認以降の申請」だけを、申請IDの列で行を特定して反映する。手編集と食い違えば上書きせず競合として止める。

-- 申請ごとに1件のジョブ（最新の状態に合体する）。状態: pending(待ち)・done(反映済み)・conflict(手編集との競合。人が確認)・dead(再試行の上限)
CREATE TABLE sheet_sync_jobs (
    request_id      uuid PRIMARY KEY REFERENCES expense_requests (id),
    version         integer NOT NULL,                 -- 反映したい申請の版
    status          text NOT NULL DEFAULT 'pending',
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sheet_sync_jobs_status_valid CHECK (status IN ('pending', 'done', 'conflict', 'dead')),
    CONSTRAINT sheet_sync_jobs_error_valid CHECK (last_error IS NULL OR char_length(last_error) <= 500)
);
CREATE INDEX sheet_sync_jobs_due_idx ON sheet_sync_jobs (next_attempt_at) WHERE status = 'pending';

-- シートに書いた行の記録（行番号は保存しない: 行の移動・並べ替えに対応するため、毎回申請IDの列で探す）。row_hashは最後に書いた内容のハッシュ（手編集の検出用）
CREATE TABLE sheet_rows (
    request_id     uuid PRIMARY KEY REFERENCES expense_requests (id),
    spreadsheet_id text NOT NULL,
    row_hash       text NOT NULL,
    synced_version integer NOT NULL,
    synced_at      timestamptz NOT NULL DEFAULT now()
);

-- 同期の履歴（追記のみ。内容（金額・件名）は入れない）
CREATE TABLE sheet_sync_log (
    id         bigserial PRIMARY KEY,
    at         timestamptz NOT NULL DEFAULT now(),
    request_id uuid REFERENCES expense_requests (id),
    mode       text NOT NULL,
    action     text NOT NULL,     -- append / update / skip / conflict / error / adopt
    detail     text NOT NULL DEFAULT '',
    CONSTRAINT sheet_sync_log_detail_valid CHECK (char_length(detail) <= 500)
);
CREATE INDEX sheet_sync_log_at_idx ON sheet_sync_log (at DESC);
CREATE TRIGGER sheet_sync_log_append_only BEFORE UPDATE OR DELETE ON sheet_sync_log FOR EACH ROW EXECUTE FUNCTION expense_forbid_change();

ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning',
  'expense.receipt_submitted', 'expense.receipt_decided', 'expense.sync_failed'));
INSERT INTO notification_settings (event_type) VALUES ('expense.sync_failed');

-- +goose Down
DELETE FROM notification_outbox WHERE event_type = 'expense.sync_failed';
DELETE FROM notification_settings WHERE event_type = 'expense.sync_failed';
ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning',
  'expense.receipt_submitted', 'expense.receipt_decided'));
DROP TRIGGER sheet_sync_log_append_only ON sheet_sync_log;
DROP TABLE sheet_sync_log;
DROP TABLE sheet_rows;
DROP TABLE sheet_sync_jobs;
