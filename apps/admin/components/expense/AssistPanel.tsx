"use client";

import { useRef, useState } from "react";

import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { ASSIST_MAX_CHARS, assistDraft, assistErrorText, chatProblem, fieldLabel, type AssistProduct, type ChatMsg } from "@/lib/assets";
import type { ExpenseRequest, ProductHint } from "@/lib/expense";

/**
 * 「ぬるに相談」パネル。対話で申請の下書きを整える。
 * - AIが更新できるのは下書きの項目だけ。結果は draft としてフォームに反映し、変わった項目を目立たせる（画面で確認し、直接直せる）
 * - 規則の注意（hints）は指摘であって禁止ではない。最終判断は管理者
 * - 「申請する」は利用者が押す。会話はサーバーに保存されない（この画面の中だけ）
 */
export default function AssistPanel({ ensureSaved, product, onDraft }: {
  /** 現在のフォームを下書きとして保存し、申請IDを返す（会話の前に、直した内容をサーバーへ渡すため） */
  ensureSaved: () => Promise<string>;
  /** 直前に読み取った商品情報（あれば） */
  product: AssistProduct | null;
  onDraft: (draft: ExpenseRequest, changed: string[]) => void;
}) {
  const [msgs, setMsgs] = useState<ChatMsg[]>([]);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [off, setOff] = useState(false);
  const [last, setLast] = useState<{ changed: string[]; notes: string[]; hints: ProductHint[] } | null>(null);
  const log = useRef<HTMLDivElement>(null);

  if (off) {
    return <p className="hint" data-testid="assist-off">AI補助はまだ使えません。下の入力欄に、手で入力して申請できます。</p>;
  }

  async function send() {
    if (busy) return;
    const problem = chatProblem(msgs, text);
    if (problem) return setError(problem);
    const next: ChatMsg[] = [...msgs, { role: "user", text: text.trim() }];
    setBusy(true);
    setError("");
    try {
      const id = await ensureSaved();
      const r = await assistDraft(id, next, product ?? undefined);
      setMsgs([...next, ...(r.reply ? [{ role: "assistant" as const, text: r.reply }] : [])]);
      setText("");
      const changed = r.changed ?? [];
      setLast({ changed, notes: r.notes ?? [], hints: r.hints ?? [] });
      onDraft(r.draft, changed);
      setTimeout(() => log.current?.scrollTo({ top: log.current.scrollHeight }), 0);
    } catch (e) {
      const a = assistErrorText(e);
      if (a.disabled) return setOff(true);
      setError(a.text);
    } finally {
      setBusy(false);
    }
  }
  const reset = () => { setMsgs([]); setLast(null); setError(""); };
  const tooLong = chatProblem(msgs, "x")?.startsWith("会話が長く");

  return (
    <section className="assist panel" aria-labelledby="assist-title" data-testid="assist-panel">
      <h2 id="assist-title">ぬるに相談</h2>
      <p className="hint">何を買いたいかを伝えると、ぬるが申請の下書きを整えます。<strong>申請するのは、あなたです。</strong>ぬるは申請の確定・承認はできません。内容は画面で確認して、直接直せます。</p>
      <div className="assist-log" ref={log} role="log" aria-live="polite" aria-label="ぬるとの会話" data-testid="assist-log">
        {msgs.length === 0 && <p className="hint">例:「展示用にHDMIケーブルを2本、1,280円で買いたい。理由も書いて」</p>}
        {msgs.map((m, i) => <p key={i} className={`assist-msg ${m.role}`} data-role={m.role}>{m.text}</p>)}
        {busy && <p className="assist-msg assistant" aria-busy="true">考えています…</p>}
      </div>
      {last && last.changed.length > 0 && (
        <p className="assist-changed" data-testid="assist-changed">
          <span className="hint">変更した項目:</span>{last.changed.map((k) => <Badge key={k} tone="info" icon="✎">{fieldLabel(k)}</Badge>)}
          <span className="hint">フォームで確認してください。</span>
        </p>
      )}
      {last && last.notes.length > 0 && (
        <div data-testid="assist-notes"><p className="hint"><strong>反映できなかったこと</strong></p><ul className="assist-notes">{last.notes.map((n, i) => <li key={i}>{n}</li>)}</ul></div>
      )}
      {last && last.hints.length > 0 && (
        <div>
          <ul className="expense-hints" aria-label="規則の注意" data-testid="assist-hints">
            {last.hints.map((h) => <li key={h.ruleId}><strong>確認してください</strong> 「{h.name}」: {h.description}</li>)}
          </ul>
          <p className="hint">これは注意の呼びかけで、禁止ではありません。申請はできます。可否は管理者が判断します。</p>
        </div>
      )}
      {error && <Notice kind="error">{error}</Notice>}
      <div className="assist-input">
        <label htmlFor="assist-text" className="visually-hidden">ぬるへのメッセージ</label>
        <textarea id="assist-text" className="input" rows={3} maxLength={ASSIST_MAX_CHARS} placeholder="ぬるに伝えること" value={text} disabled={busy || Boolean(tooLong)} onChange={(e) => setText(e.target.value)} />
        <p className="hint">{text.length} / {ASSIST_MAX_CHARS}文字・会話は最大12件まで。会話の内容は保存されません。</p>
        <div className="expense-actions">
          <Button fullWidth={false} disabled={busy || !text.trim() || Boolean(tooLong)} onClick={() => void send()}>{busy ? "送信しています…" : "ぬるに送る"}</Button>
          {msgs.length > 0 && <Button variant="default" fullWidth={false} disabled={busy} onClick={reset}>新しい会話にする</Button>}
        </div>
        {tooLong && <p className="hint" data-testid="assist-toolong">会話が長くなりました。「新しい会話にする」を押して、続きを相談してください（フォームの内容は残ります）。</p>}
      </div>
    </section>
  );
}
