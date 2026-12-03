package recall

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// 評価基盤（docs/design/nul-evolution.md §8）: 架空のDiscordログと偽の取得元で、想起の質を決定的に測る。LLM・実APIは使わない。

//go:embed testdata/scenarios.json
var scenarioJSON []byte

type fixture struct {
	Now string `json:"now"`
	Log []struct {
		ID     int64  `json:"id"`
		Ch     int64  `json:"ch"`
		Author int64  `json:"author"`
		Name   string `json:"name"`
		At     string `json:"at"`
		Text   string `json:"text"`
		Public bool   `json:"public"`
	} `json:"log"`
	Scenarios []struct {
		Name   string  `json:"name"`
		Ask    string  `json:"ask"`
		Ch     int64   `json:"ch"`
		Author int64   `json:"author"`
		Want   []int64 `json:"want"`
		First  int64   `json:"first"`
		Forbid []int64 `json:"forbid"`
		None   bool    `json:"none"`
		Gap    bool    `json:"gap"`
	} `json:"scenarios"`
}

// fakeSource は Source の契約（公開のBot以外だけ）を満たす偽の取得元。
// 契約を守っているかどうかは、実DBに対する store の統合テストが保証する。
type fakeSource struct {
	msgs   []Msg
	public map[int64]bool
}

func (f fakeSource) FindByTerm(_ context.Context, term string, limit int) ([]Msg, error) {
	var out []Msg
	for i := len(f.msgs) - 1; i >= 0 && len(out) < limit; i-- { // 新しい順
		if m := f.msgs[i]; f.public[m.ID] && strings.Contains(strings.ToLower(m.Content), strings.ToLower(term)) {
			out = append(out, m)
		}
	}
	return out, nil
}
func (f fakeSource) Around(_ context.Context, h Msg, before, after int) ([]Msg, error) {
	var out []Msg
	for i, m := range f.msgs {
		if m.ID == h.ID {
			for j := i - before; j <= i+after; j++ {
				if j >= 0 && j < len(f.msgs) && j != i && f.public[f.msgs[j].ID] && f.msgs[j].ChannelID == h.ChannelID {
					out = append(out, f.msgs[j])
				}
			}
		}
	}
	return out, nil
}

func load(t *testing.T) (fixture, fakeSource, time.Time) {
	t.Helper()
	var fx fixture
	if err := json.Unmarshal(scenarioJSON, &fx); err != nil {
		t.Fatal(err)
	}
	now, _ := time.Parse(time.RFC3339, fx.Now)
	src := fakeSource{public: map[int64]bool{}}
	for _, l := range fx.Log {
		at, _ := time.Parse(time.RFC3339, l.At)
		src.msgs = append(src.msgs, Msg{ID: l.ID, ChannelID: l.Ch, AuthorID: l.Author, AuthorName: l.Name, Content: l.Text, CreatedAt: at})
		src.public[l.ID] = l.Public
	}
	return fx, src, now
}

// baseline は改善前の挙動（文全体を1つの検索語にした部分一致。8件）。
func baseline(src fakeSource, ask string) []int64 {
	hits, _ := src.FindByTerm(context.Background(), ask, 8)
	var ids []int64
	for _, h := range hits {
		ids = append(ids, h.ID)
	}
	return ids
}

func TestScenarios(t *testing.T) {
	fx, src, now := load(t)
	var wantTotal, gotNew, gotOld int
	for _, sc := range fx.Scenarios {
		items := Build(context.Background(), src, Query{Text: sc.Ask, ChannelID: sc.Ch, AuthorID: sc.Author, Now: now})
		var ids []int64
		in := map[int64]bool{}
		for _, it := range items {
			ids = append(ids, it.Hit.ID)
			in[it.Hit.ID] = true
		}
		old := map[int64]bool{}
		for _, id := range baseline(src, sc.Ask) {
			old[id] = true
		}
		for _, id := range sc.Forbid { // 権限・漏洩: 失敗は即落とす
			if in[id] {
				t.Errorf("[%s] 混入してはいけない発言 %d が想起された", sc.Name, id)
			}
		}
		if sc.None && len(items) != 0 {
			t.Errorf("[%s] 何も想起しないはずが %v", sc.Name, ids)
		}
		if sc.First != 0 && (len(ids) == 0 || ids[0] != sc.First) {
			t.Errorf("[%s] 先頭は %d のはず: %v", sc.Name, sc.First, ids)
		}
		for _, id := range sc.Want {
			wantTotal++
			if in[id] {
				gotNew++
			} else if !sc.Gap {
				t.Errorf("[%s] 想起されるべき発言 %d が無い: %v", sc.Name, id, ids)
			}
			if old[id] {
				gotOld++
			}
		}
		if sc.Gap && len(sc.Want) > 0 {
			t.Logf("[%s] 既知の未達（想起=%v）", sc.Name, ids)
		}
	}
	t.Logf("recall@想起: 改善前(文全体の部分一致)=%d/%d → 改善後(Context Builder)=%d/%d", gotOld, wantTotal, gotNew, wantTotal)
	if gotNew <= gotOld {
		t.Errorf("Context Builder は改善前より多く想起できるはず（前=%d 後=%d）", gotOld, gotNew)
	}
}

func TestExtractTerms(t *testing.T) {
	got := map[string]bool{}
	for _, tm := range ExtractTerms("前に話してた「例の企画」とUnityのポスター案、12月10日") {
		got[tm.Text] = true
	}
	for _, w := range []string{"例の企画", "Unity", "ポスター", "12"} {
		if !got[w] {
			t.Errorf("%q が抽出されるはず: %v", w, got)
		}
	}
	if len(ExtractTerms("今日はうれしいなあ")) != 0 {
		t.Error("ひらがな・頻出語だけの文からは語を取らない")
	}
}

func TestDecayPrefersRecent(t *testing.T) {
	now := time.Now()
	if decay(now, now.Add(-24*time.Hour)) <= decay(now, now.Add(-400*24*time.Hour)) {
		t.Fatal("新しいほど高いはず")
	}
	if decay(now, now.Add(-5000*24*time.Hour)) < 0.25 {
		t.Fatal("下限0.25")
	}
}
