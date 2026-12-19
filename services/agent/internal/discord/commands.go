package discord

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nu-digital/nu_app/services/agent/internal/control"
	"github.com/nu-digital/nu_app/services/agent/internal/store"
)

// MemberMemory は、本人が自分についての記憶を見る・消すための口（store.Store が満たす。試験では偽物）。
type MemberMemory interface {
	ListUserNotes(ctx context.Context, userID int64, limit int) ([]store.Note, int, error)
	ForgetNote(ctx context.Context, id, subjectUserID int64) (bool, error)
	ForgetPerson(ctx context.Context, userID int64) (int64, error)
}

// Commander は /nul コマンド（stop・quiet・resume・status）の中身。Adminロールの人だけ。Discordの権限ではなく、ここで検査する。
type Commander struct {
	Ctl       *control.Controller
	AdminRole string
	// Status は /nul status の本文（状態・記録・取り込みの進み。予算はP1-3で追加）
	Status func(ctx context.Context) (string, error)
	// Memory は /nul memory など、メンバー全員が自分の記憶を見る・消すコマンドの中身。nilなら使えない。
	Memory MemberMemory
}

// IsMemberCommand は、Adminロールが要らない（誰でも自分についてだけ使える）サブコマンドか。
func IsMemberCommand(sub string) bool {
	return sub == "memory" || sub == "forget_note" || sub == "forget_all"
}

const maxShownNotes = 15

// HandleMember は、メンバー本人が**自分についての記憶だけ**を見る・消すコマンド。対象は常に実行した本人（他人のIDは受け取らない）。
// 返すのは実行した本人にだけ見える本文。
func (c *Commander) HandleMember(ctx context.Context, sub string, userID int64, noteID int64) string {
	if c.Memory == nil {
		return "いまは使えません。"
	}
	switch sub {
	case "memory":
		notes, rem, err := c.Memory.ListUserNotes(ctx, userID, maxShownNotes)
		if err != nil {
			return "読み出せませんでした。あとでもう一度試してください。"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "**ぬるが覚えている、あなたについてのメモ**（%d件を表示。未通知のリマインダー %d件）\n", len(notes), rem)
		if len(notes) == 0 {
			b.WriteString("（ありません）\n")
		}
		for _, n := range notes {
			t := n.Content
			if r := []rune(t); len(r) > 120 {
				t = string(r[:120]) + "…"
			}
			fmt.Fprintf(&b, "`#%d` %s　%s\n", n.ID, n.CreatedAt.In(jstLoc).Format("2006-01-02"), t)
		}
		// 毎晩育てる「会話の記憶」（公開チャンネルでのぬるとの会話から作ったメモ）。読み出せる実装のときだけ見せる
		if pm, ok := c.Memory.(interface {
			GetPersonMemory(ctx context.Context, userID int64) (string, bool, error)
		}); ok {
			if m, found, err := pm.GetPersonMemory(ctx, userID); err == nil && found {
				if r := []rune(m); len(r) > 600 {
					m = string(r[:600]) + "…"
				}
				b.WriteString("\n**会話の記憶**（公開チャンネルでのぬるとの会話から、毎晩自動で作るメモ）\n" + m + "\n")
			}
		}
		b.WriteString("\n1件消す: `/nul forget_note id:<番号>`　全部消す: `/nul forget_all`（メモと会話の記憶とリマインダーと親密度。元に戻せません）\n")
		b.WriteString("※公開チャンネルの発言ログ自体は記録として残ります。記録・保持・削除の説明は docs/NUL_MEMBER_GUIDE.md。")
		return b.String()
	case "forget_note":
		if noteID <= 0 {
			return "消すメモの番号（`/nul memory` で分かる #番号）を指定してください。"
		}
		ok, err := c.Memory.ForgetNote(ctx, noteID, userID)
		switch {
		case err != nil:
			return "消せませんでした。あとでもう一度試してください。"
		case !ok:
			return "その番号の、あなたについてのメモは見つかりませんでした。"
		}
		return "消しました。"
	case "forget_all":
		n, err := c.Memory.ForgetPerson(ctx, userID)
		if err != nil {
			return "消せませんでした。あとでもう一度試してください。"
		}
		return fmt.Sprintf("あなたについてのメモ（%d件）・会話の記憶・リマインダー・親密度を全部消しました。公開チャンネルの発言ログ自体は残りますが、そこから私が新しく覚えることはありません。", n)
	}
	return "不明なコマンドです。"
}

var jstLoc = time.FixedZone("JST", 9*3600)

// Handle は sub（stop|quiet|resume|status）を実行し、本人にだけ見える返信の本文を返す。
func (c *Commander) Handle(ctx context.Context, sub string, memberRoles []string) string {
	if !control.MayControl(memberRoles, c.AdminRole) {
		return "このコマンドは、Adminロールの人だけが使えます。"
	}
	switch sub {
	case "stop":
		return c.set(ctx, control.Stopped, "全停止しました。呼ばれても応答せず、自分からも投稿しません（記録は続けます）。再開は /nul resume。")
	case "quiet":
		return c.set(ctx, control.Quiet, "timesを含めて、自分からの投稿をやめました。呼ばれたら応答します。元に戻すのは /nul resume。")
	case "resume":
		return c.set(ctx, control.Running, "通常の動きに戻しました。")
	case "status":
		if c.Status == nil {
			return fmt.Sprintf("状態: %s", modeLabel(c.Ctl.Mode()))
		}
		s, err := c.Status(ctx)
		if err != nil {
			return "状態を取得できませんでした。"
		}
		return s
	}
	return "不明なコマンドです。"
}

func (c *Commander) set(ctx context.Context, m control.Mode, ok string) string {
	if err := c.Ctl.Set(ctx, m); err != nil {
		// 保存できなかったときは、状態は変わっていない（変わったと誤解させない）
		return "状態を保存できなかったため、変更していません。もう一度試してください。"
	}
	return ok
}

func modeLabel(m control.Mode) string {
	switch m {
	case control.Running:
		return "通常"
	case control.Quiet:
		return "静か（自発投稿なし）"
	case control.Stopped:
		return "全停止"
	}
	return string(m)
}

// FormatStatus は /nul status の標準の本文。
func FormatStatus(m control.Mode, messages int64, importChannels, importDone int, imported int64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "状態: %s\n", modeLabel(m))
	fmt.Fprintf(&b, "記録しているメッセージ: %d 件\n", messages)
	fmt.Fprintf(&b, "過去ログの取り込み: %d/%d チャンネル完了（取り込み済み %d 件）", importDone, importChannels, imported)
	return b.String()
}
