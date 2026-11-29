"use client";

import Link from "next/link";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { ExpenseNav } from "@/components/expense/Common";
import { isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import { CardSkeleton, EmptyState } from "@/components/ui/States";
import { describe } from "@/lib/api";
import { getMeta, projectKindLabel, type Project } from "@/lib/expense";

export default function ProjectsPage() {
  return <AppShell>{(me) => <List admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

const STATUS: Record<Project["status"], string> = { planning: "準備中", active: "進行中", done: "完了" };

/** 作品・イベントの一覧。購入申請の「目的」で選ぶ作品・イベントと同じもの。詳細で、購入品・アセット・支出・制作メンバーを確認できる。 */
function List({ admin }: { admin: boolean }) {
  const [items, setItems] = useState<Project[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setItems(m.projects)).catch((e) => { if (alive) { setError(describe(e)); setItems([]); } });
    return () => { alive = false; };
  }, []);
  return (
    <main className="page wide">
      <ExpenseNav admin={admin} />
      <h1>作品・イベント</h1>
      <p className="lead">購入申請の「目的」に紐付けた作品・イベントの一覧です。新しい作品・イベントは、購入申請の画面でその場で登録できます（作品記事の下書きも一緒に作れます）。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {items === null ? <CardSkeleton count={4} /> : items.length === 0 ? (
        !error && <EmptyState title="作品・イベントはまだありません">購入申請の画面から登録できます。</EmptyState>
      ) : (
        <ul className="items" data-testid="project-list">
          {items.map((p) => (
            <li key={p.id} className="item" data-project={p.name}>
              <div className="grow">
                <p className="expense-title"><Link href={`/projects/${p.id}`}>{p.name}</Link></p>
                <p className="asset-tags"><Badge tone="neutral" icon={false}>{projectKindLabel(p.kind)}</Badge> <Badge tone={p.status === "done" ? "neutral" : "info"} icon={false}>{STATUS[p.status]}</Badge></p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}
