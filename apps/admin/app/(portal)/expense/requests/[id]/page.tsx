"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useCallback, useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { ExpenseNav, Money, PaperBadge, StatusBadge, isAdminRole } from "@/components/expense/Common";
import BuyerEditor from "@/components/assets/BuyerEditor";
import ClassifyPanel from "@/components/expense/ClassifyPanel";
import RequestImage from "@/components/expense/RequestImage";
import { ReceiptList, ReceiptUploader } from "@/components/expense/Receipts";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import SegmentedControl from "@/components/ui/SegmentedControl";
import { Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe, type Me } from "@/lib/api";
import { PAPER_GUIDE, canCancelByRequester, declarePaperReceipt, getMeta, getRequest, historyLabel, isEditable, listReceipts, settleBlockedReason, kindLabel, projectKindLabel, purposeLabel, transition, yen, type Meta, type Receipt, type RequestDetail } from "@/lib/expense";

export default function RequestPage() {
  return <AppShell>{(me) => <Detail me={me} />}</AppShell>;
}

const when = (s: string) => s.slice(0, 16).replace("T", " ");
const today = () => { const d = new Date(); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`; };
/** 外部URLは http/https だけをリンクにする（それ以外は文字だけ） */
const safeHref = (u: string) => (/^https?:\/\//i.test(u) ? u : "");

type Loaded = { detail: RequestDetail; receipts: Receipt[] | null; rcError: string };
/** 申請の詳細と、（購入報告のあとなら）領収書の一覧を取得する */
async function fetchAll(id: string): Promise<Loaded> {
  const detail = await getRequest(id);
  if (!["purchased", "receipt_submitted", "receipt_verified", "settled"].includes(detail.request.status)) return { detail, receipts: null, rcError: "" };
  try {
    return { detail, receipts: (await listReceipts(id)).items, rcError: "" };
  } catch (e) {
    return { detail, receipts: null, rcError: describe(e) };
  }
}

function Detail({ me }: { me: Me }) {
  const { id } = useParams<{ id: string }>();
  const toast = useToast();
  const [d, setD] = useState<RequestDetail | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [error, setError] = useState("");
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const [buy, setBuy] = useState<{ actual: string; on: string } | null>(null);
  const [cancel, setCancel] = useState(false);
  const [replacing, setReplacing] = useState<Receipt | null>(null);
  const [method, setMethod] = useState<"electronic" | "paper" | null>(null);

  const [receipts, setReceipts] = useState<Receipt[]>([]);
  const [rcError, setRcError] = useState("");
  const apply = useCallback((x: Loaded) => {
    setD(x.detail);
    if (x.receipts) setReceipts(x.receipts);
    setRcError(x.rcError);
  }, []);
  const reload = useCallback(async () => apply(await fetchAll(id)), [id, apply]);
  useEffect(() => {
    let alive = true;
    fetchAll(id).then((x) => alive && apply(x)).catch((e) => alive && setError((e as { status?: number }).status === 404 ? "この申請は見つかりません。" : describe(e)));
    getMeta().then((m) => alive && setMeta(m)).catch(() => undefined);
    return () => {
      alive = false;
    };
  }, [id, apply]);

  async function act(f: () => Promise<string>) {
    if (busy) return;
    setBusy(true);
    setMsg("");
    try {
      const t = await f();
      await reload();
      toast("success", t);
    } catch (e) {
      setMsg(describe(e));
      try { await reload(); } catch { /* 画面の更新に失敗しても、エラーは上に出す */ }
    } finally {
      setBusy(false);
    }
  }

  const admin = isAdminRole(me.user.roles);
  if (error) return <main className="page"><Notice kind="error">{error}</Notice><p><Link href="/expense">← 購入申請へ</Link></p></main>;
  if (!d) return <main className="page"><Loading /></main>;
  const r = d.request;
  const mine = r.requesterId === me.user.id;
  const project = meta?.projects.find((p) => p.id === r.projectId);
  const category = meta?.categories.find((c) => c.id === r.categoryId);
  const returnNote = r.status === "returned" ? [...d.history].reverse().find((h) => h.toStatus === "returned" && h.note)?.note : "";
  const showReceipts = ["purchased", "receipt_submitted", "receipt_verified", "settled"].includes(r.status);
  const link = safeHref(r.url);
  const purchaseOver = buy && Number(buy.actual) > r.plannedTotalYen;

  return (
    <main className="page wide expense-detail">
      <p><Link href="/expense">← 購入申請へ</Link></p>
      <ExpenseNav admin={admin} />
      <p className="meta">{r.number} ・ {kindLabel(r.kind)}{r.requesterName ? ` ・ ${r.requesterName}さん` : ""}</p>
      <h1>{r.title || "（件名なし）"}</h1>
      <p><StatusBadge status={r.status} /> <PaperBadge paper={r.paperReceipt} /></p>
      {msg && <Notice kind="error">{msg}</Notice>}

      <section className="next-box" aria-labelledby="next-title" data-testid="next-box">
        <h2 id="next-title">次にやること</h2>
        <p className="next-text">{r.nextAction || "お待ちください"}</p>
        {returnNote && <p className="notice-inline" data-testid="return-note"><strong>差し戻しの理由:</strong> {returnNote}</p>}
        {r.reapprovalNeeded && r.status === "submitted" && <p className="notice-inline">実際の金額が予定より大きく超えたため、もう一度承認が必要です。</p>}
        {mine && (
          <div className="expense-actions">
            {isEditable(r.status) && <Button variant="default" fullWidth={false} href={`/expense/requests/${r.id}/edit`}>内容を直す</Button>}
            {isEditable(r.status) && (
              <Button fullWidth={false} disabled={busy} onClick={() => void act(async () => { await transition(r.id, { to: "submitted" }); return "申請しました。"; })}>{r.status === "returned" ? "直して再申請する" : "申請する"}</Button>
            )}
            {r.status === "approved" && <Button fullWidth={false} disabled={busy} onClick={() => setBuy({ actual: String(r.plannedTotalYen), on: today() })}>購入したと報告する</Button>}
            {canCancelByRequester(r.status) && <Button variant="danger" fullWidth={false} disabled={busy} onClick={() => setCancel(true)}>申請を取り消す</Button>}
          </div>
        )}
        {!mine && <p className="hint">{admin ? "この申請の承認・確認は「承認・確認」の画面で行います。" : "申請者本人と管理者だけが操作できます。"}</p>}
      </section>

      {admin && !["draft", "cancelled", "rejected"].includes(r.status) && <section className="panel"><ClassifyPanel request={r} onChanged={() => { void reload().catch(() => undefined); }} /></section>}

      {showReceipts && (
        <section className="panel" aria-labelledby="rc-title">
          <h2 id="rc-title">領収書</h2>
          {rcError && <Notice kind="error">{rcError}</Notice>}
          {r.paperReceipt === "promised" && <p className="notice-inline" data-testid="paper-promised"><strong>紙で提出予定です。</strong>{PAPER_GUIDE}管理者が原本を受け取ると、確認待ちに進みます。</p>}
          {r.paperReceipt === "received" && <p className="notice-inline" data-testid="paper-received"><strong>管理者が紙の原本を受領しました。</strong>確認をお待ちください。</p>}
          <ReceiptList receipts={receipts} onReplace={mine && r.status !== "settled" ? setReplacing : undefined} />
          {mine && r.status === "purchased" && (
            <div className="receipt-method" data-testid="receipt-method">
              <SegmentedControl label="領収書の提出方法" value={method ?? (r.paperReceipt === "promised" ? "paper" : "electronic")} onChange={setMethod}
                options={[{ value: "electronic", label: "電子データ（アップロード）" }, { value: "paper", label: "紙" }]} />
              {(method ?? (r.paperReceipt === "promised" ? "paper" : "electronic")) === "paper" && (
                <div className="paper-guide">
                  <p><strong>{PAPER_GUIDE}</strong></p>
                  <p className="hint">受け取ったことを管理者が記録すると、領収書の確認に進みます。{r.paperReceipt === "promised" ? "すでに「紙で提出します」と申告済みです。" : "先に、下のボタンで紙で提出することを申告してください。"}</p>
                  {r.paperReceipt !== "promised" && <div className="expense-actions"><Button fullWidth={false} disabled={busy} onClick={() => void act(async () => { await declarePaperReceipt(r.id); return "紙で提出する申告をしました。原本を管理者に直接お渡しください。"; })}>紙で提出します</Button></div>}
                </div>
              )}
            </div>
          )}
          {mine && ["purchased", "receipt_submitted", "receipt_verified"].includes(r.status) && (r.status !== "purchased" || (method ?? (r.paperReceipt === "promised" ? "paper" : "electronic")) === "electronic") && (
            <ReceiptUploader requestId={r.id} replacing={replacing} onClearReplacing={() => setReplacing(null)} onUploaded={() => { void reload().catch(() => undefined); }} />
          )}
          {r.status !== "settled" && r.status !== "receipt_verified" && <p className="hint" data-testid="settle-note">領収書が未提出のままでは精算できません。{settleBlockedReason(r)}</p>}
        </section>
      )}

      <section className="panel" aria-labelledby="info-title">
        <h2 id="info-title">申請の内容</h2>
        <dl className="expense-dl">
          <Money label="予定の合計" value={yen(r.plannedTotalYen)} note={`${r.quantity}個 × ${yen(r.unitPriceYen)}、送料 ${yen(r.shippingYen)}、割引 ${yen(r.discountYen)}`} />
          {r.actualTotalYen !== null && <Money label="実際の購入金額" value={yen(r.actualTotalYen)} note={r.purchasedOn ? `購入日 ${r.purchasedOn}` : undefined} />}
          <Money label="目的" value={purposeLabel(r.purposeKind)} note={project ? `${project.name}（${projectKindLabel(project.kind)}）` : r.projectId ? undefined : "紐付けなし"} />
          {r.projectId && <div className="money"><dt>作品・イベントの詳細</dt><dd><Link href={`/projects/${r.projectId}`}>購入品・アセット・制作メンバー・支出を見る</Link></dd></div>}
          <Money label="カテゴリ" value={category?.name ?? "—"} />
          {r.vendor && <Money label="購入先" value={r.vendor} />}
          <div className="money"><dt>購入理由</dt><dd className="pre">{r.reason || "—"}</dd></div>
          {r.url && <div className="money"><dt>商品のURL</dt><dd className="user-id">{link ? <a href={link} target="_blank" rel="noopener noreferrer">{r.url}</a> : r.url}</dd></div>}
          <Money label="領収書が発行されることの確認" value={r.receiptConfirmed ? "確認済み" : "未確認"} />
        </dl>
      </section>

      {(mine || admin) && (d.buyer || admin) && (
        <section className="panel" aria-labelledby="buyer-title">
          <h2 id="buyer-title">購入者・管理担当者</h2>
          <BuyerEditor kind="request" id={r.id} buyer={d.buyer} manager={d.manager} admin={admin} canUnlink={false} onSaved={async () => { await reload(); }} />
        </section>
      )}

      {(mine || admin) && <RequestImage request={r} readOnly={r.status === "cancelled"} onChanged={() => { void reload().catch(() => undefined); }} />}

      <section className="panel" aria-labelledby="hist-title">
        <h2 id="hist-title">履歴</h2>
        <ol className="history" data-testid="history">
          {[...d.history].reverse().map((h, i) => (
            <li key={i}>
              <span className="history-when">{when(h.at)}</span> <strong>{historyLabel(h)}</strong>
              <span className="user-id"> {h.actorName}さん</span>
              {h.note && <p className="history-note">{h.note}</p>}
            </li>
          ))}
        </ol>
      </section>

      <Dialog open={buy !== null} title="購入を報告する" onClose={() => setBuy(null)}
        actions={<Button fullWidth={false} disabled={busy || !buy || !buy.actual || !buy.on} onClick={() => { const b = buy!; setBuy(null); void act(async () => { await transition(r.id, { to: "purchased", actualYen: Math.trunc(Number(b.actual)), purchasedOn: b.on }); return "購入を報告しました。領収書を提出してください。"; }); }}>報告する</Button>}>
        {buy && (
          <div>
            <p>実際に支払った金額と購入した日を入力してください。予定は {yen(r.plannedTotalYen)} です。</p>
            <div className="field"><label htmlFor="buy-actual">実際の金額（円）</label><input id="buy-actual" className="input" type="number" inputMode="numeric" min={0} value={buy.actual} onChange={(e) => setBuy({ ...buy, actual: e.target.value })} /></div>
            <div className="field"><label htmlFor="buy-on">購入日</label><input id="buy-on" className="input" type="date" max={today()} value={buy.on} onChange={(e) => setBuy({ ...buy, on: e.target.value })} /></div>
            {purchaseOver && <p className="hint">予定より高い場合、金額によってはもう一度承認が必要になります。</p>}
          </div>
        )}
      </Dialog>
      <CancelDialog open={cancel} onClose={() => setCancel(false)} onConfirm={() => { setCancel(false); void act(async () => { await transition(r.id, { to: "cancelled" }); return "申請を取り消しました。"; }); }} />
    </main>
  );
}

function CancelDialog({ open, onClose, onConfirm }: { open: boolean; onClose: () => void; onConfirm: () => void }) {
  return (
    <Dialog open={open} title="申請を取り消しますか" onClose={onClose} actions={<Button variant="danger" fullWidth={false} onClick={onConfirm}>取り消す</Button>}>
      <p>取り消した申請は元に戻せません。必要になったら、新しく申請してください。</p>
    </Dialog>
  );
}

