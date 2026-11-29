"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, PaperBadge, StatusBadge, isAdminRole } from "@/components/expense/Common";
import ClassifyPanel from "@/components/expense/ClassifyPanel";
import { ReceiptList } from "@/components/expense/Receipts";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import { EmptyState, Loading } from "@/components/ui/States";
import Textarea from "@/components/ui/Textarea";
import { useToast } from "@/components/ui/Toast";
import { describe, type Me } from "@/lib/api";
import {
  daysSince, decideReceipts, getMeta, receivePaperReceipt, settleBlockedReason, waitingElectronic, waitingPaper, getSummary, listReceipts, groupQueue, kindLabel, listRequests, matchHints, projectKindLabel, purposeLabel, transition, yen,
  type ExpenseRequest, type Meta, type Receipt, type Summary,
} from "@/lib/expense";

export default function AdminQueuePage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Queue me={me} /> : <AdminOnly />)}</AppShell>;
}

type Reason = { r: ExpenseRequest; to: "returned" | "rejected"; note: string };

function Queue({ me }: { me: Me }) {
  const toast = useToast();
  const [items, setItems] = useState<ExpenseRequest[] | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [sum, setSum] = useState<Summary | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [reason, setReason] = useState<Reason | null>(null);
  const [settle, setSettle] = useState<ExpenseRequest | null>(null);
  const [review, setReview] = useState<ExpenseRequest | null>(null);

  const [version, setVersion] = useState(0);
  const load = useCallback(async () => setVersion((v) => v + 1), []);
  useEffect(() => {
    let alive = true;
    Promise.allSettled([listRequests(true), getSummary()]).then(([l, s]) => {
      if (!alive) return;
      if (l.status === "rejected") {
        setError(describe(l.reason));
        return setItems((cur) => cur ?? []);
      }
      setItems(l.value.items);
      setSum(s.status === "fulfilled" ? s.value : null);
    });
    return () => {
      alive = false;
    };
  }, [version]);
  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setMeta(m)).catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  async function act(f: () => Promise<string>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      toast("success", await f());
    } catch (e) {
      setError(describe(e));
    } finally {
      try { await load(); } catch { /* 一覧の更新に失敗しても、上のエラーを優先する */ }
      setBusy(false);
    }
  }

  const g = groupQueue(items ?? []);
  const paper = waitingPaper(items ?? []);
  const electronic = waitingElectronic(items ?? []);
  const own = (r: ExpenseRequest) => r.requesterId === me.user.id;

  return (
    <main className="page wide">
      <div className="page-head">
        <h1>承認・確認</h1>
      </div>
      <ExpenseNav admin />
      <p className="lead">承認・領収書の確認・精算を行います。<strong>自分の申請は、自分では承認・確認・精算できません</strong>（ほかの管理者が行います）。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {items === null ? <Loading /> : (
        <>
          <ul className="queue-counts" aria-label="待ちの件数">
            <li><strong>{g.submitted.length}</strong>承認待ち</li>
            <li><strong>{g.receipt_submitted.length}</strong>領収書の確認待ち</li>
            <li><strong>{g.receipt_verified.length}</strong>精算待ち</li>
            <li><strong>{paper.length}</strong>紙の領収書を待っている</li>
            <li><strong>{electronic.length}</strong>領収書が未提出</li>
          </ul>

          <section aria-labelledby="q-sub"><h2 id="q-sub">承認待ち（{g.submitted.length}）</h2>
            {g.submitted.length === 0 ? <p className="hint">承認待ちの申請はありません。</p> : (
              <ul className="items">{g.submitted.map((r) => (
                <li key={r.id} className="item expense-card" data-request={r.number}>
                  <ApprovalCard r={r} meta={meta} sum={sum} />
                  {r.kind === "purchase" && <ClassifyPanel request={r} />}
                  {own(r) ? <p className="hint" data-testid="own-blocked">自分の申請は、自分では承認できません。ほかの管理者に依頼してください。</p> : (
                    <div className="expense-actions">
                      <Button fullWidth={false} disabled={busy} onClick={() => void act(async () => { await transition(r.id, { to: "approved" }); return `${r.number} を承認しました。`; })}>承認する</Button>
                      <Button variant="default" fullWidth={false} disabled={busy} onClick={() => setReason({ r, to: "returned", note: "" })}>差し戻す</Button>
                      <Button variant="danger" fullWidth={false} disabled={busy} onClick={() => setReason({ r, to: "rejected", note: "" })}>却下する</Button>
                    </div>
                  )}
                </li>
              ))}</ul>
            )}
          </section>

          <section aria-labelledby="q-rc"><h2 id="q-rc">領収書の確認待ち（{g.receipt_submitted.length}）</h2>
            {g.receipt_submitted.length === 0 ? <p className="hint">確認待ちの領収書はありません。</p> : (
              <ul className="items">{g.receipt_submitted.map((r) => (
                <li key={r.id} className="item expense-card" data-request={r.number}>
                  <Brief r={r} />
                  {own(r) ? <p className="hint" data-testid="own-blocked">自分の申請の領収書は、自分では確認できません。</p> : (
                    <div className="expense-actions"><Button fullWidth={false} disabled={busy} onClick={() => setReview(r)}>領収書を確認する</Button></div>
                  )}
                </li>
              ))}</ul>
            )}
          </section>

          <section aria-labelledby="q-paper"><h2 id="q-paper">紙の領収書を待っている（{paper.length}）</h2>
            <p className="hint">申請者が「紙で提出します」と申告した購入です。原本を受け取ったら「原本を受領した」を押すと、領収書の確認待ちに進みます。</p>
            {paper.length === 0 ? <p className="hint">紙の領収書を待っている申請はありません。</p> : (
              <ul className="items" data-testid="paper-waiting">{paper.map((r) => (
                <li key={r.id} className="item expense-card" data-request={r.number}>
                  <Brief r={r} />
                  {own(r) ? <p className="hint" data-testid="own-blocked">自分の申請の紙の領収書は、自分では受領できません。ほかの管理者に受け取ってもらってください。</p> : (
                    <div className="expense-actions"><Button fullWidth={false} disabled={busy} onClick={() => void act(async () => { await receivePaperReceipt(r.id); return `${r.number} の紙の領収書を受領しました。確認待ちになります。`; })}>原本を受領した</Button></div>
                  )}
                  <div className="expense-actions"><Button fullWidth={false} disabled>精算する</Button></div>
                  <p className="hint" data-testid="settle-blocked">{settleBlockedReason(r)}</p>

                </li>
              ))}</ul>
            )}
          </section>

          <section aria-labelledby="q-set"><h2 id="q-set">精算待ち（{g.receipt_verified.length}）</h2>
            <p className="hint">領収書の確認が済んだ申請だけが、ここに並びます。<strong>領収書が未提出のままでは精算できません</strong>（電子データのアップロード、または紙の原本の受領と確認が必要です）。</p>
            {g.receipt_verified.length === 0 ? <p className="hint">精算待ちの申請はありません。</p> : (
              <ul className="items">{g.receipt_verified.map((r) => (
                <li key={r.id} className="item expense-card" data-request={r.number}>
                  <Brief r={r} />
                  {own(r) ? <p className="hint" data-testid="own-blocked">自分の申請は、自分では精算できません。</p> : (
                    <div className="expense-actions"><Button fullWidth={false} disabled={busy} onClick={() => setSettle(r)}>精算する</Button></div>
                  )}
                </li>
              ))}</ul>
            )}
          </section>

          <section aria-labelledby="q-miss"><h2 id="q-miss">領収書が出ていない購入（{electronic.length}）</h2>
            {electronic.length === 0 ? <p className="hint">領収書が未提出の購入はありません。</p> : (
              <ul className="items">{electronic.map((r) => {
                const days = daysSince(r.purchasedOn);
                return (
                  <li key={r.id} className="item expense-card" data-request={r.number}>
                    <Brief r={r} />
                    <p className="expense-days"><Badge tone={days !== null && days >= 14 ? "warning" : "neutral"} icon={days !== null && days >= 14 ? "!" : "・"}>{days === null ? "購入日が未入力" : `購入から${days}日`}</Badge> 申請者が領収書を出すのを待っています。</p>
                    <div className="expense-actions"><Button fullWidth={false} disabled>精算する</Button></div>
                    <p className="hint" data-testid="settle-blocked">{settleBlockedReason(r)}</p>
                  </li>
                );
              })}</ul>
            )}
          </section>
          {items.length === 0 && !error && <EmptyState title="申請はまだありません" />}
        </>
      )}

      <Dialog open={reason !== null} title={reason?.to === "returned" ? "差し戻す" : "却下する"} onClose={() => setReason(null)}
        actions={<Button variant={reason?.to === "rejected" ? "danger" : "primary"} fullWidth={false} disabled={!reason?.note.trim()} onClick={() => { const x = reason!; setReason(null); void act(async () => { await transition(x.r.id, { to: x.to, note: x.note.trim() }); return `${x.r.number} を${x.to === "returned" ? "差し戻しました" : "却下しました"}。`; }); }}>{reason?.to === "returned" ? "差し戻す" : "却下する"}</Button>}>
        {reason && (
          <div>
            <p><strong>{reason.r.title}</strong>（{reason.r.number}）</p>
            <Textarea id="reason-note" label="理由（必須。申請者に伝わります）" rows={4} maxLength={500} value={reason.note} onChange={(v) => setReason({ ...reason, note: v })}
              hint={reason.to === "returned" ? "直してほしい点を具体的に書いてください。" : "却下すると申請は終了します。"} />
          </div>
        )}
      </Dialog>

      <Dialog open={settle !== null} title="精算する" onClose={() => setSettle(null)}
        actions={<Button fullWidth={false} onClick={() => { const x = settle!; setSettle(null); void act(async () => { await transition(x.id, { to: "settled" }); return `${x.number} を精算済みにしました。`; }); }}>精算済みにする</Button>}>
        {settle && <p><strong>{settle.title}</strong>（{settle.number}）の {yen(settle.actualTotalYen ?? settle.plannedTotalYen)} を、申請者へ支払ったあとで押してください。</p>}
      </Dialog>

      <ReceiptReview r={review} onClose={() => setReview(null)} onDone={() => { setReview(null); void load().catch(() => undefined); }} />
    </main>
  );
}

function Brief({ r }: { r: ExpenseRequest }) {
  return (
    <div className="grow">
      <p className="expense-title"><Link href={`/expense/requests/${r.id}`}>{r.title || "（件名なし）"}</Link> <StatusBadge status={r.status} /> <PaperBadge paper={r.paperReceipt} /></p>
      <p className="user-id">{r.number} ・ {r.requesterName ?? "申請者"}さん ・ {yen(r.actualTotalYen ?? r.plannedTotalYen)}{r.purchasedOn ? ` ・ 購入日 ${r.purchasedOn}` : ""}</p>
    </div>
  );
}

/** 承認の判断に必要な情報を並べる（残り予算・理由・目的と紐付け先・申請者の確認結果・規則の注意） */
function ApprovalCard({ r, meta, sum }: { r: ExpenseRequest; meta: Meta | null; sum: Summary | null }) {
  const project = meta?.projects.find((p) => p.id === r.projectId);
  const category = meta?.categories.find((c) => c.id === r.categoryId);
  const hints = matchHints(meta?.rules ?? [], `${r.title} ${r.reason} ${r.vendor}`);
  const after = sum ? sum.afterScheduledYen - r.plannedTotalYen : null;
  return (
    <div className="grow approval">
      <p className="expense-title"><Link href={`/expense/requests/${r.id}`}>{r.title || "（件名なし）"}</Link> <StatusBadge status={r.status} /></p>
      <p className="user-id">{r.number} ・ {r.requesterName ?? "申請者"}さん ・ {kindLabel(r.kind)} ・ <strong>{yen(r.plannedTotalYen)}</strong></p>
      <dl className="approval-grid">
        <div><dt>目的</dt><dd>{purposeLabel(r.purposeKind)}{project ? `（${project.name}・${projectKindLabel(project.kind)}）` : r.projectId ? "" : "（紐付けなし）"}</dd></div>
        <div><dt>カテゴリ</dt><dd>{category?.name ?? "—"}</dd></div>
        <div><dt>申請者の確認</dt><dd>{r.receiptConfirmed ? "✓ 領収書が発行されることを確認済み" : "✕ 未確認"}</dd></div>
        <div><dt>承認した場合の残り予算</dt><dd data-testid="after-budget">{after === null ? "（予算を取得できませんでした）" : after < 0 ? <><Badge tone="danger">予算を超えます</Badge> {yen(after)}</> : yen(after)}{sum && <span className="user-id">　現在の利用可能残額 {yen(sum.remainingYen)}</span>}</dd></div>
      </dl>
      <p className="pre approval-reason"><strong>購入理由</strong>{"\n"}{r.reason || "（未入力）"}</p>
      {hints.length > 0 && (
        <ul className="expense-hints" aria-label="規則の注意" data-testid="rule-hints">
          {hints.map((h) => <li key={h.id}><strong>確認してください</strong> 「{h.name}」: {h.description}</li>)}
        </ul>
      )}
    </div>
  );
}

/** 領収書の確認ダイアログ。原本を開いて確認し、確認済み／差し戻しを選ぶ。 */
function ReceiptReview({ r, onClose, onDone }: { r: ExpenseRequest | null; onClose: () => void; onDone: () => void }) {
  // 開くたびに状態を初期化するため、申請ごとに中身を作り直す
  return (
    <Dialog open={r !== null} title="領収書を確認する" onClose={onClose}>
      {r && <ReviewBody key={r.id} r={r} onDone={onDone} />}
    </Dialog>
  );
}

function ReviewBody({ r, onDone }: { r: ExpenseRequest; onDone: () => void }) {
  const toast = useToast();
  const [receipts, setReceipts] = useState<Receipt[] | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const id = r.id;
  useEffect(() => {
    let alive = true;
    listReceipts(id).then((d) => alive && setReceipts(d.items)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, [id]);

  // 確認・差し戻しは申請の単位（確認待ちの領収書すべて）。状態の遷移（確認済み／購入済みへ戻す）はAPIが行う
  async function decide(decision: "verified" | "rejected") {
    if (busy) return;
    if (decision === "rejected" && !note.trim()) return setError("差し戻す理由を入力してください。");
    setBusy(true);
    setError("");
    try {
      await decideReceipts(r.id, decision, decision === "rejected" ? note.trim() : undefined);
      toast("success", decision === "verified" ? "領収書を確認しました。精算待ちになります。" : "領収書を差し戻しました。");
      onDone();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  const pending = (receipts ?? []).filter((x) => x.status === "submitted").length;
  return (
    <div>
      <p><strong>{r.title}</strong>（{r.number}）{yen(r.actualTotalYen ?? r.plannedTotalYen)}</p>
      <p className="hint">原本を開いて、日付・金額・宛名・内容が申請と合っているか確認してください。確認・差し戻しは、確認待ちの領収書（{pending}件）をまとめて行います。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {receipts === null && !error ? <Loading /> : <ReceiptList receipts={receipts ?? []} />}
      <Textarea id="rc-note" label="差し戻す場合の理由（差し戻すときは必須）" rows={3} maxLength={1000} value={note} onChange={setNote} />
      <div className="expense-actions">
        <Button fullWidth={false} disabled={busy || pending === 0} onClick={() => void decide("verified")}>確認した</Button>
        <Button variant="danger" fullWidth={false} disabled={busy || pending === 0} onClick={() => void decide("rejected")}>差し戻す</Button>
      </div>
    </div>
  );
}
