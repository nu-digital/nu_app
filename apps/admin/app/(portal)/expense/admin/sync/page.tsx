"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import { Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { getSync, retrySync, syncActionLabel, syncModeView, syncStuckView, type SyncStatus } from "@/lib/expense";

export default function SyncPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Sync /> : <AdminOnly />)}</AppShell>;
}

const when = (s: string) => s.slice(0, 16).replace("T", " ");

function Sync() {
  const toast = useToast();
  const [d, setD] = useState<SyncStatus | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [version, setVersion] = useState(0);
  const reload = useCallback(() => setVersion((v) => v + 1), []);

  useEffect(() => {
    let alive = true;
    getSync().then((v) => alive && setD(v)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, [version]);

  async function retry(requestId: string, number: string) {
    if (busy) return;
    setBusy(requestId);
    setError("");
    try {
      await retrySync(requestId);
      toast("success", `${number} を再試行の待ちに戻しました。`);
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy("");
      reload();
    }
  }

  const mode = d ? syncModeView(d.mode) : null;
  return (
    <main className="page wide">
      <h1>台帳の同期</h1>
      <ExpenseNav admin />
      <p className="lead">承認以降の申請を、台帳（Google Sheets）へ反映する仕組みの状況です。申請そのものの正本はこのアプリで、台帳は写しです。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {!d && !error && <Loading />}
      {d && mode && (
        <>
          <section className="panel" aria-labelledby="sy-mode">
            <h2 id="sy-mode">いまの状態</h2>
            <p data-testid="sync-mode"><Badge tone={mode.tone} icon={d.mode === "on" ? "✓" : d.mode === "dry-run" ? "…" : "－"}>{mode.label}</Badge> <span className="sync-mode-note">{mode.note}</span></p>
            {d.mode === "off" && <p className="hint">同期は無効です。有効にするには、運用担当者がサーバーの設定（SHEETS_SYNC_MODE）を変更します。</p>}
            <ul className="queue-counts" aria-label="同期の件数">
              <li><strong>{d.counts.done}</strong>反映済み</li>
              <li><strong>{d.counts.pending}</strong>反映待ち</li>
              <li><strong>{d.counts.conflict}</strong>競合で停止</li>
              <li><strong>{d.counts.dead}</strong>失敗</li>
            </ul>
          </section>

          <section className="panel" aria-labelledby="sy-stuck">
            <h2 id="sy-stuck">止まっているもの（{d.stuck.length}）</h2>
            {d.stuck.length === 0 ? <p className="hint">止まっている同期はありません。</p> : (
              <ul className="items" data-testid="sync-stuck">
                {d.stuck.map((x) => {
                  const v = syncStuckView(x.status);
                  return (
                    <li key={x.requestId} className="item expense-card" data-request={x.number}>
                      <div className="grow">
                        <p className="expense-title"><Link href={`/expense/requests/${x.requestId}`}>{x.number}</Link> <Badge tone={v.tone} icon={x.status === "dead" ? "✕" : "!"}>{v.label}</Badge></p>
                        <p className="user-id">試行 {x.attempts}回 ・ 最終更新 {when(x.updatedAt)}</p>
                        <p className="sync-help">{v.help}</p>
                        {x.lastError && <p className="sync-error"><strong>理由:</strong> {x.lastError}</p>}
                      </div>
                      {v.retry && (
                        <div className="expense-row-side">
                          <Button variant="default" fullWidth={false} disabled={busy !== ""} onClick={() => void retry(x.requestId, x.number)}>再試行する</Button>
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          <section className="panel" aria-labelledby="sy-log">
            <h2 id="sy-log">直近の履歴</h2>
            {d.log.length === 0 ? <p className="hint">履歴はまだありません。</p> : (
              <ol className="history sync-log" data-testid="sync-log">
                {d.log.map((l, i) => (
                  <li key={i}>
                    <span className="history-when">{when(l.at)}</span> <strong>{l.number || "（申請なし）"}</strong> {syncActionLabel(l.action)}
                    <span className="user-id"> {syncModeView(l.mode).label}</span>
                    {l.detail && <p className="history-note">{l.detail}</p>}
                  </li>
                ))}
              </ol>
            )}
          </section>
        </>
      )}
    </main>
  );
}
