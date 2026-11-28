"use client";

import { useRef, useState } from "react";

import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { describe } from "@/lib/api";
import { RECEIPT_STATUS, isUnavailable, receiptFileUrl, receiptProblem, uploadReceipt, type Receipt } from "@/lib/expense";

const size = (n: number) => (n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)}MB` : `${Math.max(1, Math.round(n / 1024))}KB`);
const when = (s: string) => (s ? s.slice(0, 16).replace("T", " ") : "");

/** 領収書の一覧。原本は新しいタブで開く（APIが認可して中継する）。 */
export function ReceiptList({ receipts, onReplace, children }: { receipts: Receipt[]; onReplace?: (r: Receipt) => void; children?: (r: Receipt) => React.ReactNode }) {
  if (receipts.length === 0) return <p className="hint">まだ領収書は提出されていません。</p>;
  const replaced = new Set(receipts.map((r) => r.replaces).filter(Boolean));
  return (
    <ul className="items receipt-list" aria-label="提出された領収書">
      {receipts.map((r) => {
        const st = RECEIPT_STATUS[r.status] ?? RECEIPT_STATUS.submitted;
        const old = replaced.has(r.id);
        return (
          <li key={r.id} className="item receipt-item" data-receipt={r.id}>
            <div className="grow">
              <strong className="receipt-name">{r.filename}</strong>{" "}
              {old ? <Badge tone="neutral" icon="－">差し替え前</Badge> : <Badge tone={st.tone}>{st.label}</Badge>}
              <div className="user-id">{size(r.byteSize)} ・ {when(r.uploadedAt)}{r.replaces ? " ・ 差し替え" : ""}</div>
              {r.note && !old && <p className="receipt-note"><strong>指摘:</strong> {r.note}</p>}
            </div>
            <div className="receipt-side">
              <Button variant="default" fullWidth={false} href={receiptFileUrl(r.id)} target="_blank" rel="noopener noreferrer">原本を開く</Button>
              {onReplace && !old && r.status !== "verified" && <Button variant="default" fullWidth={false} onClick={() => onReplace(r)}>差し替える</Button>}
              {children?.(r)}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** 領収書の提出（ファイル選択・ドラッグ＆ドロップ）。複数枚・差し替えに対応。 */
export function ReceiptUploader({ requestId, replacing, onClearReplacing, onUploaded }: { requestId: string; replacing: Receipt | null; onClearReplacing: () => void; onUploaded: () => void }) {
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState(false);
  const [error, setError] = useState("");
  const [done, setDone] = useState(0);

  async function send(files: File[]) {
    if (files.length === 0 || busy) return;
    setError("");
    setDone(0);
    for (const f of files) {
      const p = receiptProblem(f);
      if (p) return setError(`${f.name}: ${p}`);
    }
    setBusy(true);
    let n = 0;
    try {
      for (const f of files) {
        await uploadReceipt(requestId, f, replacing && n === 0 ? replacing.id : undefined);
        n++;
        setDone(n);
      }
      onClearReplacing();
    } catch (e) {
      const st = (e as { status?: number }).status;
      setError(
        st === 502 ? "保存されていません。もう一度お試しください。"
          : isUnavailable(e) ? "領収書の提出機能は、まだ使えません。準備ができるまでお待ちください。"
          : describe(e),
      );
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
      if (n > 0) onUploaded();
    }
  }

  return (
    <div className="receipt-up">
      {replacing && <p className="notice-inline">「{replacing.filename}」の差し替えです。新しいファイルを選んでください。<button type="button" className="link-btn" onClick={onClearReplacing}>やめる</button></p>}
      {error && <Notice kind="error">{error}</Notice>}
      <div
        className={`receipt-drop${over ? " over" : ""}${busy ? " busy" : ""}`}
        onDragOver={(e) => { e.preventDefault(); setOver(true); }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => { e.preventDefault(); setOver(false); void send([...e.dataTransfer.files]); }}
        data-testid="receipt-drop"
      >
        <p>ここに領収書をドラッグ＆ドロップ、または</p>
        <Button fullWidth={false} disabled={busy} onClick={() => input.current?.click()}>{busy ? "送っています…" : "ファイルを選ぶ"}</Button>
        <input ref={input} id="receipt-file" className="visually-hidden" type="file" multiple={!replacing} accept="application/pdf,image/jpeg,image/png,image/webp,image/heic,image/heif,.pdf,.jpg,.jpeg,.png,.webp,.heic,.heif" aria-label="領収書のファイル" onChange={(e) => void send([...(e.target.files ?? [])])} />
        <p className="hint">PDF・JPEG・PNG・WebP・HEIC。1ファイル10MBまで。複数枚（レシートの表と裏など）を提出できます。</p>
        {done > 0 && !busy && <p className="hint" role="status">{done}件を提出しました。</p>}
      </div>
    </div>
  );
}
