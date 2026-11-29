"use client";

import Link from "next/link";

import { StatusBadge } from "@/components/expense/Common";
import Badge from "@/components/ui/Badge";
import {
  STATUS_SEGMENTS, monthLabel, monthlyWidths, segmentWidths, statusTotal, usedRateText, yen,
  type BudgetTransfer, type ByStatus, type CategoryBudget, type MonthlyAmount, type RecentRequest,
} from "@/lib/expense";

const when = (s: string) => s.slice(0, 16).replace("T", " ");

/** 状態別の金額（二重計上なし）。積み上げバー＋凡例（色・模様・文字・金額）。 */
export function StatusStack({ b }: { b: ByStatus }) {
  const total = statusTotal(b);
  const w = segmentWidths(b);
  return (
    <div data-testid="by-status">
      <div className="bar-track stack" role="img" aria-label={`状態別の金額（合計 ${yen(total)}）: ${STATUS_SEGMENTS.map((s) => `${s.label} ${yen(b[s.key])}`).join("、")}`}>
        {STATUS_SEGMENTS.map((s, i) => w[i] > 0 && <span key={s.key} className={`seg ${s.cls}`} style={{ width: `${w[i]}%` }} />)}
      </div>
      {total === 0 && <p className="hint">この年度には、まだ申請がありません。</p>}
      <ul className="status-legend">
        {STATUS_SEGMENTS.map((s) => (
          <li key={s.key}>
            <span className={`sw ${s.cls}`} aria-hidden="true" />
            <span className="status-legend-text"><strong>{s.label}</strong><span className="user-id">{s.note}</span></span>
            <span className="status-legend-yen">{yen(b[s.key])}</span>
          </li>
        ))}
      </ul>
      <p className="hint">合計 {yen(total)}。ひとつの申請は、いまの状態のひとつにだけ数えます（二重には数えません）。</p>
    </div>
  );
}

/** カテゴリ別: 当初予算・現在の予算枠（振替後）・使用額・残額。使用率は参考値として小さく出す。 */
export function CategoryList({ rows }: { rows: CategoryBudget[] }) {
  if (rows.length === 0) return <p className="hint">予算枠が設定されたカテゴリはありません。</p>;
  return (
    <ul className="cat-list" data-testid="by-category">
      {rows.map((c) => {
        const max = Math.max(1, c.budgetYen, c.purchasedYen + c.scheduledYen);
        const pct = (n: number) => `${Math.min(100, (n / max) * 100)}%`;
        const outside = c.budgetYen === 0 && c.initialYen === 0;
        return (
          <li key={c.id || "none"} className="cat-row" data-name={c.name}>
            <div className="bar-head">
              <strong>{c.name}</strong>
              {outside ? <Badge tone="neutral" icon="・">予算外</Badge> : <span className="user-id" title="予算に対する購入済みの割合。目標ではありません">使用率 {usedRateText(c)}（参考）</span>}
            </div>
            <div className="bar-track" role="img" aria-label={`${c.name}: 購入済${yen(c.purchasedYen)}、購入予定${yen(c.scheduledYen)}、予算枠${yen(c.budgetYen)}`}>
              <span className="seg sw-purchased" style={{ width: pct(c.purchasedYen) }} />
              <span className="seg sw-scheduled" style={{ width: pct(c.scheduledYen) }} />
              {!outside && <span className="bar-budget" style={{ left: pct(c.budgetYen) }} aria-hidden="true" />}
            </div>
            <dl className="cat-nums">
              <div><dt>当初予算</dt><dd>{yen(c.initialYen)}</dd></div>
              <div><dt>現在の予算枠</dt><dd>{yen(c.budgetYen)}{c.budgetYen !== c.initialYen && !outside && <span className="user-id">（振替後）</span>}</dd></div>
              <div><dt>使用額（購入済み）</dt><dd>{yen(c.purchasedYen)}</dd></div>
              <div><dt>購入予定</dt><dd>{yen(c.scheduledYen)}</dd></div>
              <div><dt>残額</dt><dd>{yen(c.remainingYen)}</dd></div>
            </dl>
          </li>
        );
      })}
    </ul>
  );
}

/** 月別の支出推移（購入済み以降の実額。購入日の月）。横棒＋値ラベル。 */
export function MonthlyBars({ rows }: { rows: MonthlyAmount[] }) {
  if (rows.length === 0) return <p className="hint">購入済みの支出はまだありません。</p>;
  const w = monthlyWidths(rows);
  return (
    <ul className="month-bars" data-testid="monthly" aria-label="月別の支出">
      {rows.map((m, i) => (
        <li key={m.month} data-month={m.month}>
          <span className="month-name">{monthLabel(m.month)}</span>
          <span className="month-track" role="img" aria-label={`${monthLabel(m.month)}: ${yen(m.amountYen)}（${m.count}件）`}><span className="month-fill" style={{ width: `${w[i]}%` }} /></span>
          <span className="month-val">{yen(m.amountYen)}<span className="user-id"> {m.count}件</span></span>
        </li>
      ))}
    </ul>
  );
}

export function TransferHistory({ rows }: { rows: BudgetTransfer[] }) {
  if (rows.length === 0) return <p className="hint">予算の振替はまだありません。</p>;
  return (
    <ol className="history transfer-history" data-testid="transfer-history">
      {rows.map((t) => (
        <li key={t.id}>
          <span className="history-when">{when(t.at)}</span> <strong>{t.from} → {t.to}</strong> {yen(t.amountYen)}
          {t.overLimitConfirmed && <> <Badge tone="warning" icon="!">上限超過を確認して実施</Badge></>}
          <span className="user-id"> {t.actor}さん</span>
          {t.reason && <p className="history-note">{t.reason}</p>}
        </li>
      ))}
    </ol>
  );
}

export function RecentList({ rows }: { rows: RecentRequest[] }) {
  if (rows.length === 0) return <p className="hint">申請はまだありません。</p>;
  return (
    <ul className="items" data-testid="recent">
      {rows.map((r) => (
        <li key={r.id} className="item expense-card" data-request={r.number}>
          <div className="grow">
            <p className="expense-title"><Link href={`/expense/requests/${r.id}`}>{r.title || "（件名なし）"}</Link> <StatusBadge status={r.status} /></p>
            <p className="user-id">{r.number} ・ {r.requester}さん ・ {yen(r.amountYen)} ・ {when(r.createdAt)}</p>
          </div>
        </li>
      ))}
    </ul>
  );
}
