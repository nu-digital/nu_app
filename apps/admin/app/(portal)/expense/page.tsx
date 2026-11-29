"use client";

import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { ExpenseNav, RequestRow, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import { EmptyState, Loading } from "@/components/ui/States";
import { describe } from "@/lib/api";
import { listRequests, type ExpenseRequest } from "@/lib/expense";

export default function ExpensePage() {
  return <AppShell>{(me) => <MyRequests admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

const MINE_ACTIONS = new Set(["draft", "returned", "approved", "purchased"]);
const DONE = new Set(["settled", "rejected", "cancelled"]);

function MyRequests({ admin }: { admin: boolean }) {
  const [items, setItems] = useState<ExpenseRequest[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let alive = true;
    listRequests(false)
      .then((r) => alive && setItems(r.items))
      .catch((e) => alive && (setError(describe(e)), setItems([])));
    return () => {
      alive = false;
    };
  }, []);

  const todo = (items ?? []).filter((r) => MINE_ACTIONS.has(r.status));
  const waiting = (items ?? []).filter((r) => !MINE_ACTIONS.has(r.status) && !DONE.has(r.status));
  const done = (items ?? []).filter((r) => DONE.has(r.status));

  return (
    <main className="page wide">
      <div className="page-head">
        <h1>購入申請</h1>
        <Button fullWidth={false} href="/expense/new">新しく申請する</Button>
      </div>
      <ExpenseNav admin={admin} />
      <p className="lead">団体のお金を使う前に、ここで申請します。承認されてから購入し、領収書を提出すると精算されます。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {items === null ? (
        <Loading />
      ) : items.length === 0 && !error ? (
        <EmptyState title="まだ申請はありません" action={<Button fullWidth={false} href="/expense/new">最初の申請をつくる</Button>}>
          作品やイベントに必要なものを買いたいときは、購入の前に申請してください。
        </EmptyState>
      ) : (
        <>
          <Section title="あなたの対応が必要" empty="いま対応が必要な申請はありません。" items={todo} />
          <Section title="承認・確認を待っています" empty="待っている申請はありません。" items={waiting} />
          {done.length > 0 && <Section title="完了・終了" empty="" items={done} />}
        </>
      )}
    </main>
  );
}

function Section({ title, empty, items }: { title: string; empty: string; items: ExpenseRequest[] }) {
  return (
    <section aria-label={title}>
      <h2>{title}（{items.length}）</h2>
      {items.length === 0 ? <p className="hint">{empty}</p> : (
        <ul className="items">{items.map((r) => <RequestRow key={r.id} r={r} href={`/expense/requests/${r.id}`} />)}</ul>
      )}
    </section>
  );
}
