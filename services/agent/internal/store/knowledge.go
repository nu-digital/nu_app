package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Knowledge は団体についての知識1件（docs/design/nul-evolution.md §3-B）。
type Knowledge struct {
	ID         int64
	Kind       string // fact | decision | commitment | term | topic | hypothesis
	Subject    string
	Body       string
	Confidence int // 1(低)〜3(高)
	ValidFrom  time.Time
	ValidTo    *time.Time
	SourceCh   int64
	SourceDay  time.Time
	Prev       *Knowledge // この知識が置き換えた直近の古い知識（「前は〜だった」）
}

var knowledgeKinds = map[string]bool{"fact": true, "decision": true, "commitment": true, "term": true, "topic": true, "hypothesis": true}

const MaxActiveKnowledge = 300

// AddKnowledge は知識を追加する。同じ種類・同じ主題の有効な古い知識は**失効**させて置き換える（消さない）。
// 本文が同じなら何もしない（重複）。有効な知識が多すぎるときは追加しない。推測（hypothesis）は事実を置き換えない。
// 戻り値: 追加したか。
func (s *Store) AddKnowledge(ctx context.Context, k Knowledge) (bool, error) {
	k.Subject, k.Body = strings.TrimSpace(k.Subject), strings.TrimSpace(k.Body)
	if !knowledgeKinds[k.Kind] || k.Subject == "" || k.Body == "" || len([]rune(k.Subject)) > 60 || len([]rune(k.Body)) > 300 {
		return false, nil
	}
	if k.Confidence < 1 || k.Confidence > 3 {
		k.Confidence = 2
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var active int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM knowledge WHERE valid_to IS NULL`).Scan(&active); err != nil {
		return false, err
	}
	if active >= MaxActiveKnowledge {
		return false, nil
	}
	var dup bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM knowledge WHERE valid_to IS NULL AND kind = $1 AND subject = $2 AND body = $3)`, k.Kind, k.Subject, k.Body).Scan(&dup); err != nil {
		return false, err
	}
	if dup {
		return false, nil
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO knowledge (kind, subject, body, confidence, valid_from, source_channel_id, source_day)
	  VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, k.Kind, k.Subject, k.Body, k.Confidence, k.ValidFrom, k.SourceCh, k.SourceDay).Scan(&id); err != nil {
		return false, err
	}
	if k.Kind != "hypothesis" {
		if _, err := tx.Exec(ctx, `UPDATE knowledge SET valid_to = $1, superseded_by = $2
		  WHERE valid_to IS NULL AND id <> $2 AND kind = $3 AND subject = $4 AND valid_from <= $1`, k.ValidFrom, id, k.Kind, k.Subject); err != nil {
			return false, err
		}
	}
	return true, tx.Commit(ctx)
}

// SearchKnowledge は、語を含む**有効な**知識（主題・本文の部分一致。一致する語が多い順→新しい順）。置き換えた古い知識があれば Prev に付ける。
func (s *Store) SearchKnowledge(ctx context.Context, terms []string, limit int) ([]Knowledge, error) {
	var pats []string
	for _, t := range terms {
		if t = strings.TrimSpace(t); t != "" && len([]rune(t)) <= MaxQueryRunes {
			pats = append(pats, likePattern(t))
		}
	}
	if len(pats) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id, kind, subject, body, confidence, valid_from, source_channel_id, source_day FROM (
	    SELECT k.*, (SELECT count(*) FROM unnest($1::text[]) p WHERE (k.subject || ' ' || k.body) ILIKE p) AS hits FROM knowledge k WHERE k.valid_to IS NULL
	  ) x WHERE hits > 0 ORDER BY hits DESC, valid_from DESC, id DESC LIMIT $2`, pats, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Knowledge
	for rows.Next() {
		var k Knowledge
		if err := rows.Scan(&k.ID, &k.Kind, &k.Subject, &k.Body, &k.Confidence, &k.ValidFrom, &k.SourceCh, &k.SourceDay); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		var p Knowledge
		err := s.pool.QueryRow(ctx, `SELECT id, kind, subject, body, confidence, valid_from, valid_to FROM knowledge WHERE superseded_by = $1 ORDER BY valid_from DESC, id DESC LIMIT 1`, out[i].ID).
			Scan(&p.ID, &p.Kind, &p.Subject, &p.Body, &p.Confidence, &p.ValidFrom, &p.ValidTo)
		if err == nil {
			out[i].Prev = &p
		}
	}
	return out, nil
}

// KnowledgeRetention は、失効した知識を残す期間（履歴・「前は〜だった」のため）。
const KnowledgeRetention = 180 * 24 * time.Hour

// dropKnowledgeBySource は、出典の要約（チャンネル×日）が消えるとき、それを出典とする知識を消し、
// その知識が置き換えていた古い知識を有効に戻す。トランザクションの中で呼ぶ。
func dropKnowledgeBySource(ctx context.Context, tx pgx.Tx, ch int64, day time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE knowledge SET valid_to = NULL, superseded_by = NULL
	  WHERE superseded_by IN (SELECT id FROM knowledge WHERE source_channel_id = $1 AND source_day = $2)`, ch, day); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM knowledge WHERE source_channel_id = $1 AND source_day = $2`, ch, day)
	return err
}

// dropKnowledgeByMessage は、編集されるメッセージの日の要約を出典とする知識を消す（UpdateMessage用）。
func dropKnowledgeByMessage(ctx context.Context, tx pgx.Tx, messageID int64) error {
	const day = `(m.created_at AT TIME ZONE 'Asia/Tokyo')::date`
	if _, err := tx.Exec(ctx, `UPDATE knowledge SET valid_to = NULL, superseded_by = NULL WHERE superseded_by IN (
	  SELECT k.id FROM knowledge k JOIN messages m ON m.message_id = $1 AND k.source_channel_id = m.channel_id AND k.source_day = `+day+`)`, messageID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM knowledge k USING messages m WHERE m.message_id = $1 AND k.source_channel_id = m.channel_id AND k.source_day = `+day, messageID)
	return err
}

// ActiveKnowledgeSubjects は有効な知識の「種類：主題」（新しい順）。抽出のとき、同じ主題の名前を使い回して置き換えにつなげるため。
func (s *Store) ActiveKnowledgeSubjects(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind || '：' || subject FROM knowledge WHERE valid_to IS NULL ORDER BY valid_from DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RecentKnowledge は、有効な知識のうち指定した種類のものを、新しい順に返す（自発投稿のネタ用）。
func (s *Store) RecentKnowledge(ctx context.Context, kinds []string, limit int) ([]Knowledge, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, subject, body, confidence, valid_from, source_channel_id, source_day FROM knowledge
	  WHERE valid_to IS NULL AND kind = ANY($1) ORDER BY valid_from DESC, id DESC LIMIT $2`, kinds, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Knowledge
	for rows.Next() {
		var k Knowledge
		if err := rows.Scan(&k.ID, &k.Kind, &k.Subject, &k.Body, &k.Confidence, &k.ValidFrom, &k.SourceCh, &k.SourceDay); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// StaleKnowledge は、続報が止まっているかもしれない約束・話題（有効な commitment/topic のうち、
// 7日〜60日前に生まれ、直近7日の公開チャンネルの発言に主題がそのまま出てこないもの）。自発投稿が「その後どうなった？」と気にするための材料。
func (s *Store) StaleKnowledge(ctx context.Context, now time.Time, limit int) ([]Knowledge, error) {
	week := now.AddDate(0, 0, -7)
	rows, err := s.pool.Query(ctx, `SELECT id, kind, subject, body, confidence, valid_from, source_channel_id, source_day FROM knowledge k
	  WHERE valid_to IS NULL AND kind IN ('commitment', 'topic') AND valid_from <= $1::date AND valid_from >= $2::date
	    AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.kind = 'guild' AND m.is_public AND NOT m.is_bot AND m.created_at >= $3
	      AND m.content ILIKE '%' || replace(replace(replace(k.subject, '\', '\\'), '%', '\%'), '_', '\_') || '%')
	  ORDER BY valid_from DESC, id DESC LIMIT $4`, week, now.AddDate(0, 0, -60), week, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Knowledge
	for rows.Next() {
		var k Knowledge
		if err := rows.Scan(&k.ID, &k.Kind, &k.Subject, &k.Body, &k.Confidence, &k.ValidFrom, &k.SourceCh, &k.SourceDay); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ReflectionStats は、期間 [from,to) の、timesでのぬる自身のスレッド外の発言の数と、そのうち発言の後60分以内に誰かが（Bot以外が）同じチャンネルで発言した数。
// 反応の有無の目安（返信の紐づけは記録していないので近似）。本文は読まない。
func (s *Store) ReflectionStats(ctx context.Context, channelID, botID int64, from, to time.Time) (posts, answered int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE EXISTS (
	    SELECT 1 FROM messages h WHERE h.channel_id = m.channel_id AND h.thread_id IS NULL AND NOT h.is_bot
	      AND h.created_at > m.created_at AND h.created_at <= m.created_at + interval '60 minutes'))
	  FROM messages m WHERE m.kind = 'guild' AND m.channel_id = $1 AND m.author_id = $2 AND m.is_bot AND m.thread_id IS NULL
	    AND m.created_at >= $3 AND m.created_at < $4`, channelID, botID, from, to).Scan(&posts, &answered)
	return
}
