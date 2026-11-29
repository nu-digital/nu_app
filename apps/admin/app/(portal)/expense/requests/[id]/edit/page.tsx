"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { ExpenseNav, isAdminRole } from "@/components/expense/Common";
import RequestForm from "@/components/expense/RequestForm";
import Notice from "@/components/Notice";
import { Loading } from "@/components/ui/States";
import { describe } from "@/lib/api";
import { getRequest, isEditable, type ExpenseRequest } from "@/lib/expense";

export default function EditExpensePage() {
  return (
    <AppShell>
      {(me) => <Edit admin={isAdminRole(me.user.roles)} userId={me.user.id} />}
    </AppShell>
  );
}

function Edit({ admin, userId }: { admin: boolean; userId: string }) {
  const { id } = useParams<{ id: string }>();
  const [r, setR] = useState<ExpenseRequest | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let alive = true;
    getRequest(id).then((d) => alive && setR(d.request)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, [id]);

  const back = <p><Link href={`/expense/requests/${id}`}>← 申請の詳細へ</Link></p>;
  if (error) return <main className="page"><Notice kind="error">{error}</Notice>{back}</main>;
  if (!r) return <main className="page"><Loading /></main>;
  const blocked = r.requesterId !== userId ? "申請した本人だけが直せます。" : !isEditable(r.status) ? "申請したあとは内容を直せません。直す必要があるときは、差し戻されてから直せます。" : "";
  return (
    <main className="page wide">
      {back}
      <h1>申請を直す</h1>
      <ExpenseNav admin={admin} />
      {blocked ? <Notice kind="error">{blocked}</Notice> : <RequestForm existing={r} />}
    </main>
  );
}
