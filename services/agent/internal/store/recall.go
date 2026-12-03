package store

import (
	"context"
	"strings"

	"github.com/nu-digital/nu_app/services/agent/internal/recall"
)

// RecallSource は recall.Source を満たす。**公開チャンネルのBot以外のサーバー内の発言だけ**を返す（is_public・kind='guild'・NOT is_bot）。
type RecallSource struct{ S *Store }

func (r RecallSource) FindByTerm(ctx context.Context, term string, limit int) ([]recall.Msg, error) {
	term = strings.TrimSpace(term)
	if term == "" || len([]rune(term)) > MaxQueryRunes {
		return nil, nil
	}
	rows, err := r.S.pool.Query(ctx, `SELECT message_id, channel_id, thread_id, author_id, author_name, content, created_at FROM messages
	  WHERE kind = 'guild' AND is_public AND NOT is_bot AND content ILIKE $1 ORDER BY message_id DESC LIMIT $2`, likePattern(term), limit)
	if err != nil {
		return nil, err
	}
	return scanRecall(rows)
}

// Around はヒットの前後（同じチャンネル・同じスレッド。公開のBot以外の発言）。古い順で返す。
func (r RecallSource) Around(ctx context.Context, m recall.Msg, before, after int) ([]recall.Msg, error) {
	const cols = `message_id, channel_id, thread_id, author_id, author_name, content, created_at`
	const cond = `kind = 'guild' AND is_public AND NOT is_bot AND channel_id = $1 AND thread_id IS NOT DISTINCT FROM $2`
	rows, err := r.S.pool.Query(ctx, `SELECT `+cols+` FROM (SELECT `+cols+` FROM messages WHERE `+cond+` AND message_id < $3 ORDER BY message_id DESC LIMIT $4) b ORDER BY message_id`, m.ChannelID, m.ThreadID, m.ID, before)
	if err != nil {
		return nil, err
	}
	prev, err := scanRecall(rows)
	if err != nil {
		return nil, err
	}
	rows, err = r.S.pool.Query(ctx, `SELECT `+cols+` FROM messages WHERE `+cond+` AND message_id > $3 ORDER BY message_id LIMIT $4`, m.ChannelID, m.ThreadID, m.ID, after)
	if err != nil {
		return nil, err
	}
	next, err := scanRecall(rows)
	if err != nil {
		return nil, err
	}
	return append(prev, next...), nil
}

type rowScanner interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

func scanRecall(rows rowScanner) ([]recall.Msg, error) {
	defer rows.Close()
	var out []recall.Msg
	for rows.Next() {
		var m recall.Msg
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.ThreadID, &m.AuthorID, &m.AuthorName, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
