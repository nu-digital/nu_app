-- +goose Up
-- 会計: AI補助（申請の下書き）の使用量の記録（予算の上限・利用回数の制限の根拠）。本文・商品情報は保存しない。
CREATE TABLE expense_ai_usage (
    id             bigserial PRIMARY KEY,
    at             timestamptz NOT NULL DEFAULT now(),
    user_id        uuid NOT NULL REFERENCES users (id),
    request_id     uuid REFERENCES expense_requests (id),
    purpose        text NOT NULL DEFAULT 'expense_assist',   -- 用途別の上限を後から設定できるように用途を持つ
    model          text NOT NULL,
    input_tokens   integer NOT NULL CHECK (input_tokens >= 0),
    output_tokens  integer NOT NULL CHECK (output_tokens >= 0),
    cost_micro_usd bigint NOT NULL CHECK (cost_micro_usd >= 0)
);
CREATE INDEX expense_ai_usage_at_idx ON expense_ai_usage (at);
CREATE INDEX expense_ai_usage_user_idx ON expense_ai_usage (user_id, at);

-- +goose Down
DROP TABLE expense_ai_usage;
