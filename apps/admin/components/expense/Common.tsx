"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import type { ReactNode } from "react";

import Badge from "@/components/ui/Badge";
import { paperView, statusView, yen, type ExpenseRequest } from "@/lib/expense";

/** 申請の状態の札（色だけに頼らず、記号と文字で示す。内部の状態名は出さない）。 */
export function StatusBadge({ status }: { status: string }) {
  const v = statusView(status);
  return <Badge tone={v.tone} icon={v.icon}>{v.label}</Badge>;
}

export const isAdminRole = (roles: string[]) => roles.includes("admin") || roles.includes("owner");

/** 会計の画面の上のメニュー。管理者向けの項目は、管理者にだけ案内する（権限の強制はAPI）。 */
export function ExpenseNav({ admin }: { admin: boolean }) {
  const path = usePathname() ?? "";
  const items = [
    { href: "/expense", label: "購入申請", on: path === "/expense" || (path.startsWith("/expense/requests") && !path.startsWith("/expense/admin")) },
    { href: "/expense/new", label: "新しく申請する", on: path === "/expense/new" },
    { href: "/projects", label: "作品・イベント", on: path.startsWith("/projects") },
    ...(admin
      ? [
          { href: "/expense/admin", label: "承認・確認", on: path === "/expense/admin" },
          { href: "/expense/admin/summary", label: "予算", on: path.startsWith("/expense/admin/summary") },
          { href: "/expense/admin/sync", label: "台帳の同期", on: path.startsWith("/expense/admin/sync") },
          { href: "/expense/admin/import", label: "取り込み", on: path.startsWith("/expense/admin/import") },
          { href: "/expense/admin/buyers", label: "購入者", on: path.startsWith("/expense/admin/buyers") },
          { href: "/expense/admin/integrity", label: "整合性", on: path.startsWith("/expense/admin/integrity") },
          { href: "/expense/admin/settings", label: "会計の設定", on: path.startsWith("/expense/admin/settings") },
        ]
      : []),
  ];
  return (
    <nav className="subnav expense-nav" aria-label="会計のメニュー">
      {items.map((i) => (
        <Link key={i.href} href={i.href} className="expense-nav-link" aria-current={i.on ? "page" : undefined}>{i.label}</Link>
      ))}
    </nav>
  );
}

/** 紙の領収書の札（提出予定／受領）。紙でなければ何も出さない。 */
export function PaperBadge({ paper }: { paper?: string }) {
  const v = paperView(paper);
  return v ? <Badge tone={v.tone} icon={v.icon}>{v.label}</Badge> : null;
}

/** 管理者向けの画面で、管理者でない人に出す案内（APIも拒否する） */
export function AdminOnly() {
  return (
    <main className="page">
      <h1>管理者向けの画面です</h1>
      <p className="lead">この画面は、管理者（Admin・Owner）だけが使えます。申請の承認や予算の確認が必要なときは、管理者に声をかけてください。</p>
      <p><Link href="/expense">購入申請へ戻る</Link></p>
    </main>
  );
}

/** 一覧の1件（件名・金額・状態・次にやること）。次にやることを主役にする。 */
export function RequestRow({ r, showRequester, href, children }: { r: ExpenseRequest; showRequester?: boolean; href: string; children?: ReactNode }) {
  const total = r.actualTotalYen ?? r.plannedTotalYen;
  return (
    <li className="item expense-row" data-request={r.number} data-status={r.status}>
      <div className="grow">
        <p className="expense-next"><span className="expense-next-label">次にやること</span><strong>{r.nextAction || "お待ちください"}</strong></p>
        <p className="expense-title"><Link href={href}>{r.title || "（件名なし）"}</Link></p>
        <p className="user-id">
          {r.number}{showRequester && r.requesterName ? ` ・ ${r.requesterName}さん` : ""} ・ {yen(total)}{r.actualTotalYen !== null ? "（実額）" : ""}
        </p>
        {children}
      </div>
      <div className="expense-row-side"><StatusBadge status={r.status} /><PaperBadge paper={r.paperReceipt} /></div>
    </li>
  );
}

export function Money({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="money">
      <dt>{label}</dt>
      <dd>{value}</dd>
      {note && <dd className="money-note">{note}</dd>}
    </div>
  );
}
