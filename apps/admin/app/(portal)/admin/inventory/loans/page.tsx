"use client";

import Link from "next/link";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import { Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { createBulkLoans, describe, listItems, listMembers, type Item, type Member } from "@/lib/api";

export default function BulkLoansPage() {
  return <AppShell>{() => <BulkLoans />}</AppShell>;
}

type Row = { itemId: string; userId: string; qty: number };
const emptyRow = (): Row => ({ itemId: "", userId: "", qty: 1 });

function BulkLoans() {
  const toast = useToast();
  const [items, setItems] = useState<Item[]>([]);
  const [members, setMembers] = useState<Member[]>([]);
  const [rows, setRows] = useState<Row[]>([emptyRow()]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const all: Item[] = [];
        let cur: string | undefined;
        do {
          const r = await listItems({ cursor: cur });
          all.push(...r.items);
          cur = r.nextCursor ?? undefined;
        } while (cur);
        const ms: Member[] = [];
        let mc: string | undefined;
        do {
          const r = await listMembers("", mc);
          ms.push(...r.items);
          mc = r.nextCursor ?? undefined;
        } while (mc);
        if (!alive) return;
        setItems(all.filter((i) => !i.archived));
        setMembers(ms);
      } catch (e) {
        if (alive) setError(describe(e));
      } finally {
        if (alive) setLoading(false);
      }
    })();
    return () => { alive = false; };
  }, []);

  const set = (i: number, patch: Partial<Row>) => setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const valid = rows.every((r) => r.itemId && r.userId && r.qty >= 1);
  // 同じ物品の合計が残数を超える行を、送る前に知らせる（最終判定はAPI）
  const over = items.filter((it) => rows.filter((r) => r.itemId === it.id).reduce((n, r) => n + r.qty, 0) > it.available);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (busy || !valid) return;
    setBusy(true);
    setError("");
    try {
      const r = await createBulkLoans(rows.map((x) => ({ itemId: x.itemId, borrowerUserId: x.userId, quantity: x.qty })));
      toast("success", `${r.created}件の貸出を登録しました。`);
      setRows([emptyRow()]);
      const fresh = await listItems({});
      setItems(fresh.items.filter((i) => !i.archived));
    } catch (e2) {
      setError(describe(e2));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="page wide">
      <p><Link href="/admin/inventory">← 物品の管理へ</Link></p>
      <h1>貸出の一括登録</h1>
      <p className="lead">すでに誰かが借りている物品を、借りている人を指定してまとめて登録します。1件でも入力に問題があると、全件を登録しません。通知は送りません。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {loading ? <Loading /> : (
        <form onSubmit={submit}>
          {rows.map((r, i) => (
            <section className="panel" key={i} aria-label={`${i + 1}件目`}>
              <Select id={`l-item-${i}`} label="物品" value={r.itemId} onChange={(v) => set(i, { itemId: v })}>
                <option value="">選んでください</option>
                {items.map((it) => (<option key={it.id} value={it.id}>{it.name}（残り{it.available}／総数{it.totalQuantity}）</option>))}
              </Select>
              <Select id={`l-user-${i}`} label="借りている人" value={r.userId} onChange={(v) => set(i, { userId: v })}>
                <option value="">選んでください</option>
                {members.map((m) => (<option key={m.id} value={m.id}>{m.displayName}</option>))}
              </Select>
              <div className="field">
                <label htmlFor={`l-qty-${i}`}>数量</label>
                <input id={`l-qty-${i}`} className="input" type="number" min={1} inputMode="numeric" value={r.qty} onChange={(e) => set(i, { qty: Math.max(1, Number(e.target.value) || 1) })} />
              </div>
              {rows.length > 1 && <Button variant="default" fullWidth={false} type="button" onClick={() => setRows((rs) => rs.filter((_, j) => j !== i))}>この行を削除</Button>}
            </section>
          ))}
          {over.length > 0 && <Notice kind="error">{over.map((o) => `「${o.name}」`).join("")}は、合計が残数を超えています。</Notice>}
          <p>
            <Button variant="default" fullWidth={false} type="button" disabled={rows.length >= 100} onClick={() => setRows((rs) => [...rs, emptyRow()])}>行を追加</Button>{" "}
            <Button fullWidth={false} type="submit" disabled={busy || !valid || over.length > 0}>{busy ? "登録しています…" : `${rows.length}件を登録する`}</Button>
          </p>
        </form>
      )}
    </main>
  );
}
