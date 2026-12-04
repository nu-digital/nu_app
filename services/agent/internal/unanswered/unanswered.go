// Package unanswered は、公開チャンネルで「質問が出たのに、しばらく誰も答えていない」ものを、ルールだけで見つける（LLMを使わない）。
// ぬるの自発投稿が「あれ、どうなった？」と気にかけるための材料で、質問者を名指ししない・返事を強要しない。
package unanswered

import (
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Msg は判定に使う発言（公開チャンネルのサーバー内の発言だけを渡す。呼び出し側の約束）。
type Msg struct {
	ID        int64
	ChannelID int64
	ThreadID  *int64
	AuthorID  int64
	Content   string
	CreatedAt time.Time
}

// Question は答えが付いていない質問。個人は持たない（本文の先頭だけ）。
type Question struct {
	ChannelID int64
	Text      string
	Age       time.Duration
}

const (
	// MinAge より新しい質問は、まだ答えを待っている途中とみなす。
	MinAge = 6 * time.Hour
	// MaxAge より古い質問は、もう流れたとみなす。
	MaxAge = 72 * time.Hour
	minLen = 8
	maxLen = 300
)

var questionEnds = []string{"ですか", "ますか", "でしょうか", "ませんか", "かな", "かなぁ", "かなあ", "でしょう", "ですかね", "ますかね", "ある？", "いる？", "誰か"}

// IsQuestion は、質問らしい発言か（末尾が？/?、または「〜ですか」「〜かな」など）。URLだけ・短すぎるものは質問とみなさない。
func IsQuestion(s string) bool {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < minLen || n > maxLen || strings.HasPrefix(s, "http") && !strings.ContainsAny(s, " \n") {
		return false
	}
	t := strings.TrimRight(s, " 　\n。.!！")
	if strings.HasSuffix(t, "？") || strings.HasSuffix(t, "?") {
		return true
	}
	for _, e := range questionEnds {
		if strings.HasSuffix(t, e) {
			return true
		}
	}
	return false
}

// Find は、now の時点で答えが付いていない質問を新しい順に最大 limit 件返す。
// 「答えが付いた」＝同じチャンネル・同じスレッドで、質問のあとに別の人（Botを含む）が発言した。
// 質問者本人の追記は答えに数えない。msgs の順序は問わない。
func Find(msgs []Msg, now time.Time, limit int) []Question {
	type key struct {
		ch int64
		th int64 // 0=スレッドなし
	}
	k := func(m Msg) key {
		if m.ThreadID != nil {
			return key{m.ChannelID, *m.ThreadID}
		}
		return key{m.ChannelID, 0}
	}
	by := map[key][]Msg{}
	for _, m := range msgs {
		by[k(m)] = append(by[k(m)], m)
	}
	var out []Question
	var ids []int64
	byID := map[int64]Question{}
	for _, g := range by {
		sort.Slice(g, func(i, j int) bool { return g[i].ID < g[j].ID })
		for i, m := range g {
			age := now.Sub(m.CreatedAt)
			if age < MinAge || age > MaxAge || !IsQuestion(m.Content) {
				continue
			}
			answered := false
			for _, later := range g[i+1:] {
				if later.AuthorID != m.AuthorID {
					answered = true
					break
				}
			}
			if answered {
				continue
			}
			byID[m.ID] = Question{ChannelID: m.ChannelID, Text: firstLine(m.Content), Age: age}
			ids = append(ids, m.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	for _, id := range ids {
		if len(out) >= limit {
			break
		}
		out = append(out, byID[id])
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return s
}
