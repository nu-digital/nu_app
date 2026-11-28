-- +goose Up
-- 会計P5: 領収書（原本はGoogle Driveに保存。VPSには恒久保存しない）。docs/design/phase3-accounting.md §11.4・§17。
-- 領収書は削除できない（差し替えは旧ファイルを superseded として残す）。補助金・会計報告の証憑を失わないため。
CREATE TABLE expense_receipts (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    request_id    uuid NOT NULL REFERENCES expense_requests (id),
    seq           integer NOT NULL,                  -- 申請内の連番（1から）
    drive_file_id text NOT NULL,
    file_name     text NOT NULL,                     -- Drive上の名前（購入日_申請番号_連番.拡張子。氏名・商品名を含めない）
    original_name text NOT NULL DEFAULT '',          -- アップロード時のファイル名（表示用。制御文字を除き100文字まで）
    mime          text NOT NULL,
    size_bytes    bigint NOT NULL,
    sha256        text NOT NULL,                     -- 原本のハッシュ（同じ領収書の二重提出の検出・改ざん確認）
    uploaded_by   uuid NOT NULL REFERENCES users (id),
    uploaded_at   timestamptz NOT NULL DEFAULT now(),
    status        text NOT NULL DEFAULT 'submitted',
    decided_by    uuid REFERENCES users (id),
    decided_at    timestamptz,
    note          text NOT NULL DEFAULT '',
    CONSTRAINT expense_receipts_seq_unique UNIQUE (request_id, seq),
    CONSTRAINT expense_receipts_status_valid CHECK (status IN ('submitted', 'verified', 'rejected', 'superseded')),
    CONSTRAINT expense_receipts_mime_valid CHECK (mime IN ('application/pdf', 'image/jpeg', 'image/png', 'image/webp', 'image/heic')),
    CONSTRAINT expense_receipts_size_valid CHECK (size_bytes > 0 AND size_bytes <= 20971520),
    CONSTRAINT expense_receipts_sha_valid CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    CONSTRAINT expense_receipts_note_valid CHECK (char_length(note) <= 1000)
);
CREATE INDEX expense_receipts_request_idx ON expense_receipts (request_id, seq);
CREATE TRIGGER expense_receipts_no_delete BEFORE DELETE ON expense_receipts FOR EACH ROW EXECUTE FUNCTION expense_forbid_change();

ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning',
  'expense.receipt_submitted', 'expense.receipt_decided'));
INSERT INTO notification_settings (event_type) VALUES ('expense.receipt_submitted'), ('expense.receipt_decided');

-- +goose Down
DELETE FROM notification_outbox WHERE event_type IN ('expense.receipt_submitted', 'expense.receipt_decided');
DELETE FROM notification_settings WHERE event_type IN ('expense.receipt_submitted', 'expense.receipt_decided');
ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning'));
DROP TRIGGER expense_receipts_no_delete ON expense_receipts;
DROP TABLE expense_receipts;
