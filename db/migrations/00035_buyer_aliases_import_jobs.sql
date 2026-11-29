-- +goose Up
-- 会計: 台帳の購入者名とメンバーの対応（別名）と、管理画面から実行する取り込みのジョブ。docs/design/phase3-accounting.md §27。前進のみ。

-- 台帳の購入者名 → メンバー。**アカウントが後から作られても、あとで一括で紐付けられる**（取り込み済みの購入履歴も、次の取り込みも、この対応を使う）。
-- 退団・卒業（アカウントの停止）しても対応は残り、購入履歴・未精算の金額は失われない。
CREATE TABLE buyer_aliases (
    name      text PRIMARY KEY,
    user_id   uuid NOT NULL REFERENCES users (id),
    linked_by uuid NOT NULL REFERENCES users (id),
    linked_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT buyer_aliases_name_valid CHECK (btrim(name) <> '' AND char_length(name) <= 100)
);

-- 取り込みのジョブ（台帳・商品情報・物品画像）。同時に実行できるのは1つ。結果（件数・金額・問題）を残す。購入者名・金額の明細は入れない
CREATE TABLE import_jobs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind        text NOT NULL,                -- ledger / enrichment / item_images
    mode        text NOT NULL,                -- dry_run / apply / auto（dry-runして、問題が無ければそのまま反映。重大な問題があれば保留）
    status      text NOT NULL DEFAULT 'running',   -- running / done / held（保留）/ failed
    input_hash  text NOT NULL,                -- 入力（CSV・設定）のハッシュ。applyは、同じ入力のdry-runが成功していることが条件
    report      jsonb NOT NULL DEFAULT '{}'::jsonb,
    started_by  uuid NOT NULL REFERENCES users (id),
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CONSTRAINT import_jobs_kind_valid CHECK (kind IN ('ledger', 'enrichment', 'item_images')),
    CONSTRAINT import_jobs_mode_valid CHECK (mode IN ('dry_run', 'apply', 'auto')),
    CONSTRAINT import_jobs_status_valid CHECK (status IN ('running', 'done', 'held', 'failed'))
);
CREATE UNIQUE INDEX import_jobs_one_running_idx ON import_jobs ((true)) WHERE status = 'running';
CREATE INDEX import_jobs_started_idx ON import_jobs (started_at DESC);

-- +goose Down
DROP TABLE import_jobs;
DROP TABLE buyer_aliases;
