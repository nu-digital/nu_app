-- +goose Up
-- デジタルアセットの利用形態（ライセンス条件に応じて管理者が設定）と、購入者・管理担当者の編集履歴（#250）。前進のみ。
-- 既存のアセットはすべて 'unconfirmed'（未確認）で始まる。購入元だけで全員が使えると判断しない。**秘密（ライセンスキー・パスワード）は保存しない**。

-- usage_scope: unconfirmed＝未確認／org_shared＝団体内の対象メンバーで共有／seat_limited＝人数（シート）上限あり／named_members＝特定のメンバーのみ／project_only＝特定の作品・イベントに限定
ALTER TABLE digital_assets ADD COLUMN usage_scope text NOT NULL DEFAULT 'unconfirmed';
ALTER TABLE digital_assets ADD CONSTRAINT digital_assets_scope_valid CHECK (usage_scope IN ('unconfirmed', 'org_shared', 'seat_limited', 'named_members', 'project_only'));
ALTER TABLE digital_assets ADD COLUMN scope_project_id uuid REFERENCES projects (id);
ALTER TABLE digital_assets ADD CONSTRAINT digital_assets_scope_project CHECK ((usage_scope = 'project_only') = (scope_project_id IS NOT NULL));
-- 実際の購入者(purchased_by)とは別の「現在の管理担当者」。アカウント未紐付けの購入者名は legacy_buyer_name に残す
ALTER TABLE digital_assets ADD COLUMN manager_id uuid REFERENCES users (id);
ALTER TABLE digital_assets ADD COLUMN legacy_buyer_name text;
ALTER TABLE digital_assets ADD CONSTRAINT digital_assets_buyer_name_len CHECK (legacy_buyer_name IS NULL OR char_length(legacy_buyer_name) <= 100);

-- 購入申請にも、現在の管理担当者（申請の requester_id が実際の購入者）
ALTER TABLE expense_requests ADD COLUMN manager_id uuid REFERENCES users (id);

-- 購入者・管理担当者・ライセンス条件の変更履歴（追記のみ。会計記録に関わるため変更前後を残す）
CREATE TABLE asset_change_history (
    id         bigserial PRIMARY KEY,
    asset_id   uuid NOT NULL REFERENCES digital_assets (id),
    at         timestamptz NOT NULL DEFAULT now(),
    actor_id   uuid NOT NULL REFERENCES users (id),
    field      text NOT NULL,
    before     text NOT NULL DEFAULT '',
    after      text NOT NULL DEFAULT '',
    note       text NOT NULL DEFAULT '',
    CONSTRAINT asset_change_history_field_valid CHECK (field IN ('buyer', 'manager', 'usage_scope', 'scope_project', 'seats')),
    CONSTRAINT asset_change_history_note_len CHECK (char_length(note) <= 500)
);
CREATE INDEX asset_change_history_asset_idx ON asset_change_history (asset_id, id);
CREATE TRIGGER asset_change_history_append_only BEFORE UPDATE OR DELETE ON asset_change_history FOR EACH ROW EXECUTE FUNCTION expense_forbid_change();

-- +goose Down
DROP TABLE asset_change_history;
ALTER TABLE expense_requests DROP COLUMN manager_id;
ALTER TABLE digital_assets DROP COLUMN legacy_buyer_name;
ALTER TABLE digital_assets DROP COLUMN manager_id;
ALTER TABLE digital_assets DROP COLUMN scope_project_id;
ALTER TABLE digital_assets DROP COLUMN usage_scope;
