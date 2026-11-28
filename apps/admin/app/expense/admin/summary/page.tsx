"use client";

import { useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import { AdminOnly, ExpenseNav, Money, isAdminRole } from "@/components/expense/Common";
import Notice from "@/components/Notice";
import Select from "@/components/ui/Select";
import { Loading } from "@/components/ui/States";
import { describe } from "@/lib/api";
import { getMeta, getSummary, yen, type Breakdown, type Meta, type Summary } from "@/lib/expense";

export default function SummaryPage() {
  return <AppShell>{(me) => (isAdminRole(me.user.roles) ? <Dashboard /> : <AdminOnly />)}</AppShell>;
}

function Dashboard() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [year, setYear] = useState("");
  const [s, setS] = useState<Summary | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    getMeta().then(setMeta).catch(() => undefined);
  }, []);
  useEffect(() => {
    let alive = true;
    getSummary(year || undefined).then((v) => alive && setS(v)).catch((e) => alive && setError(describe(e)));
    return () => {
      alive = false;
    };
  }, [year]);

  return (
    <main className="page wide">
      <h1>予算</h1>
      <ExpenseNav admin />
      <p className="lead">予算は、作品やイベントのために使うものです。使い切ることは目的ではありません。「何のために使ったか」を中心に見られます。</p>
      {meta && meta.years.length > 1 && (
        <Select id="year" label="年度" value={year || s?.fiscalYear.id || ""} onChange={(v) => { setS(null); setError(""); setYear(v); }}>
          {meta.years.map((y) => <option key={y.id} value={y.id}>{y.label}</option>)}
        </Select>
      )}
      {error && <Notice kind="error">{error}</Notice>}
      {!s && !error && <Loading />}
      {s && <Body s={s} />}
    </main>
  );
}

function Body({ s }: { s: Summary }) {
  const projects = s.byProject.filter((p) => p.id !== "");
  const unlinked = s.byProject.find((p) => p.id === "");
  return (
    <>
      <section className="panel" aria-labelledby="proj-title">
        <h2 id="proj-title">何のために使ったか（作品・イベント別）</h2>
        <Legend />
        {projects.length === 0 && !unlinked ? <p className="hint">まだ支出はありません。</p> : (
          <ul className="bars" data-testid="by-project">
            {projects.map((p) => <BarRow key={p.id} b={p} max={maxOf(s.byProject)} />)}
            {unlinked && <BarRow b={{ ...unlinked, name: "紐付けなし（作品・イベントに紐付いていない支出）" }} max={maxOf(s.byProject)} />}
          </ul>
        )}
      </section>

      <section className="panel" aria-labelledby="num-title">
        <h2 id="num-title">{s.fiscalYear.label} の予算</h2>
        <dl className="expense-dl money-grid" data-testid="summary-numbers">
          <Money label="使用可能額" value={yen(s.budgetYen)} note="年度に使える予算の合計" />
          <Money label="購入済額" value={yen(s.purchasedYen)} note="購入を報告した申請（実額）" />
          <Money label="購入予定額" value={yen(s.scheduledYen)} note="承認済みで、まだ購入していない申請" />
          <Money label="未承認の申請額" value={yen(s.unapprovedYen)} note="下書き・承認待ちの申請（まだ予算には入りません）" />
          <Money label="利用可能残額" value={yen(s.remainingYen)} note="使用可能額 − 購入済額" />
          <Money label="予定反映後残額" value={yen(s.afterScheduledYen)} note="利用可能残額 − 購入予定額" />
          <Money label="未精算額" value={yen(s.unsettledYen)} note="購入済みで、まだ精算していない額" />
          <Money label="未配分予算" value={yen(s.unallocatedYen)} note="使用可能額 − カテゴリ別予算枠の合計" />
        </dl>
        <p className="hint">使用可能額のうち、購入済み {Math.round(s.consumptionRate * 100)}%（参考値です。目標ではありません）</p>
      </section>

      <section className="panel" aria-labelledby="todo-title">
        <h2 id="todo-title">手続きの状況</h2>
        <ul className="queue-counts">
          <li><strong>{s.receiptMissing}</strong>領収書が未提出</li>
          <li><strong>{s.receiptPending}</strong>領収書の確認待ち</li>
          <li><strong>{s.settlePending}</strong>精算待ち</li>
        </ul>
      </section>

      <section className="panel" aria-labelledby="cat-title">
        <h2 id="cat-title">カテゴリ別</h2>
        <Legend />
        <ul className="bars" data-testid="by-category">
          {s.byCategory.map((c) => <BarRow key={c.id} b={c} max={maxOf(s.byCategory)} showBudget />)}
        </ul>
      </section>
    </>
  );
}

const maxOf = (rows: Breakdown[]) => Math.max(1, ...rows.map((r) => Math.max(r.purchasedYen + r.scheduledYen + r.unapprovedYen, r.budgetYen ?? 0)));

/** 凡例。どの数値をどの状態から集計しているか（色と模様と文字で区別） */
function Legend() {
  return (
    <ul className="bar-legend" aria-label="凡例">
      <li><span className="sw sw-purchased" aria-hidden="true" />購入済（購入報告のあと）</li>
      <li><span className="sw sw-scheduled" aria-hidden="true" />購入予定（承認済み・未購入）</li>
      <li><span className="sw sw-unapproved" aria-hidden="true" />未承認（下書き・承認待ち）</li>
    </ul>
  );
}

function BarRow({ b, max, showBudget }: { b: Breakdown; max: number; showBudget?: boolean }) {
  const pct = (n: number) => `${Math.min(100, (n / max) * 100)}%`;
  const total = b.purchasedYen + b.scheduledYen + b.unapprovedYen;
  return (
    <li className="bar-row" data-name={b.name}>
      <div className="bar-head"><strong>{b.name}</strong><span className="user-id">{b.count}件</span></div>
      <div className="bar-track" role="img" aria-label={`${b.name}: 購入済${yen(b.purchasedYen)}、購入予定${yen(b.scheduledYen)}、未承認${yen(b.unapprovedYen)}`}>
        <span className="seg sw-purchased" style={{ width: pct(b.purchasedYen) }} />
        <span className="seg sw-scheduled" style={{ width: pct(b.scheduledYen) }} />
        <span className="seg sw-unapproved" style={{ width: pct(b.unapprovedYen) }} />
        {showBudget && b.budgetYen !== undefined && <span className="bar-budget" style={{ left: pct(b.budgetYen) }} aria-hidden="true" />}
      </div>
      <p className="bar-values">
        購入済 {yen(b.purchasedYen)} ・ 購入予定 {yen(b.scheduledYen)} ・ 未承認 {yen(b.unapprovedYen)}（計 {yen(total)}）
        {showBudget && (b.budgetYen !== undefined ? <> ・ 予算枠 {yen(b.budgetYen)}（参考: あと {yen(b.budgetYen - b.purchasedYen)}）</> : <> ・ 予算枠は未設定</>)}
      </p>
    </li>
  );
}
