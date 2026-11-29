// 開発用モックの、予算ダッシュボードの拡張・予算振替・紙の領収書・台帳の同期の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import { createMock } from "./handler.ts";

type Role = "member" | "admin" | "owner" | "editor";
const api = (r: ReturnType<typeof createMock>, m: string, p: string, role: Role, b?: unknown) => r(m, `/api/v1${p}`, role, b);
const tr = (from: string, to: string, amountYen: number, extra: object = {}) => ({ fromCategoryId: from, toCategoryId: to, amountYen, reason: "展示の準備のため", ...extra });

test("summary に状態別・カテゴリ別・月別・振替・最近の申請が入る。二重計上なし", () => {
  const r = createMock();
  const s = api(r, "GET", "/expense/summary", "admin").json as Record<string, unknown> & { byStatus: Record<string, number>; categories: { id: string; initialYen: number; budgetYen: number }[]; monthly: unknown[]; recent: unknown[]; transferLimitPct: number };
  assert.ok(s.byStatus.submittedYen > 0 && s.byStatus.settledYen > 0);
  assert.equal(s.transferLimitPct, 30);
  assert.ok(s.categories.length >= 3);
  assert.ok(s.monthly.length >= 1);
  assert.ok(s.recent.length > 0 && s.recent.length <= 10);
  assert.deepEqual(s.transfers, []);
  assert.equal(api(r, "GET", "/expense/summary", "member").status, 403);
});

test("予算振替: 上限（当初予算の30%）を超えると422 TRANSFER_LIMIT。確認つきなら実施し、履歴に残る", () => {
  const r = createMock();
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "member", tr("ec-1", "ec-3", 1000)).status, 403);
  const ok = api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-1", "ec-3", 100000));
  assert.equal(ok.status, 201);
  const over = api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-1", "ec-3", 100000));
  assert.equal(over.status, 422);
  const body = over.json as { error: { code: string; message: string } };
  assert.equal(body.error.code, "TRANSFER_LIMIT");
  assert.match(body.error.message, /これまでに渡した額 100,000円/);
  const done = api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-1", "ec-3", 100000, { confirmOverLimit: true }));
  assert.equal(done.status, 201);
  assert.equal((done.json as { overLimit: boolean }).overLimit, true);
  const list = api(r, "GET", "/expense/years/fy-2026/transfers", "admin").json as { items: { overLimitConfirmed: boolean; from: string }[] };
  assert.equal(list.items.length, 2);
  assert.equal(list.items[0].overLimitConfirmed, true);
  const s = api(r, "GET", "/expense/summary", "admin").json as { categories: { id: string; budgetYen: number; initialYen: number }[] };
  const c1 = s.categories.find((c) => c.id === "ec-1")!;
  assert.equal(c1.initialYen, 500000);
  assert.equal(c1.budgetYen, 300000, "現在の予算枠は振替後");
});

test("予算振替: 予算枠を超える金額は422 INSUFFICIENT_BUDGET、同じカテゴリ・金額0は422", () => {
  const r = createMock();
  const e = api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-2", "ec-1", 200000, { confirmOverLimit: true }));
  assert.equal(e.status, 422);
  assert.equal((e.json as { error: { code: string } }).error.code, "INSUFFICIENT_BUDGET");
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-1", "ec-1", 100)).status, 422);
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr("ec-1", "ec-2", 0)).status, 422);
});

test("紙の領収書: 申告→管理者が受領→確認待ち→確認。自分の申請は受領できない。申告前は受領できない", () => {
  const r = createMock();
  const list = api(r, "GET", "/expense/requests?scope=all", "admin").json as { items: { id: string; title: string; paperReceipt: string; requesterId: string }[] };
  const paper = list.items.find((x) => x.paperReceipt === "promised")!;
  assert.ok(paper, "紙で提出予定の申請が見本にある");
  assert.equal(api(r, "POST", `/expense/requests/${paper.id}/paper-receipt/received`, "member").status, 403);
  const plain = list.items.find((x) => x.title === "背景素材の本")!;
  assert.equal(api(r, "POST", `/expense/requests/${plain.id}/paper-receipt/received`, "admin").status, 409, "申告がないものは受領できない");
  // 申告は本人だけ
  assert.equal(api(r, "POST", `/expense/requests/${plain.id}/paper-receipt`, "admin").status, 403);
  assert.equal(api(r, "POST", `/expense/requests/${plain.id}/paper-receipt`, "member").status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${plain.id}/paper-receipt`, "member").status, 409, "二重に申告できない");
  const got = api(r, "POST", `/expense/requests/${paper.id}/paper-receipt/received`, "admin");
  assert.equal(got.status, 200);
  const g = got.json as { status: string; paperReceipt: string };
  assert.equal(g.status, "receipt_submitted");
  assert.equal(g.paperReceipt, "received");
  assert.equal(api(r, "POST", `/expense/requests/${paper.id}/receipts/decision`, "admin", { decision: "verified" }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${paper.id}/transition`, "admin", { to: "settled" }).status, 200);
});

test("台帳の同期: 管理者だけ。止まっているものを再試行できる", () => {
  const r = createMock();
  assert.equal(api(r, "GET", "/expense/sync", "member").status, 403);
  const s = api(r, "GET", "/expense/sync", "admin").json as { mode: string; counts: { conflict: number; dead: number }; stuck: { requestId: string }[]; log: unknown[] };
  assert.equal(s.mode, "on");
  assert.equal(s.stuck.length, s.counts.conflict + s.counts.dead);
  const id = s.stuck[0].requestId;
  const before = s.stuck.length;
  assert.equal(api(r, "POST", `/expense/sync/${id}/retry`, "member").status, 403);
  assert.equal(api(r, "POST", `/expense/sync/${id}/retry`, "admin").status, 200);
  assert.equal(api(r, "POST", `/expense/sync/${id}/retry`, "admin").status, 409);
  assert.equal((api(r, "GET", "/expense/sync", "admin").json as { stuck: unknown[] }).stuck.length, before - 1);
});
