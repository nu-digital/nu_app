// 開発用モックの、整合性の確認・振替の上限の設定・商品画像の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import { createMock } from "./handler.ts";

type Role = "member" | "admin" | "owner" | "editor";
const api = (r: ReturnType<typeof createMock>, m: string, p: string, role: Role, b?: unknown) => r(m, `/api/v1${p}`, role, b);

test("整合性: 管理者だけが見られる。今すぐ実行すると解消した問題が閉じ、最後の実行が更新される", () => {
  const r = createMock();
  assert.equal(api(r, "GET", "/expense/integrity", "member").status, 403);
  assert.equal(api(r, "POST", "/expense/integrity/run", "editor").status, 403);
  const a = api(r, "GET", "/expense/integrity", "admin").json as { issues: { kind: string }[]; lastRunAt: string; driveConfigured: boolean };
  assert.equal(a.issues.length, 4);
  assert.equal(a.driveConfigured, true);
  const b = api(r, "POST", "/expense/integrity/run", "admin").json as { issues: { kind: string }[] };
  assert.equal(b.issues.length, 3);
  assert.ok(!b.issues.some((x) => x.kind === "receipt_pending_long"));
});

test("振替の上限の設定: 変更でき、summaryに反映され、振替の判定が基準に従う。範囲外・不正な基準は422", () => {
  const r = createMock();
  assert.equal(api(r, "PATCH", "/expense/years/fy-2026/transfer-policy", "member", { pct: 10, basis: "per_transfer" }).status, 403);
  assert.equal(api(r, "PATCH", "/expense/years/fy-2026/transfer-policy", "admin", { pct: 101, basis: "per_transfer" }).status, 422);
  assert.equal(api(r, "PATCH", "/expense/years/fy-2026/transfer-policy", "admin", { pct: 10, basis: "other" }).status, 422);
  const ok = api(r, "PATCH", "/expense/years/fy-2026/transfer-policy", "admin", { pct: 10, basis: "per_transfer" });
  assert.equal(ok.status, 200);
  const s = api(r, "GET", "/expense/summary", "admin").json as { transferLimitPct: number; transferLimitBasis: string };
  assert.deepEqual([s.transferLimitPct, s.transferLimitBasis], [10, "per_transfer"]);
  const tr = (n: number) => ({ fromCategoryId: "ec-1", toCategoryId: "ec-3", amountYen: n, reason: "検査" });
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr(60000)).status, 422);
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr(50000)).status, 201);
  assert.equal(api(r, "POST", "/expense/years/fy-2026/transfers", "admin", tr(50000)).status, 201); // 累計は見ない
});

test("商品画像: 保存すると申請に出典つきで入り、削除で外れる。エラーは422/502/429/503", () => {
  const r = createMock();
  const put = (id: string, role: Role, sourceUrl: string, extra: object = {}) => api(r, "PUT", `/expense/requests/${id}/image`, role, { sourceUrl, ...extra });
  assert.equal(put("ex-1", "editor", "https://example.com/a.jpg").status, 404); // 他人の申請
  const ok = put("ex-1", "member", "https://example.com/a.jpg", { pageUrl: "https://example.com/p", note: "公式画像" });
  assert.equal(ok.status, 200);
  const v = ok.json as { imageMediaId: string; imageSourceUrl: string; imageNote: string };
  assert.ok(v.imageMediaId);
  assert.equal(v.imageSourceUrl, "https://example.com/p");
  assert.equal(v.imageNote, "公式画像");
  const d = api(r, "GET", "/expense/requests/ex-1", "admin").json as { request: { imageMediaId: string } };
  assert.equal(d.request.imageMediaId, v.imageMediaId);
  assert.equal(put("ex-1", "admin", "ftp://x").status, 422);
  assert.equal(put("ex-1", "admin", "https://internal.test/a.png").status, 422);
  assert.equal(put("ex-1", "admin", "https://unreadable.test/a.png").status, 502);
  assert.equal(put("ex-1", "admin", "https://limit.test/a.png").status, 429);
  assert.equal(put("ex-1", "admin", "https://nomedia.test/a.png").status, 503);
  const del = api(r, "DELETE", "/expense/requests/ex-1/image", "member");
  assert.equal((del.json as { imageMediaId: string }).imageMediaId, "");
});
