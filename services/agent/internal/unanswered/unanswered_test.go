package unanswered

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func m(id, ch, author int64, text string, ago time.Duration) Msg {
	return Msg{ID: id, ChannelID: ch, AuthorID: author, Content: text, CreatedAt: now.Add(-ago)}
}

func TestIsQuestion(t *testing.T) {
	for s, want := range map[string]bool{
		"来週の撮影、機材はどこにありますか":     true,
		"部室の鍵って誰が持ってるんだっけ？":     true,
		"次の定例いつかな":              true,
		"明日の集合は10時です。":          false,
		"？":                     false,
		"https://example.com/a": false,
		"ありがとう！助かりました":          false,
	} {
		if got := IsQuestion(s); got != want {
			t.Errorf("IsQuestion(%q)=%v want %v", s, got, want)
		}
	}
}

func TestFind(t *testing.T) {
	h := time.Hour
	th := int64(9)
	msgs := []Msg{
		m(1, 4, 10, "倉庫の三脚って何本ありますか", 30*h), // 誰も答えていない → 対象
		m(2, 1, 11, "部室の鍵って誰が持ってるんだっけ？", 28*h),
		m(3, 1, 12, "Aさんが持ってるよ", 27*h),           // 2は答えあり
		m(4, 1, 10, "次の定例いつかな", 1*h),             // 新しすぎる
		m(5, 1, 13, "去年の機材の予算ってどうなってますか", 100*h), // 古すぎる
		m(6, 2, 10, "自己追記も答えじゃない？", 20*h),
		m(7, 2, 10, "追記です", 19*h), // 本人の追記は答えに数えない → 6は対象
	}
	// スレッド内の質問は、別スレッドの発言では答えにならない
	t1 := Msg{ID: 8, ChannelID: 3, ThreadID: &th, AuthorID: 10, Content: "このスレの締切っていつですか", CreatedAt: now.Add(-10 * h)}
	other := Msg{ID: 9, ChannelID: 3, AuthorID: 11, Content: "別の話です", CreatedAt: now.Add(-9 * h)}
	msgs = append(msgs, t1, other)

	got := Find(msgs, now, 10)
	var ids []string
	for _, q := range got {
		ids = append(ids, q.Text)
	}
	want := []string{"このスレの締切っていつですか", "自己追記も答えじゃない？", "倉庫の三脚って何本ありますか"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", ids, want)
	}
	for i := range want {
		if got[i].Text != want[i] {
			t.Errorf("[%d] got %q want %q", i, got[i].Text, want[i])
		}
	}
	if n := len(Find(msgs, now, 1)); n != 1 {
		t.Errorf("limit: %d", n)
	}
}
