"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { ExpenseNav, Money, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import { Avatar, PersonChip } from "@/components/ui/Avatar";
import { Loading } from "@/components/ui/States";
import VendorBadge from "@/components/assets/VendorBadge";
import { describe } from "@/lib/api";
import { usageScopeLabel } from "@/lib/assets";
import { getProject, projectKindLabel, statusView, updateProject, yen, type ProjectDetail } from "@/lib/expense";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import TextField from "@/components/ui/TextField";
import { useToast } from "@/components/ui/Toast";

export default function ProjectPage() {
  return <AppShell>{(me) => <Detail admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

const STATUS: Record<ProjectDetail["status"], string> = { planning: "準備中", active: "進行中", done: "完了" };

/**
 * 作品・イベントの詳細。同じ情報を何度も登録しなくて済むよう、記事・作品の下書き、制作メンバー、使っているデジタルアセット、購入した物品、購入申請と支出を1か所にまとめる。
 * 金額・購入申請は管理者と関係者だけに見える。公式サイトには出ない（内部の画面）。
 */
function Detail({ admin }: { admin: boolean }) {
  const { id } = useParams<{ id: string }>();
  const toast = useToast();
  const [p, setP] = useState<ProjectDetail | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(false);
  const [f, setF] = useState({ name: "", status: "active", note: "" });
  const [saveError, setSaveError] = useState("");
  useEffect(() => {
    let alive = true;
    getProject(id).then((x) => alive && setP(x)).catch((e) => alive && setError((e as { status?: number }).status === 404 ? "この作品・イベントは見つかりません。" : describe(e)));
    return () => { alive = false; };
  }, [id]);

  if (error) return <main className="page"><Notice kind="error">{error}</Notice><p><Link href="/projects">← 作品・イベントへ</Link></p></main>;
  if (!p) return <main className="page"><Loading /></main>;
  const sp = p.spending;

  return (
    <main className="page wide">
      <ExpenseNav admin={admin} />
      <p><Link href="/projects">← 作品・イベントへ</Link></p>
      <h1>{p.name}</h1>
      <p className="asset-tags"><Badge tone="neutral" icon={false}>{projectKindLabel(p.kind)}</Badge> <Badge tone={p.status === "done" ? "neutral" : "info"} icon={false}>{STATUS[p.status]}</Badge></p>
      {p.note && <p className="pre">{p.note}</p>}
      {admin && !editing && <div className="expense-actions"><Button variant="default" fullWidth={false} onClick={() => { setF({ name: p.name, status: p.status, note: p.note }); setEditing(true); }}>名前・状態を編集する</Button></div>}
      {admin && editing && (
        <section className="panel" aria-labelledby="pj-edit">
          <h2 id="pj-edit">名前・状態を編集する</h2>
          {saveError && <Notice kind="error">{saveError}</Notice>}
          <div className="field"><TextField id="pj-name" label="名前（必須）" maxLength={80} value={f.name} onChange={(v: string) => setF({ ...f, name: v })} /></div>
          <Select id="pj-status" label="状態" value={f.status} onChange={(v) => setF({ ...f, status: v })}>
            <option value="planning">準備中</option><option value="active">進行中</option><option value="done">完了</option>
          </Select>
          <div className="field"><TextField id="pj-note" label="メモ" maxLength={500} value={f.note} onChange={(v: string) => setF({ ...f, note: v })} /></div>
          <div className="expense-actions">
            <Button fullWidth={false} disabled={!f.name.trim()} onClick={async () => {
              setSaveError("");
              try {
                await updateProject(p.id, { name: f.name.trim(), status: f.status, note: f.note.trim() });
                setP(await getProject(p.id));
                setEditing(false);
                toast("success", "保存しました。");
              } catch (e) { setSaveError(describe(e)); }
            }}>保存する</Button>
            <Button variant="default" fullWidth={false} onClick={() => setEditing(false)}>キャンセル</Button>
          </div>
        </section>
      )}

      <section className="panel" aria-labelledby="pj-content">
        <h2 id="pj-content">記事・作品</h2>
        {p.content ? (
          <p data-testid="project-content">
            <Link href={`/contents/${p.content.id}`}>{p.content.title}</Link>{" "}
            <Badge tone={p.content.isPublished ? "success" : "neutral"} icon={false}>{p.content.isPublished ? "公開中" : "下書き"}</Badge>{p.content.hasUnpublishedChanges && p.content.isPublished ? <> <Badge tone="warning" icon={false}>未公開の変更あり</Badge></> : null}
            <span className="hint"> 公式サイトに出るのは、公開した版だけです。購入・会計の情報は公式サイトには出ません。</span>
          </p>
        ) : <p className="hint">記事・作品はまだ紐付いていません。購入申請の画面で作品・イベントを登録するとき、下書きを同時に作れます。</p>}
      </section>

      <section className="panel" aria-labelledby="pj-members">
        <h2 id="pj-members">制作メンバー</h2>
        {p.members.length === 0 ? <p className="hint">まだいません。</p> : (
          <ul className="items" data-testid="project-members">
            {p.members.map((m) => <li key={m.userId} className="item"><Avatar name={m.displayName} mediaId={m.avatarMediaId} size={32} /><div className="grow"><p className="expense-title">{m.displayName}さん</p><p className="user-id">{m.role}</p></div></li>)}
          </ul>
        )}
      </section>

      <section className="panel" aria-labelledby="pj-assets">
        <h2 id="pj-assets">使っているデジタルアセット</h2>
        {p.assets.length === 0 ? <p className="hint">この作品・イベントで使うアセットは、まだ設定されていません（アセットの詳細で「利用者と、使っている作品・イベント」を設定します）。</p> : (
          <ul className="items" data-testid="project-assets">
            {p.assets.map((a) => <li key={a.id} className="item"><div className="grow"><p className="expense-title"><Link href={`/assets/${a.id}`}>{a.name}</Link></p><p className="asset-tags"><VendorBadge vendor={a.vendor} url={a.url} /> <Badge tone="neutral" icon={false}>{usageScopeLabel(a.usageScope)}</Badge> <span className="hint">利用 {a.userCount}人</span></p></div></li>)}
          </ul>
        )}
      </section>

      <section className="panel" aria-labelledby="pj-items">
        <h2 id="pj-items">購入した物品</h2>
        {p.items.length === 0 ? <p className="hint">物品管理に登録された購入品はまだありません。</p> : (
          <ul className="items" data-testid="project-items">
            {p.items.map((i) => <li key={i.id} className="item"><div className="grow"><p className="expense-title"><Link href={`/inventory/${i.id}`}>{i.name}</Link></p></div><Badge tone="info" icon={false}>{i.quantity}個</Badge></li>)}
          </ul>
        )}
      </section>

      {p.canSeeSpending && sp && (
        <section className="panel" aria-labelledby="pj-spend">
          <h2 id="pj-spend">支出と購入申請</h2>
          <dl className="expense-dl" data-testid="project-spending">
            <Money label="購入済みの金額" value={yen(sp.purchasedYen)} note={`うち精算済み ${yen(sp.settledYen)} ・ 未精算 ${yen(sp.unsettledYen)}`} />
            <Money label="申請中・承認済み（未購入）の予定額" value={yen(sp.pendingOrApprovedYen)} />
          </dl>
          {(p.requests ?? []).length === 0 ? <p className="hint">申請はまだありません。</p> : (
            <ul className="items" data-testid="project-requests">
              {(p.requests ?? []).map((r) => {
                const v = statusView(r.status);
                return (
                  <li key={r.id} className="item">
                    <div className="grow">
                      <p className="expense-title"><Link href={`/expense/requests/${r.id}`}>{r.title}</Link> <span className="hint">{r.number}</span></p>
                      <p className="asset-tags"><Badge tone={v.tone} icon={v.icon}>{v.label}</Badge> {r.buyer && <PersonChip name={r.buyer.displayName} mediaId={r.buyer.avatarMediaId} linked={r.buyer.linked} />}</p>
                      <p className="user-id">{r.itemId && <>物品: <Link href={`/inventory/${r.itemId}`}>{r.itemName}</Link> </>}{r.assetId && <>アセット: <Link href={`/assets/${r.assetId}`}>{r.assetName}</Link></>}</p>
                    </div>
                    <strong>{yen(r.amountYen)}</strong><span className="hint">{r.actual ? "実額" : "予定"}</span>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      )}
      {!p.canSeeSpending && <p className="hint">支出・購入申請は、管理者とこの作品・イベントの関係者だけに表示されます。</p>}
    </main>
  );
}
