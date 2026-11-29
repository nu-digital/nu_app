"use client";

import { useState } from "react";

import MediaImg from "@/components/MediaImg";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import TextField from "@/components/ui/TextField";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { clearRequestImage, httpUrlProblem, imageErrorText, saveRequestImage } from "@/lib/expense-ops";
import type { ExpenseRequest } from "@/lib/expense";

const safeHref = (u: string) => (/^https?:\/\//i.test(u) ? u : "");

/** 保存の共通処理（画面の複数箇所から使う）。失敗は分かりやすい文言にして投げ直す。 */
export async function saveImageWithMessage(id: string, input: { sourceUrl: string; pageUrl?: string; note?: string }) {
  try {
    return await saveRequestImage(id, input);
  } catch (e) {
    throw new Error(imageErrorText(e) ?? describe(e));
  }
}

/**
 * 購入申請の商品画像（申請者本人・管理者）。画像は元のサイトではなく、サーバーに保存したコピーを表示する。
 * 画像のURLを入れて保存／差し替え、削除ができる。権限はAPIが決める（画面は案内）。
 */
export default function RequestImage({ request, candidate, readOnly, onChanged }: { request: ExpenseRequest; candidate?: string; readOnly?: boolean; onChanged: () => void }) {
  const toast = useToast();
  const [url, setUrl] = useState("");
  const [note, setNote] = useState("");
  const [open, setOpen] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [del, setDel] = useState(false);
  const has = Boolean(request.imageMediaId);
  const source = request.imageSourceUrl ?? "";
  const href = safeHref(source);

  async function save(sourceUrl: string, n: string) {
    if (busy) return;
    const m = httpUrlProblem(sourceUrl);
    if (m) return setError(m);
    setBusy(true);
    setError("");
    try {
      await saveImageWithMessage(request.id, { sourceUrl: sourceUrl.trim(), ...(n.trim() ? { note: n.trim() } : {}) });
      setUrl("");
      setNote("");
      setOpen(false);
      toast("success", "商品画像を保存しました。");
      onChanged();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (busy) return;
    setBusy(true);
    setError("");
    setDel(false);
    try {
      await clearRequestImage(request.id);
      toast("success", "商品画像を外しました。");
      onChanged();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel request-image" aria-labelledby="img-title" data-testid="request-image">
      <h2 id="img-title">商品の画像</h2>
      {error && <Notice kind="error">{error}</Notice>}
      {has ? (
        <div className="request-image-view">
          <MediaImg id={request.imageMediaId!} className="request-image-img" alt="商品の画像（サーバーに保存したコピー）" />
          <div>
            {source && <p className="user-id" data-testid="image-source">出典: {href ? <a href={href} target="_blank" rel="noopener noreferrer">{source}</a> : source}</p>}
            {request.imageNote && <p className="user-id" data-testid="image-note">利用条件の扱い: {request.imageNote}</p>}
          </div>
        </div>
      ) : (
        <p className="hint" data-testid="image-none">商品の画像はまだ保存されていません。</p>
      )}
      <p className="hint">この画像は、元のサイトにつながっているのではなく、<strong>サーバーに保存したコピー</strong>です。権利者から求められたときは削除します。</p>

      {!readOnly && candidate && !has && (
        <div className="expense-actions" data-testid="image-candidate">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={`/api/v1/expense/product-image?url=${encodeURIComponent(candidate)}`} alt="商品URLから読み取った画像の候補" width={64} height={64} className="request-image-cand" />
          <Button fullWidth={false} disabled={busy} onClick={() => void save(candidate, "")}>この画像を保存する</Button>
        </div>
      )}

      {readOnly ? <p className="hint">取り消した申請の画像は変更できません。</p> : open ? (
        <form className="request-image-form" onSubmit={(e) => { e.preventDefault(); void save(url, note); }} noValidate>
          <TextField id="img-url" label="画像のURL（必須）" type="url" inputMode="url" maxLength={2000} placeholder="https://" value={url} onChange={(v: string) => setUrl(v)} />
          <TextField id="img-note" label="利用条件の扱い（任意）" maxLength={500} value={note} onChange={(v: string) => setNote(v)} />
          <p className="hint">JPEG・PNG・WebP・GIFの画像のURLを入れてください。サーバーが取得して保存します（ログインが必要なページや内部のアドレスは取得できません）。</p>
          <div className="expense-actions">
            <Button fullWidth={false} type="submit" disabled={busy || !url.trim()}>{busy ? "保存しています…" : "保存する"}</Button>
            <Button variant="default" fullWidth={false} disabled={busy} onClick={() => { setOpen(false); setError(""); }}>やめる</Button>
          </div>
        </form>
      ) : (
        <div className="expense-actions">
          <Button variant="default" fullWidth={false} disabled={busy} onClick={() => setOpen(true)}>{has ? "画像を差し替える" : "画像のURLを入れて保存する"}</Button>
          {has && <Button variant="danger" fullWidth={false} disabled={busy} onClick={() => setDel(true)}>画像を削除する</Button>}
        </div>
      )}

      <Dialog open={del} title="商品画像を削除しますか" onClose={() => setDel(false)} actions={<Button variant="danger" fullWidth={false} onClick={() => void remove()}>削除する</Button>}>
        <p>この申請から商品画像を外します。必要なら、あとから画像のURLを入れて保存し直せます。</p>
      </Dialog>
    </section>
  );
}
