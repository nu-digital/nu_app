package discord

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Gateway はdiscordgoとの接続。受信したイベントを Recorder・Commander へ渡し、過去ログを History として読む。
// **ぬるが呼べるDiscordの操作は、ここに書いたものだけ**（読む・スラッシュコマンドへの返信）。送信・リアクション・削除などはP1-4以降に、
// 許可リストの関数としてこのパッケージへ足す（削除・BAN・キック・ロール／チャンネル／設定の変更は実装しない）。
type Gateway struct {
	s         *discordgo.Session
	guildID   string
	vis       visCache
	timesID   string // 自発投稿の送信先（設定した1チャンネルだけ）
	rec       *Recorder
	cmd       *Commander
	log       *slog.Logger
	connected atomic.Bool
	lastUp    atomic.Int64 // 最後に接続していた時刻（unix秒）
	// OnIncoming は、記録したメッセージを応答担当へ渡す（Open の前に設定する。nilなら応答しない）。
	OnIncoming func(ctx context.Context, in Incoming)
	// OnJoin は、サーバーに新しいメンバー（Bot以外）が入ったとき、その表示名で呼ばれる（nilなら何もしない）。
	OnJoin func(ctx context.Context, name string)
}

// NewGateway は接続の準備をする（まだ接続しない）。token は秘密（ログに出さない）。
func NewGateway(token string, guildID uint64, rec *Recorder, cmd *Commander, log *slog.Logger) (*Gateway, error) {
	s, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, errors.New("Discordのクライアントを作れません")
	}
	s.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildMessages |
		discordgo.IntentsGuildMessageReactions | discordgo.IntentsGuildMembers | discordgo.IntentMessageContent
	s.StateEnabled = true
	g := &Gateway{s: s, guildID: strconv.FormatUint(guildID, 10), rec: rec, cmd: cmd, log: log}
	s.AddHandler(g.onReady)
	s.AddHandler(g.onConnect)
	s.AddHandler(g.onDisconnect)
	s.AddHandler(g.onResumed)
	s.AddHandler(g.onMessageCreate)
	s.AddHandler(g.onMemberAdd)
	s.AddHandler(g.onMessageUpdate)
	s.AddHandler(g.onMessageDelete)
	s.AddHandler(g.onMessageDeleteBulk)
	s.AddHandler(g.onInteraction)
	return g, nil
}

// SetTimesChannel は自発投稿の送信先を固定する（Openの前に1回）。
func (g *Gateway) SetTimesChannel(id uint64) { g.timesID = strconv.FormatUint(id, 10) }

// Open はDiscordへ接続する。
func (g *Gateway) Open() error {
	if err := g.s.Open(); err != nil {
		return errors.New("Discordに接続できません（tokenとIntentsの設定を確認してください）")
	}
	return nil
}

// BotUserID はぬる自身のユーザーID（接続後）。
func (g *Gateway) BotUserID() int64 {
	if g.s.State != nil && g.s.State.User != nil {
		return atoi(g.s.State.User.ID)
	}
	return 0
}

func (g *Gateway) Close() { _ = g.s.Close() }

// Connected は、いま接続しているか。Down は、切断が続いている時間（接続中は0）。
func (g *Gateway) Connected() bool { return g.connected.Load() }
func (g *Gateway) Down() time.Duration {
	if g.connected.Load() {
		return 0
	}
	return time.Since(time.Unix(g.lastUp.Load(), 0))
}

func (g *Gateway) markUp() { g.connected.Store(true); g.lastUp.Store(time.Now().Unix()) }

func (g *Gateway) onConnect(*discordgo.Session, *discordgo.Connect)       { g.markUp() }
func (g *Gateway) onResumed(*discordgo.Session, *discordgo.Resumed)       { g.markUp() }
func (g *Gateway) onDisconnect(*discordgo.Session, *discordgo.Disconnect) { g.connected.Store(false) }

func (g *Gateway) onReady(s *discordgo.Session, r *discordgo.Ready) {
	g.markUp()
	cmds := []*discordgo.ApplicationCommand{{
		Name:        "nul",
		Description: "ぬるの管理（stop・quiet・resume・statusはAdminロールのみ。memory系は誰でも自分の分だけ）",
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "stop", Description: "全停止（応答も自発投稿もしない）"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "quiet", Description: "timesを含め、自分からは投稿しない"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "resume", Description: "通常に戻す"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "status", Description: "状態を見る"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "memory", Description: "ぬるが覚えている、あなたについてのメモを見る（自分にだけ表示）"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "forget_note", Description: "あなたについてのメモを1件消す", Options: []*discordgo.ApplicationCommandOption{
				{Type: discordgo.ApplicationCommandOptionInteger, Name: "id", Description: "/nul memory で分かる番号", Required: true, MinValue: func() *float64 { v := 1.0; return &v }()},
			}},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "forget_all", Description: "あなたについてのメモ・リマインダー・親密度を全部消す"},
		},
	}}
	if _, err := s.ApplicationCommandBulkOverwrite(r.Application.ID, g.guildID, cmds); err != nil {
		g.log.Error("スラッシュコマンドを登録できません")
		return
	}
	g.log.Info("Discordに接続しました", "guild", g.guildID)
}

// ---- メッセージの記録 ----

func (g *Gateway) onMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
	msg, ok := g.convert(m.Message)
	if !ok {
		return
	}
	g.rec.OnCreate(context.Background(), msg)
	if g.OnIncoming == nil {
		return
	}
	me := ""
	if s.State != nil && s.State.User != nil {
		me = s.State.User.ID
	}
	in := Incoming{Msg: msg, IsBotAuthored: m.Author.Bot}
	for _, u := range m.Mentions {
		if u.ID == me {
			in.MentionsBot = true
		}
	}
	if m.ReferencedMessage != nil && m.ReferencedMessage.Author != nil && m.ReferencedMessage.Author.ID == me {
		in.RepliesToBot = true
	}
	// 応答は時間がかかる。受信のgoroutineを塞がない（失敗・停止はresponder側で扱う）
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		g.OnIncoming(ctx, in)
	}()
}

func (g *Gateway) onMemberAdd(s *discordgo.Session, m *discordgo.GuildMemberAdd) {
	if g.OnJoin == nil || m.Member == nil || m.User == nil || m.User.Bot || m.GuildID != g.guildID {
		return
	}
	name := m.Nick
	if name == "" {
		name = m.User.GlobalName
	}
	if name == "" {
		name = m.User.Username
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		g.OnJoin(ctx, name)
	}()
}

func (g *Gateway) onMessageUpdate(s *discordgo.Session, m *discordgo.MessageUpdate) {
	if msg, ok := g.convert(m.Message); ok {
		g.rec.OnUpdate(context.Background(), msg)
	}
}

func (g *Gateway) onMessageDelete(s *discordgo.Session, m *discordgo.MessageDelete) {
	if id, err := strconv.ParseInt(m.ID, 10, 64); err == nil {
		g.rec.OnDelete(context.Background(), id)
	}
}

func (g *Gateway) onMessageDeleteBulk(s *discordgo.Session, m *discordgo.MessageDeleteBulk) {
	ids := make([]int64, 0, len(m.Messages))
	for _, x := range m.Messages {
		if id, err := strconv.ParseInt(x, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	g.rec.OnDelete(context.Background(), ids...)
}

// convert はdiscordgoのメッセージを Msg にする。対象サーバー以外（別のサーバー）とDMのメッセージは記録しない。
func (g *Gateway) convert(m *discordgo.Message) (Msg, bool) {
	if m == nil || m.Author == nil {
		return Msg{}, false
	}
	if m.GuildID != g.guildID {
		return Msg{}, false // 対象サーバー以外、およびDM（GuildIDが空）は記録も応答もしない（第3フェーズ P0）
	}
	parent, thread := g.threadParent(m.ChannelID)
	msg := ConvertMessage(m, parent, thread)
	msg.Public = m.GuildID != "" && g.channelPublic(m.ChannelID)
	return msg, true
}

// threadParent は、ChannelID がスレッドなら (親チャンネルID, スレッドID) を返す。
func (g *Gateway) threadParent(channelID string) (parent, thread string) {
	ch, err := g.s.State.Channel(channelID)
	if err != nil {
		ch, err = g.s.Channel(channelID)
		if err != nil {
			return "", ""
		}
	}
	if ch.IsThread() && ch.ParentID != "" {
		return ch.ParentID, ch.ID
	}
	return "", ""
}

// ConvertMessage はdiscordgoのメッセージを Msg にする（試験できるよう公開）。parent・thread はスレッドのときだけ。
func ConvertMessage(m *discordgo.Message, parent, thread string) Msg {
	atoi := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	out := Msg{ID: atoi(m.ID), ChannelID: atoi(m.ChannelID), GuildID: atoi(m.GuildID), AuthorID: atoi(m.Author.ID),
		AuthorName: displayName(m), IsBot: m.Author.Bot, Content: m.Content, CreatedAt: m.Timestamp}
	if parent != "" {
		out.ChannelID = atoi(parent)
		t := atoi(thread)
		out.ThreadID = &t
	}
	if m.EditedTimestamp != nil {
		e := *m.EditedTimestamp
		out.EditedAt = &e
	}
	for _, a := range m.Attachments {
		out.Attachments = append(out.Attachments, Attachment{ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, Size: a.Size, URL: a.URL})
	}
	return out
}

func displayName(m *discordgo.Message) string {
	if m.Member != nil && m.Member.Nick != "" {
		return m.Member.Nick
	}
	if m.Author.GlobalName != "" {
		return m.Author.GlobalName
	}
	return m.Author.Username
}

// ---- スラッシュコマンド ----

func (g *Gateway) onInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand || i.ApplicationCommandData().Name != "nul" {
		return
	}
	if i.GuildID != g.guildID || i.Member == nil { // DM・ほかのサーバーからのコマンドは受けない
		return
	}
	var roles []string
	if i.Member != nil {
		roles = i.Member.Roles
	}
	sub := ""
	if opts := i.ApplicationCommandData().Options; len(opts) > 0 {
		sub = opts[0].Name
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if i.Member != nil && i.Member.User != nil { // 誰が操作したかの記録（IDだけ。本文は無い）
		g.log.Info("/nulコマンド", "user", i.Member.User.ID, "sub", sub)
	}
	var reply string
	if IsMemberCommand(sub) { // 誰でも使える。対象は常に実行した本人（Discordが保証するインタラクションのユーザー）
		uid, _ := strconv.ParseInt(i.Member.User.ID, 10, 64)
		var noteID int64
		if opts := i.ApplicationCommandData().Options; len(opts) > 0 {
			for _, o := range opts[0].Options {
				if o.Name == "id" {
					noteID = o.IntValue()
				}
			}
		}
		if uid == 0 {
			reply = "いまは使えません。"
		} else {
			reply = g.cmd.HandleMember(ctx, sub, uid, noteID)
		}
	} else {
		reply = g.cmd.Handle(ctx, sub, roles)
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: reply, Flags: discordgo.MessageFlagsEphemeral}, // 実行した本人にだけ見える
	})
}

// ---- 過去ログの読み取り（History） ----

// HistoryReader は discordgo で History を実装する。
type HistoryReader struct{ g *Gateway }

func (g *Gateway) History() *HistoryReader { return &HistoryReader{g: g} }

func (h *HistoryReader) Channels(ctx context.Context, guildID int64) ([]Channel, error) {
	gid := strconv.FormatInt(guildID, 10)
	chans, err := h.g.s.GuildChannels(gid, discordgo.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	var out []Channel
	var parents []string
	base, baseOK := h.g.everyoneBase()
	public := map[string]bool{} // 親チャンネルID → 公開か（取れなければ非公開）
	for _, c := range chans {
		public[c.ID] = baseOK && ViewableByEveryone(base, overwritesOf(c), h.g.guildID)
		switch c.Type {
		case discordgo.ChannelTypeGuildText, discordgo.ChannelTypeGuildNews:
			out = append(out, Channel{ID: atoi(c.ID), Name: c.Name, Public: public[c.ID]})
			parents = append(parents, c.ID)
		case discordgo.ChannelTypeGuildForum:
			parents = append(parents, c.ID) // フォーラム自体にはメッセージが無い。投稿（スレッド）を取る
		}
	}
	active, err := h.g.s.GuildThreadsActive(gid, discordgo.WithContext(ctx))
	if err == nil {
		for _, t := range active.Threads {
			out = append(out, Channel{ID: atoi(t.ID), ParentID: atoi(t.ParentID), Name: t.Name, IsThread: true,
				Public: public[t.ParentID] && t.Type != discordgo.ChannelTypeGuildPrivateThread})
		}
	}
	for _, p := range parents { // アーカイブ済みの公開スレッド
		var before *time.Time
		for {
			list, err := h.g.s.ThreadsArchived(p, before, 100, discordgo.WithContext(ctx))
			if err != nil || list == nil || len(list.Threads) == 0 {
				break
			}
			for _, t := range list.Threads {
				out = append(out, Channel{ID: atoi(t.ID), ParentID: atoi(t.ParentID), Name: t.Name, IsThread: true, Public: public[t.ParentID]})
				if t.ThreadMetadata != nil {
					ts := t.ThreadMetadata.ArchiveTimestamp
					before = &ts
				}
			}
			if !list.HasMore || before == nil {
				break
			}
		}
	}
	return out, nil
}

func (h *HistoryReader) MessagesBefore(ctx context.Context, ch Channel, beforeID int64, limit int) ([]Msg, error) {
	before := ""
	if beforeID != 0 {
		before = strconv.FormatInt(beforeID, 10)
	}
	ms, err := h.g.s.ChannelMessages(strconv.FormatInt(ch.ID, 10), limit, before, "", "", discordgo.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]Msg, 0, len(ms))
	for _, m := range ms {
		if m == nil || m.Author == nil {
			continue
		}
		m.GuildID = h.g.guildID // 履歴の取得ではGuildIDが入らないことがある
		parent, thread := "", ""
		if ch.IsThread {
			parent, thread = strconv.FormatInt(ch.ParentID, 10), strconv.FormatInt(ch.ID, 10)
		}
		cm := ConvertMessage(m, parent, thread)
		cm.Public = ch.Public
		out = append(out, cm)
	}
	return out, nil
}

func atoi(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
