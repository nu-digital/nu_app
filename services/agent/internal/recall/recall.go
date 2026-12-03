package recall

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"
)

// Msg は想起の素材になるメッセージ。
type Msg struct {
	ID         int64
	ChannelID  int64
	ThreadID   *int64
	AuthorID   int64
	AuthorName string
	Content    string
	CreatedAt  time.Time
}

// Source は素材の取得元（store.Store のアダプタが満たす。試験・評価では偽物）。
// **契約**: 返すのは公開チャンネル（@everyoneが見られる）のBot以外の発言だけ。DM・非公開・ぬる自身・Botは返さない。
type Source interface {
	// FindByTerm は語を含むメッセージを新しい順に最大 limit 件返す。
	FindByTerm(ctx context.Context, term string, limit int) ([]Msg, error)
	// Around は、ヒットした発言の前後（同じチャンネル。公開のものだけ）。ヒットと同じ並びで before/after 件。
	Around(ctx context.Context, m Msg, before, after int) ([]Msg, error)
}

// Query は想起の依頼。
type Query struct {
	Text      string   // いま話しかけてきた人の最新の発言
	History   []string // 直近の会話の本文（新しい順でなくてよい。語の補助にだけ使う）
	ChannelID int64
	AuthorID  int64
	Now       time.Time
	Exclude   map[int64]bool // すでに直近の会話に入っているメッセージID
}

// Item は想起された1件（ヒット＋前後）。
type Item struct {
	Hit     Msg
	Context []Msg // 前後の発言（古い順。ヒット自身は含まない）
	Score   float64
	Terms   []string // 一致した語
}

const (
	perTermLimit = 30  // 1語あたりに引く最大件数
	commonCutoff = 30  // これ以上ヒットする短い語は「どこにでもある語」として捨てる
	minBase      = 0.5 // 時間減衰の前の最低スコア
	maxItems     = 4
	halfLifeDays = 120.0
)

// Build は、最新の発言（と直近の会話）から語を取り、公開ログから関連しそうな発言を探して採点する。
// 失敗・時間切れは、取れた分だけを返す（応答を止めない）。
func Build(ctx context.Context, src Source, q Query) []Item {
	terms := ExtractTerms(q.Text)
	known := map[string]bool{}
	for _, t := range terms {
		known[strings.ToLower(t.Text)] = true
	}
	for _, h := range q.History { // 直近の会話の語は、補助（重み半分）
		for _, t := range ExtractTerms(h) {
			if !known[strings.ToLower(t.Text)] && len(terms) < maxTerms+3 {
				known[strings.ToLower(t.Text)] = true
				terms = append(terms, Term{Text: t.Text, Weight: t.Weight * 0.5})
			}
		}
	}
	if len(terms) == 0 {
		return nil
	}
	type acc struct {
		msg   Msg
		base  float64
		terms []string
	}
	cands := map[int64]*acc{}
	for _, t := range terms {
		if ctx.Err() != nil {
			break
		}
		hits, err := src.FindByTerm(ctx, t.Text, perTermLimit)
		if err != nil || len(hits) == 0 {
			continue
		}
		if len(hits) >= commonCutoff && len([]rune(t.Text)) <= 3 {
			continue // どこにでもある語は手がかりにならない
		}
		rarity := 1 / math.Log(2+float64(len(hits)))
		for _, h := range hits {
			if q.Exclude[h.ID] {
				continue
			}
			a := cands[h.ID]
			if a == nil {
				a = &acc{msg: h}
				cands[h.ID] = a
			}
			a.base += t.Weight * rarity
			a.terms = append(a.terms, t.Text)
		}
	}
	var items []Item
	for _, a := range cands {
		if a.base < minBase {
			continue
		}
		score := a.base * decay(q.Now, a.msg.CreatedAt)
		if a.msg.ChannelID == q.ChannelID {
			score *= 1.15
		}
		if a.msg.AuthorID == q.AuthorID {
			score *= 1.1
		}
		items = append(items, Item{Hit: a.msg, Score: score, Terms: a.terms})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		return items[i].Hit.ID > items[j].Hit.ID
	})
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	for i := range items {
		if ctx.Err() != nil {
			break
		}
		if around, err := src.Around(ctx, items[i].Hit, 1, 1); err == nil {
			for _, m := range around {
				if m.ID != items[i].Hit.ID && !q.Exclude[m.ID] {
					items[i].Context = append(items[i].Context, m)
				}
			}
		}
	}
	return items
}

// decay は新しいほど高い（半減期120日。下限0.25＝古くても、固有の語が一致していれば拾う）。
func decay(now, at time.Time) float64 {
	days := now.Sub(at).Hours() / 24
	if days < 0 {
		days = 0
	}
	d := math.Exp2(-days / halfLifeDays)
	if d < 0.25 {
		d = 0.25
	}
	return d
}
