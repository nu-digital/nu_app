-- +goose Up
-- 会計: 購入品の分類（物品管理／デジタルアセット／会計のみ）・物品管理への登録（重複防止）・デジタルアセット管理。docs/design/phase3-accounting.md §23。前進のみ。

-- 分類: inventory＝メンバーが借りられる備品（物品管理へ）／digital_asset＝Unity Asset・ソフトウェア・ライセンス等／expense_only＝印刷物・消耗品・交通費など（会計記録のみ）。NULL＝未分類
ALTER TABLE expense_requests ADD COLUMN classification text;
ALTER TABLE expense_requests ADD CONSTRAINT expense_requests_classification_valid CHECK (classification IS NULL OR classification IN ('inventory', 'digital_asset', 'expense_only'));
-- 承認時に決める「登録の準備」（物品名・カテゴリ・数量・保管場所・説明など。受領の確認後に、この内容で登録する）
ALTER TABLE expense_requests ADD COLUMN register_plan jsonb;

-- 購入申請と物品の対応（**1つの申請から物品が二重に作られない**: request_id が主キー）。added＝既存の物品へ数量を追加／created＝新しい物品
CREATE TABLE expense_inventory_links (
    request_id    uuid PRIMARY KEY REFERENCES expense_requests (id),
    item_id       uuid NOT NULL REFERENCES inventory_items (id),
    kind          text NOT NULL,
    quantity      integer NOT NULL,
    registered_by uuid NOT NULL REFERENCES users (id),
    registered_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT expense_inventory_links_kind_valid CHECK (kind IN ('created', 'added')),
    CONSTRAINT expense_inventory_links_qty_valid CHECK (quantity BETWEEN 1 AND 10000)
);
CREATE INDEX expense_inventory_links_item_idx ON expense_inventory_links (item_id);

-- デジタルアセット・ソフトウェア・ライセンス。**ライセンスキー・アカウントのパスワードなどの秘密は保存しない**（一般メンバーに見せる情報だけ）。アセットのファイル自体も保持しない（一覧と配布は別）
CREATE TABLE digital_assets (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text NOT NULL,
    kind          text NOT NULL,
    vendor        text NOT NULL DEFAULT '',
    url           text NOT NULL DEFAULT '',
    license_type  text NOT NULL,
    seats         integer,                       -- 利用可能人数（シート単位・団体ライセンスなど。NULL＝不明/制限なし）
    purchased_on  date,
    price_yen     bigint,
    expires_on    date,                          -- 契約期限・更新日（サブスクリプションなど）
    auto_renew    boolean,                       -- NULL＝不明
    purchased_by  uuid REFERENCES users (id),
    request_id    uuid UNIQUE REFERENCES expense_requests (id),   -- 関連する購入申請（1つの申請から二重に登録しない）
    note          text NOT NULL DEFAULT '',
    created_by    uuid NOT NULL REFERENCES users (id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT digital_assets_name_valid CHECK (btrim(name) <> '' AND char_length(name) <= 200),
    CONSTRAINT digital_assets_kind_valid CHECK (kind IN ('asset', 'software', 'subscription', 'other')),
    CONSTRAINT digital_assets_license_valid CHECK (license_type IN ('perpetual', 'subscription', 'personal', 'team', 'seat', 'unknown')),
    CONSTRAINT digital_assets_seats_valid CHECK (seats IS NULL OR seats BETWEEN 1 AND 10000),
    CONSTRAINT digital_assets_price_valid CHECK (price_yen IS NULL OR price_yen BETWEEN 0 AND 1000000000),
    CONSTRAINT digital_assets_text_valid CHECK (char_length(vendor) <= 200 AND char_length(url) <= 2000 AND char_length(note) <= 1000)
);
CREATE INDEX digital_assets_expires_idx ON digital_assets (expires_on) WHERE expires_on IS NOT NULL;

-- 誰が・どの制作（作品・イベント）で使っているか。団体で購入しても、すべてのメンバーが自由に使えるとは限らない（各サービスのライセンス条件を尊重）
CREATE TABLE digital_asset_users (
    asset_id   uuid NOT NULL REFERENCES digital_assets (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id),
    project_id uuid REFERENCES projects (id),
    added_by   uuid NOT NULL REFERENCES users (id),
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, user_id)
);

-- +goose Down
DROP TABLE digital_asset_users;
DROP TABLE digital_assets;
DROP TABLE expense_inventory_links;
ALTER TABLE expense_requests DROP COLUMN register_plan;
ALTER TABLE expense_requests DROP CONSTRAINT expense_requests_classification_valid;
ALTER TABLE expense_requests DROP COLUMN classification;
