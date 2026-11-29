"use client";

import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import Select from "@/components/ui/Select";
import SegmentedControl from "@/components/ui/SegmentedControl";
import { EmptyState, Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { yen } from "@/lib/expense";
import {
  getLegacyBuyers, getUnsettled, linkBuyer, memberLabel, sortBuyers, unlinkBuyer, unsettledKind, unsettledName,
  type LegacyBuyer, type LegacyBuyers, type MemberOpt, type Unsettled,
} from "@/lib/expense-import";

export default function BuyersPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Buyers /> : <AdminOnly />)}</AppShell>;
}

type Tab = "link" | "unsettled";

function Buyers() {
  const toast = useToast();
  const [tab, setTab] = useState<Tab>("link");
  const [data, setData] = useState<LegacyBuyers | null>(null);
  const [uns, setUns] = useState<Unsettled | null>(null);
  const [error, setError] = useState("");
  const [version, setVersion] = useState(0);
  const [busy, setBusy] = useState(false);
  const [pick, setPick] = useState<Record<string, string>>({});
  const [confirmUnlink, setConfirmUnlink] = useState<LegacyBuyer | null>(null);

  useEffect(() => {
    let alive = true;
    getLegacyBuyers().then((d) => alive && setData(d)).catch((e) => alive && (setError(describe(e)), setData((c) => c ?? { buyers: [], members: [] })));
    getUnsettled().then((d) => alive && setUns(d)).catch((e) => alive && (setError(describe(e)), setUns((c) => c ?? { items: [], totalUnsettledYen: 0 })));
    return () => {
      alive = false;
    };
  }, [version]);

  async function act(f: () => Promise<string>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      toast("success", await f());
      setVersion((v) => v + 1);
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  const buyers = sortBuyers(data?.buyers ?? []);
  const members = data?.members ?? [];
  const unlinkedCount = buyers.filter((b) => !b.linked).length;

  return (
    <main className="page wide">
      <h1>購入者の紐付け</h1>
      <ExpenseNav admin />
      <p className="lead">台帳の購入者名を、メンバーのアカウントに紐付けます。<strong>未紐付けの行も予算・支出の合計に含まれます。アカウントができた人から順に紐付けてください。</strong>紐付けると、その人の購入履歴がすべてまとめて移ります。</p>
      {error && <Notice kind="error">{error}</Notice>}
      <SegmentedControl<Tab> label="表示" value={tab} onChange={setTab} options={[{ value: "link", label: "購入者の紐付け" }, { value: "unsettled", label: "未精算の購入者別" }]} />

      {tab === "link" && (
        <section className="panel" aria-labelledby="by-list">
          <h2 id="by-list">購入者（未紐付け {unlinkedCount}人）</h2>
          {data === null ? <Loading /> : buyers.length === 0 ? (
            <EmptyState title="台帳の購入者はまだいません">「取り込み」で台帳を取り込むと、購入者名が並びます。</EmptyState>
          ) : (
            <ul className="items" data-testid="buyer-list">
              {buyers.map((b) => {
                const cands = b.candidates ?? [];
                const sel = pick[b.name] ?? cands[0]?.id ?? "";
                const linkedTo = members.find((m) => m.id === b.linkedUserId);
                return (
                  <li key={b.name} className="item expense-card" data-buyer={b.name}>
                    <div className="grow">
                      <p className="expense-title">{b.name} <Badge tone={b.linked ? "success" : "warning"} icon={b.linked ? "✓" : "!"}>{b.linked ? "紐付け済み" : "未紐付け"}</Badge></p>
                      <p className="user-id">{b.count}件 ・ 購入済 {yen(b.purchasedYen)} ・ 未精算 {yen(b.unsettledYen)}</p>
                      {b.linked ? (
                        <>
                          <p data-testid="linked-to">紐付け先: {linkedTo ? memberLabel(linkedTo) : "（メンバー）"}</p>
                          <div className="expense-actions"><Button variant="danger" fullWidth={false} disabled={busy} onClick={() => setConfirmUnlink(b)}>紐付けを解除する</Button></div>
                        </>
                      ) : (
                        <>
                          {cands.length > 0 ? <p className="hint" data-testid="candidates">候補: {cands.map((c) => memberLabel(c)).join("、")}</p> : <p className="hint">名前の近いメンバーは見つかりませんでした。下から選んでください。</p>}
                          <MemberSelect id={`sel-${b.name}`} members={members} value={sel} onChange={(v) => setPick({ ...pick, [b.name]: v })} />
                          <div className="expense-actions">
                            <Button fullWidth={false} disabled={busy || !sel} onClick={() => void act(async () => { const r = await linkBuyer(b.name, sel); return `「${b.name}」の購入履歴 ${r.linked}件を紐付けました。`; })}>この人の購入履歴をすべて紐付ける</Button>
                          </div>
                        </>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      )}

      {tab === "unsettled" && (
        <section className="panel" aria-labelledby="un-list">
          <h2 id="un-list">未精算の購入者別</h2>
          {uns === null ? <Loading /> : (
            <>
              <p data-testid="unsettled-total">未精算の合計: <strong>{yen(uns.totalUnsettledYen)}</strong></p>
              <p className="hint">購入済みで、まだ精算していない分です。卒業・退団などでアカウントが停止した人と、未紐付けの人も含めて、精算の漏れがないように並べています。</p>
              {(uns.items ?? []).length === 0 ? <EmptyState title="未精算の購入はありません" /> : (
                <ul className="items" data-testid="unsettled-list">
                  {(uns.items ?? []).map((r, i) => {
                    const k = unsettledKind(r);
                    return (
                      <li key={`${r.userId}-${r.legacyName}-${i}`} className="item expense-card" data-kind={k.key}>
                        <div className="grow">
                          <p className="expense-title">{unsettledName(r)} <Badge tone={k.tone} icon={k.icon}>{k.label}</Badge></p>
                          <p className="user-id">{r.count}件 ・ 未精算 <strong>{yen(r.unsettledYen)}</strong>{r.userId && r.legacyName && r.legacyName !== r.displayName ? ` ・ 台帳の名前: ${r.legacyName}` : ""}</p>
                          {k.help && <p className="sync-help">{k.help}</p>}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          )}
        </section>
      )}

      <Dialog open={confirmUnlink !== null} title="紐付けを解除する" onClose={() => setConfirmUnlink(null)}
        actions={<Button variant="danger" fullWidth={false} onClick={() => { const x = confirmUnlink!; setConfirmUnlink(null); void act(async () => { const r = await unlinkBuyer(x.name); return `「${x.name}」の紐付けを解除しました（${r.unlinked}件）。`; }); }}>解除する</Button>}>
        {confirmUnlink && <p>「<strong>{confirmUnlink.name}</strong>」の紐付けを解除します。購入履歴は失われず、購入者名のまま残ります（取り違えの訂正に使います）。よろしいですか。</p>}
      </Dialog>
    </main>
  );
}

function MemberSelect({ id, members, value, onChange }: { id: string; members: MemberOpt[]; value: string; onChange: (v: string) => void }) {
  return (
    <Select id={id} label="紐付けるメンバー" value={value} onChange={onChange}>
      <option value="">選んでください</option>
      {members.map((m) => <option key={m.id} value={m.id}>{memberLabel(m)}</option>)}
    </Select>
  );
}
