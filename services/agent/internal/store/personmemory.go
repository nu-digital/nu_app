package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Turn は、公開チャンネルでの「ある人の発言 → ぬるの返事」1往復。
type Turn struct {
	UserID   int64
	UserName string
	Ask      string
	Reply    string
	At       time.Time
}

// PublicConversationsBetween は、[from, to) にぬる（botID）が公開チャンネルで返した往復を、古い順に返す。
// 「ぬるの発言の直前（同じチャンネル・スレッド・10分以内）の、Bot以外の発言」を、その返事の相手の発言とみなす。
// 公開チャンネルだけ（is_public）。DMは材料にしない。本文は返すが、呼び出し側はログに出さない。
func (s *Store) PublicConversationsBetween(ctx context.Context, botID int64, from, to time.Time, limit int) ([]Turn, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.author_id, p.author_name, p.content, b.content, b.created_at
	  FROM messages b
	  JOIN LATERAL (SELECT m.author_id, m.author_name, m.content FROM messages m
	    WHERE m.channel_id = b.channel_id AND m.thread_id IS NOT DISTINCT FROM b.thread_id AND m.message_id < b.message_id
	      AND m.kind = 'guild' AND m.is_public AND NOT m.is_bot AND m.created_at > b.created_at - interval '10 minutes'
	    ORDER BY m.message_id DESC LIMIT 1) p ON true
	  WHERE b.author_id = $1 AND b.kind = 'guild' AND b.is_public AND b.created_at >= $2 AND b.created_at < $3
	  ORDER BY b.message_id LIMIT $4`, botID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Turn
	for rows.Next() {
		var t Turn
		if err := rows.Scan(&t.UserID, &t.UserName, &t.Ask, &t.Reply, &t.At); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetPersonMemory はその人についての会話の記憶。無ければ ok=false。
func (s *Store) GetPersonMemory(ctx context.Context, userID int64) (string, bool, error) {
	var c string
	err := s.pool.QueryRow(ctx, `SELECT content FROM person_memory WHERE user_id = $1`, userID).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return c, err == nil, err
}

// SavePersonMemory は記憶を置き換える（1人1行）。
func (s *Store) SavePersonMemory(ctx context.Context, userID int64, content string, through time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO person_memory (user_id, content, through_day) VALUES ($1, $2, $3)
	  ON CONFLICT (user_id) DO UPDATE SET content = EXCLUDED.content, through_day = EXCLUDED.through_day, updated_at = now()`, userID, content, through)
	return err
}

// DeletePersonMemory はその人の会話の記憶を消す。
func (s *Store) DeletePersonMemory(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM person_memory WHERE user_id = $1`, userID)
	return err
}
