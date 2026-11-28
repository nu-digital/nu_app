-- +goose Up
-- 会計の通知イベント（第3フェーズ P3）。送信先チャンネルは管理者が管理画面で設定する（未設定の間は送らずoutboxで待機）。
ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN (
  'inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published',
  'expense.requested', 'expense.approved', 'expense.declined', 'expense.purchased', 'expense.settled', 'expense.budget_warning'));
INSERT INTO notification_settings (event_type) VALUES
  ('expense.requested'), ('expense.approved'), ('expense.declined'), ('expense.purchased'), ('expense.settled'), ('expense.budget_warning');

-- +goose Down
DELETE FROM notification_outbox WHERE event_type LIKE 'expense.%';
DELETE FROM notification_settings WHERE event_type LIKE 'expense.%';
ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_valid;
ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_valid CHECK (event_type IN ('inventory.loan_created', 'inventory.loan_returned', 'inventory.correction_created', 'content.published'));
