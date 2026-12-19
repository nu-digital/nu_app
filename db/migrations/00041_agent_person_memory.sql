-- +goose Up
-- ぬるの「人ごとの会話の記憶」。毎晩、公開チャンネルでのぬるとその人の会話を要約して、次に話すときの文脈にする。
-- 1人1行（更新して育てる）。個人情報の形は書かない（コードが検査）。`/nul forget_all` と発言の削除で消える。
CREATE TABLE agent.person_memory (
    user_id     bigint PRIMARY KEY,
    content     text NOT NULL,
    through_day date NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT person_memory_content_len CHECK (char_length(content) BETWEEN 1 AND 1200)
);
GRANT SELECT, INSERT, UPDATE, DELETE ON agent.person_memory TO nu_agent;

-- +goose Down
DROP TABLE agent.person_memory;
