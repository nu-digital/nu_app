// 開発用モックの会計APIの検査（node --test）。実APIの規則（自分の申請は承認不可・予算集計）を写せているか。
import assert from "node:assert/strict";
import test from "node:test";

import { createMock } from "./handler.ts";

const base = { kind: "purchase", purposeKind: "work", categoryId: "ec-1", projectId: "pj-2", title: "試験の購入", vendor: "", url: "", quantity: 2, unitPriceYen: 1000, shippingYen: 500, discountYen: 100, reason: "必要なため", receiptConfirmed: true };
const api = (r: ReturnType<typeof createMock>, m: string, p: string, role: "member" | "admin" | "owner" | "editor", b?: unknown) => r(m, `/api/v1${p}`, role, b);

test("申請→承認→購入報告→領収書→確認→精算の流れ。合計はサーバー（モック）が計算する", () => {
  const r = createMock();
  const c = api(r, "POST", "/expense/requests", "member", base);
  assert.equal(c.status, 201);
  const id = (c.json as { id: string; plannedTotalYen: number }).id;
  assert.equal((c.json as { plannedTotalYen: number }).plannedTotalYen, 2400);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "submitted" }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "approved" }).status, 403, "本人は承認できない");
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "admin", { to: "approved" }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "purchased", actualYen: 2400, purchasedOn: "2026-11-20" }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "receipt_submitted" }).status, 409, "transitionでは領収書の状態へ進めない");
  assert.equal(api(r, "POST", `/expense/requests/${id}/receipts`, "member").status, 201);
  const list = api(r, "GET", `/expense/requests/${id}/receipts`, "member").json as { items: { id: string; status: string }[] };
  assert.equal(list.items.length, 1);
  assert.equal((api(r, "GET", `/expense/requests/${id}`, "member").json as { request: { status: string } }).request.status, "receipt_submitted");
  assert.equal(api(r, "POST", `/expense/requests/${id}/receipts/decision`, "member", { decision: "verified" }).status, 403);
  assert.equal(api(r, "POST", `/expense/requests/${id}/receipts/decision`, "admin", { decision: "rejected" }).status, 422, "差し戻しは理由必須");
  assert.equal(api(r, "POST", `/expense/requests/${id}/receipts/decision`, "admin", { decision: "verified" }).status, 200);
  assert.equal((api(r, "GET", `/expense/requests/${id}`, "member").json as { request: { status: string } }).request.status, "receipt_verified", "確認でAPIが状態を進める");
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "admin", { to: "settled" }).status, 200);
});

test("商品情報の読み取り: 読めた項目だけ。外貨はpriceYenがnull。失敗は手入力を促す", () => {
  const r = createMock();
  const ok = api(r, "POST", "/expense/product-info", "member", { url: "https://example-shop.test/a" }).json as { product: { priceYen: number | null } };
  assert.equal(ok.product.priceYen, 1280);
  assert.equal((api(r, "POST", "/expense/product-info", "member", { url: "https://example-shop.test/usd" }).json as { product: { priceYen: number | null } }).product.priceYen, null);
  assert.equal(api(r, "POST", "/expense/product-info", "member", { url: "ftp://x" }).status, 422);
  assert.equal(api(r, "POST", "/expense/product-info", "member", { url: "https://example-shop.test/unreadable" }).status, 502);
});

test("管理者でも、自分の申請は承認・精算できない", () => {
  const r = createMock();
  const own = (api(r, "GET", "/expense/requests", "admin").json as { items: { id: string; status: string }[] }).items.find((x) => x.status === "submitted");
  assert.ok(own);
  assert.equal(api(r, "POST", `/expense/requests/${own.id}/transition`, "admin", { to: "approved" }).status, 403);
});

test("権限: 全件の一覧・集計・設定は管理者だけ。差し戻しは理由が必須", () => {
  const r = createMock();
  assert.equal(api(r, "GET", "/expense/requests?scope=all", "member").status, 403);
  assert.equal(api(r, "GET", "/expense/summary", "member").status, 403);
  assert.equal(api(r, "POST", "/expense/years", "member", { label: "x", startsOn: "2027-04-01", endsOn: "2028-03-31", budgetYen: 1 }).status, 403);
  const sub = (api(r, "GET", "/expense/requests?scope=all", "admin").json as { items: { id: string; status: string; requesterId: string }[] }).items.find((x) => x.status === "submitted" && x.requesterId === "u-editor");
  assert.ok(sub);
  assert.equal(api(r, "POST", `/expense/requests/${sub.id}/transition`, "admin", { to: "returned" }).status, 422);
});

test("申請には、領収書の確認・件名・理由・作品の紐付けが必要（422）", () => {
  const r = createMock();
  const id = (api(r, "POST", "/expense/requests", "member", { ...base, receiptConfirmed: false }).json as { id: string }).id;
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "submitted" }).status, 422);
  assert.equal(api(r, "PATCH", `/expense/requests/${id}`, "member", { ...base, projectId: "", receiptConfirmed: true }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "submitted" }).status, 422);
});

test("集計は二重計上しない（購入済・購入予定・未承認）", () => {
  const r = createMock();
  const s = api(r, "GET", "/expense/summary", "admin").json as Record<string, number>;
  assert.equal(s.remainingYen, s.budgetYen - s.purchasedYen);
  assert.equal(s.afterScheduledYen, s.remainingYen - s.scheduledYen);
});
