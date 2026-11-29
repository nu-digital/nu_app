"use client";

import Link from "next/link";

import AppShell from "@/components/AppShell";
import { ExpenseNav, isAdminRole } from "@/components/expense/Common";
import RequestForm from "@/components/expense/RequestForm";

export default function NewExpensePage() {
  return (
    <AppShell>
      {(me) => (
        <main className="page wide">
          <p><Link href="/expense">← 購入申請へ</Link></p>
          <h1>購入を申請する</h1>
          <ExpenseNav admin={isAdminRole(me.user.roles)} />
          <p className="lead">購入の前に申請します。承認されてから購入してください。</p>
          <RequestForm />
        </main>
      )}
    </AppShell>
  );
}
