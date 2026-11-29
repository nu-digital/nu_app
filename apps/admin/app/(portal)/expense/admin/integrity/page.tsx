"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { EmptyState, Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { getIntegrity, integrityKind, integrityLink, integrityResultText, runIntegrity, type IntegrityStatus } from "@/lib/expense-ops";

export default function IntegrityPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Integrity /> : <AdminOnly />)}</AppShell>;
}

const when = (s: string) => s.slice(0, 16).replace("T", " ");

function Integrity() {
  const toast = useToast();
  const [d, setD] = useState<IntegrityStatus | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState("");
  const load = useCallback(async () => setD(await getIntegrity()), []);

  useEffect(() => {
    let alive = true;
    getIntegrity().then((v) => alive && setD(v)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, []);

  async function run() {
    if (busy) return;
    setBusy(true);
    setError("");
    setResult("");
    try {
      const v = await runIntegrity();
      setD(v);
      const n = (v.issues ?? []).length;
      setResult(integrityResultText(n));
      toast("success", `確認しました。${integrityResultText(n)}`);
    } catch (e) {
      setError(describe(e));
      try { await load(); } catch { /* 一覧の更新に失敗しても、エラーは上に出す */ }
    } finally {
      setBusy(false);
    }
  }

  const issues = d?.issues ?? [];
  return (
    <main className="page wide">
      <h1>整合性の確認</h1>
      <ExpenseNav admin />
      <p className="lead">領収書・台帳・精算の記録に、食い違いがないかを確かめます。<strong>読み取りだけで、自動では何も直しません。</strong>6時間ごとに自動で確認し、新しい問題は管理者に通知されます。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {!d && !error && <Loading />}
      {d && (
        <>
          <section className="panel" aria-labelledby="ig-run">
            <h2 id="ig-run">確認の状況</h2>
            <p data-testid="integrity-last">{d.lastRunAt ? <>最後の確認: <strong>{when(d.lastRunAt)}</strong>（領収書 {d.receiptsChecked}件・Drive上のファイル {d.driveChecked}件を確認）</> : "まだ確認されていません。"}</p>
            {!d.driveConfigured && <p className="notice-inline" data-testid="drive-unconfigured"><strong>Google連携が未設定のため、Driveの確認はしていません。</strong>領収書のファイルの有無は確かめられていません。</p>}
            <div className="expense-actions">
              <Button fullWidth={false} disabled={busy} onClick={() => void run()}>{busy ? "確認しています…" : "今すぐ確認する"}</Button>
            </div>
            <div aria-live="polite">{result && <p className="hint" data-testid="integrity-result">確認の結果: {result}</p>}</div>
          </section>

          <section className="panel" aria-labelledby="ig-list">
            <h2 id="ig-list">開いている問題（{issues.length}）</h2>
            {issues.length === 0 ? (
              <EmptyState title="問題は見つかっていません">{d.lastRunAt ? "領収書・台帳・精算の記録に、食い違いは見つかりませんでした。" : "「今すぐ確認する」を押すと、確認します。"}</EmptyState>
            ) : (
              <ul className="items" data-testid="integrity-issues">
                {issues.map((i) => {
                  const k = integrityKind(i.kind);
                  const link = integrityLink(i);
                  return (
                    <li key={i.id} className="item expense-card" data-kind={i.kind}>
                      <div className="grow">
                        <p className="expense-title"><Badge tone={k.tone} icon={k.tone === "danger" ? "✕" : "!"}>{k.label}</Badge></p>
                        {i.detail && <p data-testid="issue-detail">{i.detail}</p>}
                        <p className="user-id">見つかった日時 {when(i.firstSeen)}</p>
                        <p className="sync-help"><strong>対処:</strong> {k.help}</p>
                        {link && <p><Link href={link.href}>{link.label}</Link></p>}
                      </div>
                    </li>
                  );
                })}
              </ul>
            )}
            <p className="hint">問題が解消すると、次の確認で自動的に閉じます。Driveへの問い合わせに失敗した回は、「ファイルが無い」とは判断しません。</p>
          </section>
        </>
      )}
    </main>
  );
}
