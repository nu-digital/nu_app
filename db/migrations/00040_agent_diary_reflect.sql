-- +goose Up
-- ぬるの振り返り（第4フェーズP5）。毎週、自分の自発投稿への反応を集計して、改善案を日誌に書く（提案だけ。コード・権限・プロンプトは変えない）。
ALTER TABLE agent.diary DROP CONSTRAINT diary_kind_check;
ALTER TABLE agent.diary ADD CONSTRAINT diary_kind_check CHECK (kind IN ('dig', 'web', 'intro', 'reflect'));

-- +goose Down
DELETE FROM agent.diary WHERE kind = 'reflect';
ALTER TABLE agent.diary DROP CONSTRAINT diary_kind_check;
ALTER TABLE agent.diary ADD CONSTRAINT diary_kind_check CHECK (kind IN ('dig', 'web', 'intro'));
