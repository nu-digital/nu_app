-- +goose Up
-- ぬるの知識（第4フェーズP4。docs/design/nul-evolution.md §3-B・DECISIONS NUL-16）: 団体についての事実・決定・約束・用語・話題・推測。
-- 有効期間（valid_from〜valid_to）・出典（元の要約＝チャンネル×日）・置き換え（superseded_by）を持つ。消さずに失効させて、履歴を残す。
-- 出典の要約が消えたら（Discordでの削除・編集）知識も消す（コード側）。公開チャンネルの要約由来だけ（個人の事情は作らない）。
CREATE TABLE agent.knowledge (
    id                bigserial PRIMARY KEY,
    kind              text NOT NULL CHECK (kind IN ('fact', 'decision', 'commitment', 'term', 'topic', 'hypothesis')),
    subject           text NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 60),
    body              text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 300),
    confidence        smallint NOT NULL DEFAULT 2 CHECK (confidence BETWEEN 1 AND 3),
    valid_from        date NOT NULL,
    valid_to          date,
    superseded_by     bigint REFERENCES agent.knowledge (id) ON DELETE SET NULL,
    source_channel_id bigint NOT NULL,
    source_day        date NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_knowledge_active_idx ON agent.knowledge (valid_from DESC) WHERE valid_to IS NULL;
CREATE INDEX agent_knowledge_source_idx ON agent.knowledge (source_channel_id, source_day);
CREATE INDEX agent_knowledge_text_trgm_idx ON agent.knowledge USING gin ((subject || ' ' || body) agent.gin_trgm_ops);

GRANT SELECT, INSERT, UPDATE, DELETE ON agent.knowledge TO nu_agent;
GRANT USAGE, SELECT ON SEQUENCE agent.knowledge_id_seq TO nu_agent;

-- +goose Down
DROP TABLE agent.knowledge;
