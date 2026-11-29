// 開発用モック: 会計の予算ダッシュボードの拡張・予算振替・紙の領収書・台帳の同期（docs/API.md「6. 会計」の契約に合わせた簡易版）。
// 状態（年度・予算枠・申請）は expense.ts のものを共有する。上限の規則・内訳の文言は services/api/internal/api/expense_budget.go を写したもの。
// 本物の認可の検査には使わない。
import type { MockResponse } from "./handler.ts";
import { ROLE_USERS, type Role } from "./fixtures.ts";

type ReqLike = { id: string; seq: number; fiscalYearId: string; status: string; requesterId: string; categoryId: string; title: string; plannedTotalYen: number; actualTotalYen: number | null; purchasedOn: string | null; createdAt: string; paperReceipt?: string; version: number };
export type BudgetState = {
  now: string;
  years: { id: string; label: string }[];
  categories: { id: string; name: string }[];
  alloc: Record<string, Record<string, number>>;
  reqs: ReqLike[];
  find: (id: string) => ReqLike | undefined;
  view: (r: never, role: Role) => unknown;
  push: (id: string, actor: string, action: string, from: string, to: string, note?: string) => void;
  nameOf: (id: string) => string;
  /** 振替の上限（暫定）。PATCH /expense/years/{id}/transfer-policy で変わる（mock/expense-extras.ts が持つ） */
  policy: { pct: number; basis: "initial_outflow" | "current_outflow" | "per_transfer" };
};
type Transfer = { id: string; yearId: string; at: string; fromId: string; toId: string; amountYen: number; reason: string; overLimitConfirmed: boolean; actorId: string };
type Stuck = { number: string; requestId: string; status: "conflict" | "dead" | "pending"; attempts: number; lastError: string; updatedAt: string };

const yenStr = (n: number) => Math.trunc(n).toLocaleString("ja-JP");
const err = (status: number, code: string, message: string): MockResponse => ({ status, json: { error: { code, message } } });
const PURCHASED = ["purchased", "receipt_submitted", "receipt_verified", "settled"];

export function createBudgetMock(st: BudgetState) {
  // 当初予算（振替の上限の基準）。予算枠が PUT で再設定されたら、当初予算も更新する（実APIと同じ）。
  const initial: Record<string, Record<string, number>> = JSON.parse(JSON.stringify(st.alloc));
  const transfers: Transfer[] = [];
  const numberOf = (r: ReqLike) => `EX-${String(r.seq).padStart(4, "0")}`;
  const amt = (r: ReqLike) => r.actualTotalYen ?? r.plannedTotalYen;

  const stuck: Stuck[] = [
    { number: "EX-0006", requestId: "ex-6", status: "conflict", attempts: 1, lastError: "台帳の該当行が手で編集されています（金額の列が一致しません）", updatedAt: st.now },
    { number: "EX-0005", requestId: "ex-5", status: "dead", attempts: 8, lastError: "Google Sheets API: 一時的なエラーが続きました（503）", updatedAt: st.now },
  ];
  const syncLog: { at: string; number: string; mode: string; action: string; detail: string }[] = [
    { at: st.now, number: "EX-0006", mode: "on", action: "conflict", detail: "手編集を検知したため停止" },
    { at: st.now, number: "EX-0003", mode: "on", action: "upsert", detail: "" },
  ];
  const syncCounts = () => ({ pending: 0, done: 4, conflict: stuck.filter((x) => x.status === "conflict").length, dead: stuck.filter((x) => x.status === "dead").length });

  const catName = (id: string) => (id === "" ? "（カテゴリなし）" : (st.categories.find((c) => c.id === id)?.name ?? "不明"));
  const transferView = (t: Transfer) => ({ id: t.id, at: t.at, from: catName(t.fromId), to: catName(t.toId), amountYen: t.amountYen, reason: t.reason, overLimitConfirmed: t.overLimitConfirmed, actor: st.nameOf(t.actorId) });

  /** summary に足す項目（GET /expense/summary の追加分） */
  function summaryExtra(yearId: string) {
    const rows = st.reqs.filter((r) => r.fiscalYearId === yearId);
    let submitted = 0, approved = 0, purchased = 0, settled = 0;
    for (const r of rows) {
      if (r.status === "submitted") submitted += r.plannedTotalYen;
      else if (r.status === "approved") approved += r.plannedTotalYen;
      else if (["purchased", "receipt_submitted", "receipt_verified"].includes(r.status)) purchased += amt(r);
      else if (r.status === "settled") settled += amt(r);
    }
    const al = st.alloc[yearId] ?? {};
    const ini = initial[yearId] ?? {};
    const part = (catId: string) => {
      const m = rows.filter((r) => r.categoryId === catId);
      return {
        purchasedYen: m.filter((r) => PURCHASED.includes(r.status)).reduce((a, r) => a + amt(r), 0),
        scheduledYen: m.filter((r) => r.status === "approved").reduce((a, r) => a + r.plannedTotalYen, 0),
        unapprovedYen: m.filter((r) => r.status === "submitted").reduce((a, r) => a + r.plannedTotalYen, 0),
      };
    };
    const categories: Record<string, unknown>[] = Object.keys(al).map((id) => {
      const p = part(id), b = al[id];
      return { id, name: catName(id), initialYen: ini[id] ?? b, budgetYen: b, ...p, remainingYen: b - p.purchasedYen, afterScheduledYen: b - p.purchasedYen - p.scheduledYen, usedRate: b > 0 ? p.purchasedYen / b : 0 };
    });
    const outside = [...new Set(rows.map((r) => r.categoryId))].filter((id) => !(id in al)).map((id) => ({ id, ...part(id) })).filter((p) => p.purchasedYen + p.scheduledYen + p.unapprovedYen > 0);
    for (const p of outside) categories.push({ ...p, name: catName(p.id), initialYen: 0, budgetYen: 0, remainingYen: -p.purchasedYen, afterScheduledYen: -p.purchasedYen - p.scheduledYen, usedRate: 0 });
    const byMonth = new Map<string, { amountYen: number; count: number }>();
    for (const r of rows) {
      if (!PURCHASED.includes(r.status) || !r.purchasedOn) continue;
      const k = r.purchasedOn.slice(0, 7), c = byMonth.get(k) ?? { amountYen: 0, count: 0 };
      byMonth.set(k, { amountYen: c.amountYen + amt(r), count: c.count + 1 });
    }
    return {
      byStatus: { submittedYen: submitted, approvedYen: approved, purchasedYen: purchased, settledYen: settled },
      categories,
      monthly: [...byMonth.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([month, v]) => ({ month, ...v })),
      transfers: transfers.filter((t) => t.yearId === yearId).map(transferView).reverse(),
      recent: [...rows].reverse().slice(0, 10).map((r) => ({ id: r.id, number: numberOf(r), title: r.title, status: r.status, amountYen: amt(r), requester: st.nameOf(r.requesterId), createdAt: r.createdAt })),
      transferLimitPct: st.policy.pct,
      transferLimitBasis: st.policy.basis,
    };
  }

  /** 予算枠が PUT で再設定されたとき（当初予算を更新し、振替を反映した現在の枠にする） */
  function resetBudget(yearId: string) {
    initial[yearId] = { ...(st.alloc[yearId] ?? {}) };
    transfers.splice(0, transfers.length, ...transfers.filter((t) => t.yearId !== yearId));
  }

  /** 該当しなければ null */
  function handle(method: string, p: string, _q: URLSearchParams, b: Record<string, unknown>, role: Role): MockResponse | null {
    const isAdmin = role === "admin" || role === "owner";
    const me = ROLE_USERS[role];
    const forbidden = () => err(403, "FORBIDDEN", "この操作を行う権限がありません。");
    let m: RegExpMatchArray | null;

    if ((m = p.match(/^\/expense\/years\/([^/]+)\/transfers$/))) {
      if (!isAdmin) return forbidden();
      const yearId = m[1];
      if (!st.years.some((y) => y.id === yearId)) return err(404, "NOT_FOUND", "見つかりません");
      if (method === "GET") return { status: 200, json: { items: transfers.filter((t) => t.yearId === yearId).map(transferView).reverse() } };
      if (method !== "POST") return null;
      const from = String(b.fromCategoryId ?? ""), to = String(b.toCategoryId ?? ""), amount = b.amountYen;
      const reason = String(b.reason ?? "").trim();
      if (!from || !to || from === to) return err(422, "VALIDATION", "振替元と振替先は、別のカテゴリを選んでください");
      if (!Number.isInteger(amount) || Number(amount) <= 0) return err(422, "VALIDATION", "金額は1円以上の整数で入力してください");
      if (!reason) return err(422, "VALIDATION", "理由を入力してください");
      const al = (st.alloc[yearId] ??= {});
      const ini = (initial[yearId] ??= { ...al });
      const n = Number(amount);
      if (!(from in al)) return err(422, "VALIDATION", "振替元に予算枠がありません");
      if (n > al[from]) return err(422, "INSUFFICIENT_BUDGET", `振替元の予算枠（${yenStr(al[from])}円）を超える金額は移せません`);
      const { pct, basis } = st.policy;
      const base = basis === "current_outflow" ? al[from] : (ini[from] ?? al[from]);
      const limit = Math.floor((base * pct) / 100);
      const out = transfers.filter((t) => t.yearId === yearId && t.fromId === from).reduce((a, t) => a + t.amountYen, 0);
      const compared = basis === "per_transfer" ? n : out + n;
      const over = compared > limit;
      if (over && b.confirmOverLimit !== true) {
        const baseName = basis === "current_outflow" ? "現在の予算枠" : "当初予算";
        return err(422, "TRANSFER_LIMIT", `振替の上限（${baseName}${yenStr(base)}円の${pct}%＝${yenStr(limit)}円${basis === "per_transfer" ? "・1回あたり" : ""}）を超えます。これまでに渡した額 ${yenStr(out)}円・今回 ${yenStr(n)}円。制度上問題ないことを確認した場合だけ、確認のチェックを付けて実行してください`);
      }
      al[from] -= n;
      al[to] = (al[to] ?? 0) + n;
      ini[to] ??= 0;
      const t: Transfer = { id: `bt-${transfers.length + 1}`, yearId, at: st.now, fromId: from, toId: to, amountYen: n, reason, overLimitConfirmed: over, actorId: me.id };
      transfers.push(t);
      return { status: 201, json: { id: t.id, amountYen: n, overLimit: over, limitYen: limit, transferredOutYen: out + n, fromBudgetYen: al[from], toBudgetYen: al[to] } };
    }

    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/paper-receipt(\/received)?$/)) && method === "POST") {
      const r = st.find(m[1]);
      if (!r || (r.requesterId !== me.id && !isAdmin)) return err(404, "NOT_FOUND", "見つかりません");
      if (!m[2]) {
        if (r.requesterId !== me.id) return forbidden();
        if (r.status !== "purchased" || r.paperReceipt) return err(409, "INVALID_STATE", "購入報告の後で、紙の領収書をまだ申告していないときだけ使えます");
        r.paperReceipt = "promised";
        st.push(r.id, me.id, "paper_receipt_promised", r.status, r.status, "紙の領収書を管理者に直接渡す予定");
        return { status: 200, json: st.view(r as never, role) };
      }
      if (!isAdmin) return forbidden();
      if (r.requesterId === me.id) return forbidden();
      if (r.status !== "purchased" || r.paperReceipt !== "promised") return err(409, "INVALID_STATE", "紙で提出すると申告された購入だけ、受領を記録できます");
      r.paperReceipt = "received";
      r.status = "receipt_submitted";
      r.version++;
      st.push(r.id, me.id, "paper_receipt_received", "purchased", "receipt_submitted", "紙の領収書の原本を受領");
      return { status: 200, json: st.view(r as never, role) };
    }

    if (p === "/expense/sync" && method === "GET") {
      if (!isAdmin) return forbidden();
      return { status: 200, json: { mode: "on", counts: syncCounts(), stuck, log: syncLog } };
    }
    if ((m = p.match(/^\/expense\/sync\/([^/]+)\/retry$/)) && method === "POST") {
      if (!isAdmin) return forbidden();
      const i = stuck.findIndex((x) => x.requestId === m![1] && x.status !== "pending");
      if (i < 0) return err(409, "NOT_STUCK", "再試行が必要な同期ではありません");
      syncLog.unshift({ at: st.now, number: stuck[i].number, mode: "on", action: "retry", detail: "再試行の待ちに戻した" });
      stuck.splice(i, 1);
      return { status: 200, json: { ok: true } };
    }
    return null;
  }
  return { handle, summaryExtra, resetBudget };
}
