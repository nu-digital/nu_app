//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nu-digital/nu_app/services/agent/internal/store"
	"github.com/nu-digital/nu_app/services/agent/internal/testutil/pgtest"
)

func newStore(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	_, dsn := pgtest.New(t)
	cfg, err := store.PoolConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return store.New(pool), pool
}

func msg(id int64, content string) store.Message {
	return store.Message{ID: id, ChannelID: 10, Kind: "guild", AuthorID: 7, AuthorName: "テスト太郎", Content: content, CreatedAt: time.Now(), Public: true}
}

func TestSettingsRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, ok, err := s.GetSetting(ctx, "control.mode"); ok || err != nil {
		t.Fatalf("初期: %v %v", ok, err)
	}
	if err := s.SetSetting(ctx, "control.mode", "quiet"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "control.mode", "stopped"); err != nil { // 上書き
		t.Fatal(err)
	}
	v, ok, _ := s.GetSetting(ctx, "control.mode")
	var m string
	_ = json.Unmarshal(v, &m)
	if !ok || m != "stopped" {
		t.Errorf("%s", v)
	}
	if err := s.SetSetting(ctx, "Bad Key!", 1); err == nil {
		t.Error("不正なキーを受け付けた")
	}
}

func TestMessagesLifecycle(t *testing.T) {
	s, pool := newStore(t)
	ctx := context.Background()
	m := msg(100, "最初の本文")
	m.Attachments = []store.Attachment{{ID: "1", Filename: "a.png", ContentType: "image/png", Size: 10}}
	if err := s.UpsertMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	// 編集
	if err := s.UpdateMessage(ctx, 100, "編集後の本文", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	var content string
	var edited *time.Time
	var att string
	_ = pool.QueryRow(ctx, "SELECT content, edited_at, attachments::text FROM messages WHERE message_id=100").Scan(&content, &edited, &att)
	if content != "編集後の本文" || edited == nil || att != "[]" {
		t.Errorf("編集: %q %v %s", content, edited, att)
	}
	// 記録に無いメッセージの編集は何もしない
	if err := s.UpdateMessage(ctx, 999, "x", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountMessages(ctx, nil); n != 1 {
		t.Errorf("件数: %d", n)
	}
	// 取り込みは、リアルタイムで記録済みのものを上書きしない
	if err := s.InsertImported(ctx, msg(100, "取り込みの本文")); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, "SELECT content FROM messages WHERE message_id=100").Scan(&content)
	if content != "編集後の本文" {
		t.Errorf("取り込みが上書きした: %q", content)
	}
	if err := s.InsertImported(ctx, msg(101, "古い本文")); err != nil {
		t.Fatal(err)
	}
	// 削除は物理削除（行そのものが無くなる。本文が残らない）
	n, err := s.DeleteMessages(ctx, 100, 101, 555)
	if err != nil || n != 2 {
		t.Fatalf("削除: %d %v", n, err)
	}
	var rows int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM messages").Scan(&rows)
	if rows != 0 {
		t.Errorf("残っている: %d", rows)
	}
	if n, err := s.DeleteMessages(ctx); n != 0 || err != nil {
		t.Errorf("空の削除: %d %v", n, err)
	}
}

func TestProgressResumes(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, ok, _ := s.GetProgress(ctx, 5); ok {
		t.Fatal("初期は無い")
	}
	oldest := int64(1234)
	if err := s.SaveProgress(ctx, store.Progress{ChannelID: 5, OldestMessageID: &oldest, Imported: 300}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(ctx, store.Progress{ChannelID: 5, OldestMessageID: &oldest, Imported: 450, Done: true}); err != nil {
		t.Fatal(err)
	}
	p, ok, err := s.GetProgress(ctx, 5)
	if err != nil || !ok || !p.Done || p.Imported != 450 || p.OldestMessageID == nil || *p.OldestMessageID != 1234 {
		t.Errorf("%+v %v %v", p, ok, err)
	}
	_ = s.SaveProgress(ctx, store.Progress{ChannelID: 6, Imported: 10})
	ch, done, imp, err := s.ImportSummary(ctx)
	if err != nil || ch != 2 || done != 1 || imp != 460 {
		t.Errorf("%d %d %d %v", ch, done, imp, err)
	}
}

func TestUsageAndDailyCounters(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	now := time.Now()
	ch, us := int64(5), int64(9)
	for _, c := range []int64{1500, 2500} {
		if err := s.RecordUsage(ctx, store.UsageRecord{Model: "claude-sonnet-5-5", Purpose: "chat", Input: 10, Output: 5, CostMicroUSD: c, ChannelID: &ch, UserID: &us}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.SpentMicroSince(ctx, now.Add(-time.Hour))
	if err != nil || n != 4000 {
		t.Errorf("使用額: %d %v", n, err)
	}
	if n, _ := s.SpentMicroSince(ctx, now.Add(time.Hour)); n != 0 {
		t.Errorf("未来: %d", n)
	}
	if err := s.RecordUsage(ctx, store.UsageRecord{Model: "m", Purpose: "p", CostMicroUSD: -1}); err == nil {
		t.Error("負の金額を受け付けた")
	}
	// 1日の回数は原子的に増え、日が変われば別に数える。種別（reply/opus）は別
	for want := 1; want <= 3; want++ {
		if got, err := s.IncDaily(ctx, now, 7, "reply"); err != nil || got != want {
			t.Errorf("%d回目: %d %v", want, got, err)
		}
	}
	if got, err := s.IncDaily(ctx, now, 7, "web"); err != nil || got != 1 {
		t.Errorf("web: %d %v", got, err)
	}
	if got, _ := s.IncDaily(ctx, now, 7, "opus"); got != 1 {
		t.Errorf("opus: %d", got)
	}
	if got, _ := s.IncDaily(ctx, now.AddDate(0, 0, 1), 7, "reply"); got != 1 {
		t.Errorf("翌日: %d", got)
	}
	if _, err := s.IncDaily(ctx, now, 7, "bad"); err == nil {
		t.Error("不正な種別を受け付けた")
	}
	// 並行して増やしても数え落とさない
	done := make(chan struct{})
	for i := 0; i < 10; i++ {
		go func() { _, _ = s.IncDaily(ctx, now, 99, "reply"); done <- struct{}{} }()
	}
	for i := 0; i < 10; i++ {
		<-done
	}
	if got, _ := s.IncDaily(ctx, now, 99, "reply"); got != 11 {
		t.Errorf("並行: %d", got)
	}
}

func TestStateAndCloseness(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	st, err := s.GetState(ctx)
	if err != nil || st.Mood != 0 || st.Hobby != "" {
		t.Fatalf("初期: %+v %v", st, err)
	}
	if err := s.SaveState(ctx, store.State{Mood: -2, Energy: 1, Hobby: "ネットの歴史"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.GetState(ctx); st.Mood != -2 || st.Energy != 1 || st.Hobby != "ネットの歴史" {
		t.Errorf("%+v", st)
	}
	if err := s.SaveState(ctx, store.State{Mood: 3}); err == nil {
		t.Error("範囲外の機嫌を受け付けた")
	}
	if n, err := s.GetCloseness(ctx, 7); n != 0 || err != nil {
		t.Errorf("初期の親密度: %d %v", n, err)
	}
	for i := 0; i < 3; i++ {
		if err := s.BumpCloseness(ctx, 7); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := s.GetCloseness(ctx, 7); n != 3 {
		t.Errorf("親密度: %d", n)
	}
}

func TestRecentMessagesScopesToTheConversation(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	th := int64(500)
	put := func(id, ch int64, thread *int64, kind, content string) {
		m := store.Message{ID: id, ChannelID: ch, ThreadID: thread, Kind: kind, AuthorID: 1, AuthorName: "a", Content: content, CreatedAt: time.Now()}
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(1); i <= 5; i++ {
		put(i, 10, nil, "guild", "チャンネル10")
	}
	put(6, 10, &th, "guild", "スレッド500")
	put(7, 20, nil, "guild", "別のチャンネル")
	put(8, 30, nil, "dm", "DMの内容")
	got, err := s.RecentMessages(ctx, 10, nil, 0, 3)
	if err != nil || len(got) != 3 || got[0].ID != 3 || got[2].ID != 5 {
		t.Fatalf("チャンネル（スレッドを除く）の直近3件・古い順: %+v %v", got, err)
	}
	if got, _ := s.RecentMessages(ctx, 10, nil, 4, 10); len(got) != 3 || got[2].ID != 3 {
		t.Errorf("beforeID: %+v", got)
	}
	if got, _ := s.RecentMessages(ctx, 10, &th, 0, 10); len(got) != 1 || got[0].Content != "スレッド500" {
		t.Errorf("スレッド: %+v", got)
	}
	if got, _ := s.RecentMessages(ctx, 30, nil, 0, 10); len(got) != 1 || got[0].Kind != "dm" {
		t.Errorf("DM: %+v", got)
	}
	if got, _ := s.RecentMessages(ctx, 99, nil, 0, 10); len(got) != 0 {
		t.Errorf("該当なし: %+v", got)
	}
}

func TestTakeReactionRespectsDailyCap(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	day := time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if ok, err := s.TakeReaction(ctx, day, 2); err != nil || !ok {
			t.Fatalf("%d: ok=%v err=%v", i, ok, err)
		}
	}
	if ok, err := s.TakeReaction(ctx, day, 2); err != nil || ok {
		t.Errorf("上限を超えて使えた: ok=%v err=%v", ok, err)
	}
	if ok, _ := s.TakeReaction(ctx, day.AddDate(0, 0, 1), 2); !ok {
		t.Error("翌日は使える")
	}
	if ok, _ := s.TakeReaction(ctx, day.AddDate(0, 0, 2), 0); ok {
		t.Error("上限0は使えない")
	}
}

func TestSearchMessagesNeverReturnsDMsOrBots(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	mk := func(id int64, kind, content string, bot bool) store.Message {
		m := msg(id, content)
		m.Kind, m.IsBot = kind, bot
		return m
	}
	for _, m := range []store.Message{mk(1, "guild", "ハッカソンの日程は50%で決まった", false), mk(2, "dm", "ハッカソンのひみつ", false), mk(3, "guild", "ハッカソンの宣伝", true), mk(4, "guild", "別の話", false)} {
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := s.SearchMessages(ctx, "ハッカソン", 10)
	if err != nil || len(hits) != 1 || hits[0].MessageID != 1 {
		t.Fatalf("DM・Botを返した: %+v %v", hits, err)
	}
	if h, _ := s.SearchMessages(ctx, "50%", 10); len(h) != 1 {
		t.Error("%は文字として探す")
	}
	if h, _ := s.SearchMessages(ctx, "%", 10); len(h) != 1 {
		t.Errorf("%%だけの検索は全件にならない: %d", len(h))
	}
	if h, _ := s.SearchMessages(ctx, "", 10); len(h) != 0 {
		t.Error("空の検索は何も返さない")
	}
}

func TestNotesPrivacyAuthorizationLimitsAndDeletionLink(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	alice, bob := int64(11), int64(22)
	pub, _ := s.AddNote(ctx, store.Note{SubjectUserID: &alice, Content: "猫が好き"})
	priv, _ := s.AddNote(ctx, store.Note{SubjectUserID: &alice, Content: "就活で悩んでいる", Private: true})
	gen, _ := s.AddNote(ctx, store.Note{Content: "来月ハッカソンがある"})
	src := int64(900)
	linked, _ := s.AddNote(ctx, store.Note{Content: "元メッセージ付き", SourceMessageID: &src})
	ids := func(ns []store.Note) map[int64]bool {
		m := map[int64]bool{}
		for _, n := range ns {
			m[n.ID] = true
		}
		return m
	}
	// private は、本人とのDMの中だけ
	got, _ := s.SearchNotes(ctx, "", alice, false, 50)
	if m := ids(got); m[priv] || !m[pub] || !m[gen] {
		t.Errorf("DM外でprivateが見えた/公開が見えない: %v", m)
	}
	if m := ids(mustNotes(s.SearchNotes(ctx, "", alice, true, 50))); !m[priv] {
		t.Error("本人とのDMではprivateが見える")
	}
	if m := ids(mustNotes(s.SearchNotes(ctx, "", bob, true, 50))); m[priv] {
		t.Error("別の人とのDMでprivateが見えた")
	}
	if m := ids(mustNotes(s.SearchNotes(ctx, "ハッカソン", bob, false, 50))); len(m) != 1 || !m[gen] {
		t.Errorf("検索: %v", m)
	}
	// 他人のノートは消せない
	if ok, _ := s.ForgetNote(ctx, pub, bob); ok {
		t.Error("他人のノートを消せた")
	}
	if ok, _ := s.ForgetNote(ctx, gen, alice); ok {
		t.Error("一般のメモを一人で消せた")
	}
	if ok, _ := s.ForgetNote(ctx, pub, alice); !ok {
		t.Error("本人のノートが消せない")
	}
	// 元メッセージの削除で、ノートも消える
	if _, err := s.DeleteMessages(ctx, src); err != nil {
		t.Fatal(err)
	}
	if m := ids(mustNotes(s.SearchNotes(ctx, "", bob, false, 50))); m[linked] {
		t.Error("元メッセージが消えてもノートが残った")
	}
	// 「忘れて」: 本人のノートと親密度が全部消える。他の人は残る
	_ = s.BumpCloseness(ctx, alice)
	bobNote, _ := s.AddNote(ctx, store.Note{SubjectUserID: &bob, Content: "ボブのメモ"})
	n, err := s.ForgetPerson(ctx, alice)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if c, _ := s.GetCloseness(ctx, alice); c != 0 {
		t.Error("親密度が残った")
	}
	if m := ids(mustNotes(s.SearchNotes(ctx, "", bob, true, 50))); !m[bobNote] || m[priv] {
		t.Errorf("忘れての範囲: %v", m)
	}
	// 上限
	for i := 0; i < store.MaxNotesPerUser; i++ {
		if _, err := s.AddNote(ctx, store.Note{SubjectUserID: &bob, Content: "x"}); err != nil && i < store.MaxNotesPerUser-1 {
			t.Fatal(err)
		}
	}
	if _, err := s.AddNote(ctx, store.Note{SubjectUserID: &bob, Content: "あふれる"}); !errors.Is(err, store.ErrNoteLimit) {
		t.Errorf("上限: %v", err)
	}
	if _, err := s.AddNote(ctx, store.Note{Content: strings.Repeat("あ", 501)}); err == nil {
		t.Error("501文字を受け付けた")
	}
}

func mustNotes(n []store.Note, err error) []store.Note {
	if err != nil {
		panic(err)
	}
	return n
}

func TestSummariesCandidatesSaveAndDeletionLink(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	jst := time.FixedZone("JST", 9*3600)
	d1 := time.Date(2026, 11, 20, 23, 30, 0, 0, jst) // JSTの20日（UTCでも20日）
	d2 := time.Date(2026, 11, 21, 0, 30, 0, 0, jst)  // JSTの21日（UTCでは20日15:30）
	var id int64
	add := func(ch int64, at time.Time, kind string, bot bool) int64 {
		id++
		m := store.Message{ID: id, ChannelID: ch, Kind: kind, AuthorID: 7, AuthorName: "太郎", Content: "発言", CreatedAt: at, IsBot: bot, Public: true}
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
		return id
	}
	var firstOfDay1 int64
	for i := 0; i < 5; i++ {
		x := add(1, d1.Add(time.Duration(i)*time.Minute), "guild", false)
		if i == 0 {
			firstOfDay1 = x
		}
	}
	for i := 0; i < 5; i++ {
		add(1, d2.Add(time.Duration(i)*time.Minute), "guild", false) // 翌日（JST）
	}
	for i := 0; i < 9; i++ {
		add(2, d1, "dm", false)   // DMは対象外
		add(3, d1, "guild", true) // Botは対象外
	}
	before := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	gs, err := s.SummaryCandidates(ctx, before, nil, 5, 100)
	if err != nil || len(gs) != 2 {
		t.Fatalf("JSTで日付が分かれ、DM・Botは除く: %+v %v", gs, err)
	}
	if !gs[0].Day.Equal(time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)) || gs[0].Count != 5 {
		t.Errorf("新しい日から: %+v", gs)
	}
	if gs2, _ := s.SummaryCandidates(ctx, time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), nil, 5, 100); len(gs2) != 1 {
		t.Error("before（含まない）")
	}
	since := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	if gs3, _ := s.SummaryCandidates(ctx, before, &since, 5, 100); len(gs3) != 1 {
		t.Error("since")
	}
	if gs4, _ := s.SummaryCandidates(ctx, before, nil, 6, 100); len(gs4) != 0 {
		t.Error("最小件数")
	}
	msgs, _ := s.DayMessages(ctx, 1, gs[1].Day, 100)
	if len(msgs) != 5 {
		t.Errorf("その日の発言: %d", len(msgs))
	}
	if err := s.SaveSummary(ctx, store.Summary{ChannelID: 1, Day: gs[1].Day, Content: "- ハッカソンの話", MsgCount: 5}); err != nil {
		t.Fatal(err)
	}
	if gs5, _ := s.SummaryCandidates(ctx, before, nil, 5, 100); len(gs5) != 1 {
		t.Error("要約済みは候補から外れる")
	}
	if got, _ := s.SearchSummaries(ctx, "ハッカソン", 5); len(got) != 1 {
		t.Error("要約の検索")
	}
	if got, _ := s.SearchSummaries(ctx, "", 5); len(got) != 1 {
		t.Error("空なら最近のもの")
	}
	if got, _ := s.SummariesBetween(ctx, since.AddDate(0, 0, -1), since.AddDate(0, 0, 1), 10); len(got) != 1 {
		t.Errorf("期間（to含まず）: %d", len(got))
	}
	if got, _ := s.SummariesBetween(ctx, since, since.AddDate(0, 0, 5), 10); len(got) != 0 {
		t.Errorf("範囲外: %d", len(got))
	}
	// メッセージが消されたら、その日の要約も消えて、また候補になる
	if _, err := s.DeleteMessages(ctx, firstOfDay1); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SearchSummaries(ctx, "", 5); len(got) != 0 {
		t.Error("消されたメッセージの日の要約が残った")
	}
}

func TestDiaryOnePerDayKindAndRandomOldSummary(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	if ok, err := s.AddDiary(ctx, store.Diary{Day: day, Kind: "dig", Topic: "題", Content: "本文"}); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, _ := s.AddDiary(ctx, store.Diary{Day: day, Kind: "dig", Topic: "別", Content: "別"}); ok {
		t.Error("同じ日・同じ種別を2件入れた")
	}
	if ok, _ := s.AddDiary(ctx, store.Diary{Day: day, Kind: "web", Topic: "題2", Content: "本文2"}); !ok {
		t.Error("種別が違えば入る")
	}
	if ok, err := s.AddDiary(ctx, store.Diary{Day: day, Kind: "intro", Topic: "明日の話題", Content: "内省"}); err != nil || !ok {
		t.Errorf("intro: %v %v", ok, err)
	}
	if _, err := s.AddDiary(ctx, store.Diary{Day: day, Kind: "bad", Topic: "x", Content: "x"}); err == nil {
		t.Error("不正な種別")
	}
	if _, err := s.AddDiary(ctx, store.Diary{Day: day.AddDate(0, 0, 1), Kind: "dig", Topic: "", Content: "x"}); err == nil {
		t.Error("空の題")
	}
	ds, _ := s.RecentDiary(ctx, 5)
	if len(ds) != 3 {
		t.Errorf("%d", len(ds))
	}
	old := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)
	_ = s.SaveSummary(ctx, store.Summary{ChannelID: 1, Day: old, Content: "古い話", MsgCount: 20})
	_ = s.SaveSummary(ctx, store.Summary{ChannelID: 2, Day: old, Content: "少ない", MsgCount: 3})
	_ = s.SaveSummary(ctx, store.Summary{ChannelID: 3, Day: day, Content: "新しい", MsgCount: 50})
	got, ok, err := s.RandomOldSummary(ctx, day.AddDate(0, 0, -30), 8)
	if err != nil || !ok || got.Content != "古い話" {
		t.Errorf("条件に合う要約だけ: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.RandomOldSummary(ctx, old, 8); ok {
		t.Error("beforeを含んだ")
	}
}

func TestRemindersLifecycleAndClaimIsAtomic(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	alice, bob := int64(1), int64(2)
	id1, err := s.AddReminder(ctx, store.Reminder{UserID: alice, ChannelID: 50, Message: "会議", RemindAt: now.Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	future, _ := s.AddReminder(ctx, store.Reminder{UserID: alice, ChannelID: 50, Message: "あとで", RemindAt: now.Add(time.Hour)})
	if _, err := s.AddReminder(ctx, store.Reminder{UserID: alice, ChannelID: 50, Message: strings.Repeat("あ", 201), RemindAt: now}); err == nil {
		t.Error("201文字を受け付けた")
	}
	// 本人だけが見える・取り消せる
	if l, _ := s.ListReminders(ctx, bob, false); len(l) != 0 {
		t.Error("他人のリマインダーが見えた")
	}
	if ok, _ := s.CancelReminder(ctx, future, bob); ok {
		t.Error("他人のリマインダーを取り消せた")
	}
	// 確保は1回だけ（2回目は空）。並行でも二重に取れない
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rs, err := s.ClaimDueReminders(ctx, now, 10)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			got += len(rs)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if got != 1 {
		t.Fatalf("並行で確保した件数: %d（1のはず）", got)
	}
	// 失敗→pendingに戻る→再確保（attempts増加）→3回で failed
	for attempt := 2; attempt <= 3; attempt++ {
		if err := s.FinishReminder(ctx, id1, false); err != nil {
			t.Fatal(err)
		}
		rs, _ := s.ClaimDueReminders(ctx, now, 10)
		if len(rs) != 1 || rs[0].Attempts != attempt {
			t.Fatalf("再確保 attempts=%d: %+v", attempt, rs)
		}
	}
	_ = s.FinishReminder(ctx, id1, false) // 3回目の失敗 → failed
	if rs, _ := s.ClaimDueReminders(ctx, now, 10); len(rs) != 0 {
		t.Error("failedを再確保した")
	}
	// 配信中のまま落ちたもの（10分超）は再確保される
	id2, _ := s.AddReminder(ctx, store.Reminder{UserID: bob, ChannelID: 9, Message: "x", RemindAt: now})
	_, _ = s.ClaimDueReminders(ctx, now, 10)
	if rs, _ := s.ClaimDueReminders(ctx, now.Add(5*time.Minute), 10); len(rs) != 0 {
		t.Error("配信中を5分で再確保した")
	}
	if rs, _ := s.ClaimDueReminders(ctx, now.Add(11*time.Minute), 10); len(rs) != 1 || rs[0].ID != id2 {
		t.Errorf("落ちたものを再確保しない: %+v", rs)
	}
	if err := s.FinishReminder(ctx, id2, true); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListReminders(ctx, bob, false); len(l) != 0 {
		t.Error("配信後に残った")
	}
	// 未来のものは確保されない・取り消せる
	if rs, _ := s.ClaimDueReminders(ctx, now, 10); len(rs) != 0 {
		t.Error("未来を確保した")
	}
	if ok, _ := s.CancelReminder(ctx, future, alice); !ok {
		t.Error("取り消せない")
	}
}

func TestReminderLimitPerUserHoldsUnderConcurrency(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.AddReminder(ctx, store.Reminder{UserID: 7, ChannelID: 1, Message: "x", RemindAt: time.Now().Add(time.Hour)})
		}()
	}
	wg.Wait()
	l, _ := s.ListReminders(ctx, 7, false)
	if len(l) != store.MaxRemindersPerUser {
		t.Errorf("同時登録で上限を超えた/満たない: %d", len(l))
	}
	if _, err := s.AddReminder(ctx, store.Reminder{UserID: 7, ChannelID: 1, Message: "x", RemindAt: time.Now().Add(time.Hour)}); !errors.Is(err, store.ErrReminderLimit) {
		t.Errorf("%v", err)
	}
}

func TestPrivateRemindersOnlyListedInDM(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	at := time.Now().Add(time.Hour)
	_, _ = s.AddReminder(ctx, store.Reminder{UserID: 1, ChannelID: 5, Message: "公開", RemindAt: at})
	_, _ = s.AddReminder(ctx, store.Reminder{UserID: 1, ChannelID: 6, Message: "病院", RemindAt: at, Private: true})
	if l, _ := s.ListReminders(ctx, 1, false); len(l) != 1 || l[0].Message != "公開" {
		t.Errorf("公開の場の一覧にprivateが出た: %+v", l)
	}
	if l, _ := s.ListReminders(ctx, 1, true); len(l) != 2 {
		t.Errorf("DMでは両方: %+v", l)
	}
}

func TestOnlyPublicChannelMessagesAreSearchedAndSummarized(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	jst := time.FixedZone("JST", 9*3600)
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, jst)
	for i := int64(1); i <= 6; i++ {
		_ = s.UpsertMessage(ctx, store.Message{ID: i, ChannelID: 1, Kind: "guild", AuthorID: 1, AuthorName: "a", Content: "公開の話 秘密A", CreatedAt: at, Public: true})
		_ = s.UpsertMessage(ctx, store.Message{ID: 100 + i, ChannelID: 2, Kind: "guild", AuthorID: 1, AuthorName: "a", Content: "運営だけの話 秘密A", CreatedAt: at, Public: false})
	}
	hits, _ := s.SearchMessages(ctx, "秘密A", 20)
	for _, h := range hits {
		if h.ChannelID != 1 {
			t.Fatalf("非公開チャンネルの発言が検索に出た: %+v", h)
		}
	}
	if len(hits) != 6 {
		t.Errorf("公開の発言が検索に出ない: %d", len(hits))
	}
	gs, _ := s.SummaryCandidates(ctx, time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC), nil, 5, 10)
	if len(gs) != 1 || gs[0].ChannelID != 1 {
		t.Errorf("非公開チャンネルが要約の候補に入った: %+v", gs)
	}
	if ms, _ := s.DayMessages(ctx, 2, gs[0].Day, 10); len(ms) != 0 {
		t.Error("非公開チャンネルの発言を要約の材料に取れた")
	}
	// 権限が変わって非公開になったら、次の更新で非公開になる
	_ = s.UpsertMessage(ctx, store.Message{ID: 1, ChannelID: 1, Kind: "guild", AuthorID: 1, AuthorName: "a", Content: "公開の話 秘密A", CreatedAt: at, Public: false})
	if h, _ := s.SearchMessages(ctx, "公開の話", 20); len(h) != 5 {
		t.Errorf("公開→非公開の更新が反映されない: %d", len(h))
	}
	// DMは、公開フラグが付いていても検索・要約に出ない
	_ = s.UpsertMessage(ctx, store.Message{ID: 999, ChannelID: 9, Kind: "dm", AuthorID: 1, AuthorName: "a", Content: "DMの秘密A", CreatedAt: at, Public: true})
	if h, _ := s.SearchMessages(ctx, "DMの秘密A", 20); len(h) != 0 {
		t.Error("DMが検索に出た")
	}
}

func TestForgetPersonAlsoDeletesRemindersAndEditInvalidatesSummary(t *testing.T) {
	s, pool := newStore(t)
	ctx := context.Background()
	at := time.Now().Add(time.Hour)
	_, _ = s.AddReminder(ctx, store.Reminder{UserID: 1, ChannelID: 5, Message: "会議", RemindAt: at})
	_, _ = s.AddReminder(ctx, store.Reminder{UserID: 2, ChannelID: 5, Message: "他の人", RemindAt: at})
	if _, err := s.ForgetPerson(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListReminders(ctx, 1, true); len(l) != 0 {
		t.Error("忘れてでリマインダーが残った")
	}
	if l, _ := s.ListReminders(ctx, 2, true); len(l) != 1 {
		t.Error("他の人のリマインダーが消えた")
	}
	// 編集すると、その日の要約が消える
	jst := time.FixedZone("JST", 9*3600)
	day := time.Date(2026, 11, 20, 12, 0, 0, 0, jst)
	_ = s.UpsertMessage(ctx, store.Message{ID: 500, ChannelID: 7, Kind: "guild", AuthorID: 1, AuthorName: "a", Content: "電話は090…", CreatedAt: day, Public: true})
	_ = s.SaveSummary(ctx, store.Summary{ChannelID: 7, Day: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Content: "- 電話の話", MsgCount: 1})
	_ = s.SaveSummary(ctx, store.Summary{ChannelID: 8, Day: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Content: "- 別のチャンネル", MsgCount: 1})
	if err := s.UpdateMessage(ctx, 500, "（編集して消した）", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.SearchSummaries(ctx, "", 10)
	if len(got) != 1 || got[0].ChannelID != 8 {
		t.Errorf("編集したメッセージの日の要約だけが消える: %+v", got)
	}
	// 配信に失敗したまま7日たったリマインダーは消える
	id, _ := s.AddReminder(ctx, store.Reminder{UserID: 3, ChannelID: 5, Message: "古い失敗", RemindAt: time.Now().Add(-time.Hour)})
	for i := 0; i < 3; i++ {
		rs, _ := s.ClaimDueReminders(ctx, time.Now(), 10)
		if len(rs) == 1 {
			_ = s.FinishReminder(ctx, rs[0].ID, false)
		}
	}
	_ = id
	if _, err := s.ClaimDueReminders(ctx, time.Now().Add(8*24*time.Hour), 10); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from agent.reminders where user_id = 3`).Scan(&n); err != nil || n != 0 {
		t.Errorf("7日たった失敗が残った: %d %v", n, err)
	}
}

func TestRecentPublicMessagesExcludesPrivateDMBotAndShort(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	at := time.Now()
	add := func(id int64, kind, content string, bot, pub bool) {
		_ = s.UpsertMessage(ctx, store.Message{ID: id, ChannelID: 1, Kind: kind, AuthorID: 1, AuthorName: "a", Content: content, CreatedAt: at, IsBot: bot, Public: pub})
	}
	add(1, "guild", "公開の長めの発言です", false, true)
	add(2, "guild", "非公開の長めの発言です", false, false)
	add(3, "dm", "DMの長めの発言です", false, true)
	add(4, "guild", "Botの長めの発言です", true, true)
	add(5, "guild", "短い", false, true)
	got, err := s.RecentPublicMessages(ctx, 10)
	if err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Errorf("%+v %v", got, err)
	}
}

// DM由来のデータだけが消え、サーバーの通常のデータは残る。2回目は何も消さない（冪等）。
func TestPurgeDMDataRemovesOnlyDMOrigin(t *testing.T) {
	s, pool := newStore(t)
	ctx := context.Background()
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO messages (message_id, channel_id, kind, author_id, content, created_at) VALUES (1,10,'guild',7,'公開',now()),(2,99,'dm',7,'DM',now()),(3,99,'dm',0,'DM返信',now())`)
	exec(`INSERT INTO notes (subject_user_id, content, private, source_channel_id) VALUES (7,'サーバーのメモ',false,10),(7,'DMのメモ',true,99),(7,'DMチャンネル由来',false,99)`)
	exec(`INSERT INTO reminders (user_id, channel_id, message, remind_at, private) VALUES (7,10,'公開',now()+interval '1 day',false),(7,99,'私事',now()+interval '1 day',true)`)
	exec(`INSERT INTO summaries (channel_id, day, content, msg_count) VALUES (10,'2026-01-01','x',3),(99,'2026-01-01','y',3)`)
	r, err := s.PurgeDMData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.Messages != 2 || r.Notes != 2 || r.Reminders != 1 || r.Summaries != 1 {
		t.Errorf("削除件数: %+v", r)
	}
	count := func(q string) int {
		var n int
		if err := pool.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(`SELECT count(*) FROM messages`) != 1 || count(`SELECT count(*) FROM notes`) != 1 || count(`SELECT count(*) FROM reminders`) != 1 || count(`SELECT count(*) FROM summaries`) != 1 {
		t.Error("サーバーのデータまで消えた、または残った")
	}
	if r2, _ := s.PurgeDMData(ctx); (r2 != store.PurgeResult{}) {
		t.Errorf("冪等でない: %+v", r2)
	}
}

func TestToolAuditAndDenials(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	s.AuditTool(ctx, 7, 10, "remind", true)
	s.AuditTool(ctx, 7, 10, "remind", false)
	n, err := s.ToolDenials(ctx, time.Now().Add(-time.Minute))
	if err != nil || n != 1 {
		t.Errorf("%d %v", n, err)
	}
	if err := s.Maintain(ctx, time.Now().Add(200*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ToolDenials(ctx, time.Now().Add(-time.Minute)); n != 0 {
		t.Error("保持期間を過ぎた監査ログが残った")
	}
}

// 想起の素材は、公開チャンネルのBot以外の発言だけ（非公開・DM・Botを返さない。前後の文脈も同じ）。
func TestRecallSourceOnlyPublic(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	mk := func(id int64, content string, mut func(*store.Message)) {
		m := msg(id, content)
		if mut != nil {
			mut(&m)
		}
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	mk(1, "展示のポスター案、前の方向でいく", nil)
	mk(2, "ポスター案の秘密の相談（非公開）", func(m *store.Message) { m.Public = false })
	mk(3, "ポスター案はBotの発言", func(m *store.Message) { m.IsBot = true })
	mk(4, "ポスター案のDM", func(m *store.Message) { m.Kind = "dm"; m.Public = false })
	mk(5, "じゃあ印刷は来週", nil)
	src := store.RecallSource{S: s}
	hits, err := src.FindByTerm(ctx, "ポスター案", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != 1 {
		t.Fatalf("公開のBot以外の1件だけのはず: %+v %v", hits, err)
	}
	around, err := src.Around(ctx, hits[0], 1, 1)
	if err != nil || len(around) != 1 || around[0].ID != 5 {
		t.Fatalf("前後は公開のBot以外だけ（後の1件）: %+v %v", around, err)
	}
}

// 知識: 同じ主題の新しい決定が古い知識を失効させ（履歴を残し）、出典の要約が消えると知識も消えて、古い知識が有効に戻る。
func TestKnowledgeSupersedeAndSourceDeletion(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	d1 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	add := func(body string, day time.Time) {
		ok, err := s.AddKnowledge(ctx, store.Knowledge{Kind: "decision", Subject: "展示の締切", Body: body, ValidFrom: day, SourceCh: 10, SourceDay: day})
		if err != nil || !ok {
			t.Fatalf("追加: %v %v", ok, err)
		}
	}
	add("12月1日", d1)
	if ok, _ := s.AddKnowledge(ctx, store.Knowledge{Kind: "decision", Subject: "展示の締切", Body: "12月1日", ValidFrom: d1, SourceCh: 10, SourceDay: d1}); ok {
		t.Fatal("同じ本文は重複として追加しない")
	}
	add("12月10日に延期", d2)
	got, err := s.SearchKnowledge(ctx, []string{"締切"}, 5)
	if err != nil || len(got) != 1 || got[0].Body != "12月10日に延期" || got[0].Prev == nil || got[0].Prev.Body != "12月1日" {
		t.Fatalf("有効なのは新しいほうだけ・前の知識がPrevに: %+v %v", got, err)
	}
	// 推測は事実を置き換えない
	if _, err := s.AddKnowledge(ctx, store.Knowledge{Kind: "hypothesis", Subject: "展示の締切", Body: "さらに延びるかも", Confidence: 1, ValidFrom: d2, SourceCh: 10, SourceDay: d2}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SearchKnowledge(ctx, []string{"締切"}, 5); len(got) != 2 {
		t.Fatalf("決定と推測が並ぶ: %+v", got)
	}
	// 出典（10日の発言）が消えたら、その日を出典とする知識が消え、古い知識が有効に戻る
	m := msg(900, "延期の話")
	m.CreatedAt = d2.Add(12 * time.Hour)
	if err := s.UpsertMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteMessages(ctx, 900); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SearchKnowledge(ctx, []string{"締切"}, 5)
	if len(got) != 1 || got[0].Body != "12月1日" {
		t.Fatalf("出典の削除で新しい知識は消え、古い知識が戻る: %+v", got)
	}
}

// 振り返りの集計と、続報が止まっている知識の検出。
func TestReflectionStatsAndStaleKnowledge(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	post := func(id int64, bot bool, author int64, at time.Time, content string) {
		m := msg(id, content)
		m.IsBot, m.AuthorID, m.CreatedAt = bot, author, at
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	post(1, true, 99, base, "独り言1") // 30分後に人の発言 → 反応あり
	post(2, false, 7, base.Add(30*time.Minute), "それな")
	post(3, true, 99, base.Add(5*time.Hour), "独り言2") // 無視された
	post(4, false, 7, base.Add(9*time.Hour), "別の話")  // 60分より後
	posts, answered, err := s.ReflectionStats(ctx, 10, 99, base.Add(-time.Hour), base.Add(24*time.Hour))
	if err != nil || posts != 2 || answered != 1 {
		t.Fatalf("2回中1回反応: %d/%d %v", answered, posts, err)
	}
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	d := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	add := func(kind, subj string, days int) {
		if _, err := s.AddKnowledge(ctx, store.Knowledge{Kind: kind, Subject: subj, Body: subj + "の話", ValidFrom: d(days), SourceCh: 10, SourceDay: d(days)}); err != nil {
			t.Fatal(err)
		}
	}
	add("commitment", "展示ポスター", 14) // 最近出てこない → stale
	add("commitment", "合宿の予約", 14)  // 直近に主題が出る → stale でない
	add("topic", "できたて", 2)         // 7日未満 → 対象外
	add("fact", "事実は対象外", 14)
	post(10, false, 7, now.AddDate(0, 0, -2), "合宿の予約どうなった？")
	got, err := s.StaleKnowledge(ctx, now, 5)
	if err != nil || len(got) != 1 || got[0].Subject != "展示ポスター" {
		t.Fatalf("止まっているのは展示ポスターだけ: %+v %v", got, err)
	}
}

// 本人についてのノートの一覧（/nul memory）: 他人のノート・一般のメモは含まれず、未通知のリマインダーの件数が返る。
func TestListUserNotes(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	mine, other := int64(7), int64(8)
	for _, n := range []store.Note{{SubjectUserID: &mine, Content: "猫が好き"}, {SubjectUserID: &other, Content: "犬が好き"}, {Content: "一般のメモ"}} {
		if _, err := s.AddNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	notes, rem, err := s.ListUserNotes(ctx, mine, 10)
	if err != nil || len(notes) != 1 || notes[0].Content != "猫が好き" || rem != 0 {
		t.Fatalf("自分のノートだけ: %+v %d %v", notes, rem, err)
	}
	if ok, _ := s.ForgetNote(ctx, notes[0].ID, other); ok {
		t.Fatal("他人のIDではノートを消せない")
	}
}

// 未回答の質問の材料: 公開チャンネルの発言だけ（Botの返事は含む。非公開・DMは含まない）。期間より古いものは含まない。
func TestPublicMessagesSince(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	now := time.Now()
	mk := func(id int64, ago time.Duration, mut func(*store.Message)) {
		m := msg(id, "メッセージ")
		m.CreatedAt = now.Add(-ago)
		if mut != nil {
			mut(&m)
		}
		if err := s.UpsertMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	mk(1, time.Hour, nil)
	mk(2, 2*time.Hour, func(m *store.Message) { m.Public = false })
	mk(3, 3*time.Hour, func(m *store.Message) { m.IsBot = true })
	mk(4, 4*time.Hour, func(m *store.Message) { m.Kind = "dm"; m.Public = false })
	mk(5, 200*time.Hour, nil)
	got, err := s.PublicMessagesSince(ctx, now.Add(-72*time.Hour), 100)
	if err != nil || len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("公開の1と3だけのはず: %+v %v", got, err)
	}
}

// 会話の記憶: ぬるの返事の直前の人の発言を往復として取る（公開のみ・DM/非公開/別チャンネル/古い発言は取らない）。忘れる・発言の削除で消える。
func TestPersonMemoryConversationsAndForgetting(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 3, 0, 0, 0, time.UTC)
	const bot = int64(99)
	add := func(id, ch int64, kind string, author int64, content string, isBot, pub bool, min int) {
		t.Helper()
		if err := s.UpsertMessage(ctx, store.Message{ID: id, ChannelID: ch, Kind: kind, AuthorID: author, AuthorName: "n", Content: content, CreatedAt: at.Add(time.Duration(min) * time.Minute), IsBot: isBot, Public: pub}); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 10, "guild", 7, "Unityのビルドが通らない", false, true, 0)
	add(2, 10, "guild", bot, "ログを見せて", true, true, 1)
	add(3, 11, "guild", 8, "非公開の相談", false, false, 0)
	add(4, 11, "guild", bot, "非公開への返事", true, false, 1)
	add(5, 12, "dm", 9, "DMの話", false, false, 0)
	add(6, 12, "dm", bot, "DMの返事", true, false, 1)
	add(7, 13, "guild", 10, "ずっと前の発言", false, true, 0)
	add(8, 13, "guild", bot, "20分後の独り言", true, true, 20)
	turns, err := s.PublicConversationsBetween(ctx, bot, at.Add(-time.Hour), at.Add(time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].UserID != 7 || turns[0].Reply != "ログを見せて" {
		t.Fatalf("公開の往復だけ: %+v", turns)
	}
	if err := s.SavePersonMemory(ctx, 7, "- Unityの話", at); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePersonMemory(ctx, 7, "- Unityの話（更新）", at); err != nil {
		t.Fatal(err)
	}
	if m, ok, _ := s.GetPersonMemory(ctx, 7); !ok || m != "- Unityの話（更新）" {
		t.Fatalf("更新: %q %v", m, ok)
	}
	_ = s.SavePersonMemory(ctx, 8, "- 別の人", at)
	// 発言を消すと、その人の記憶が消える（他の人は残る）
	if _, err := s.DeleteMessages(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetPersonMemory(ctx, 7); ok {
		t.Error("発言の削除で記憶が残った")
	}
	if _, ok, _ := s.GetPersonMemory(ctx, 8); !ok {
		t.Error("他の人の記憶が消えた")
	}
	if _, err := s.ForgetPerson(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetPersonMemory(ctx, 8); ok {
		t.Error("忘れてで記憶が残った")
	}
}

// 本人の公開発言だけ（DM・非公開・Bot・他人・古い発言は含まない）。
func TestPublicMessagesByAuthor(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	now := time.Now()
	add := func(id int64, kind string, author int64, bot, pub bool, ago time.Duration) {
		_ = s.UpsertMessage(ctx, store.Message{ID: id, ChannelID: 1, Kind: kind, AuthorID: author, AuthorName: "n", Content: "本文", CreatedAt: now.Add(-ago), IsBot: bot, Public: pub})
	}
	add(1, "guild", 7, false, true, time.Hour)
	add(2, "guild", 7, false, false, time.Hour)
	add(3, "dm", 7, false, true, time.Hour)
	add(4, "guild", 8, false, true, time.Hour)
	add(5, "guild", 7, true, true, time.Hour)
	add(6, "guild", 7, false, true, 40*24*time.Hour)
	got, err := s.PublicMessagesByAuthor(ctx, 7, now.AddDate(0, 0, -14), 10)
	if err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("本人の公開発言だけ: %+v %v", got, err)
	}
}
