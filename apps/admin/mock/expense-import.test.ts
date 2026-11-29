// 開発用モックの、取り込みジョブ・購入者の紐付け・未精算の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import { createMock } from "./handler.ts";

type Role = "member" | "admin" | "owner" | "editor";
const api = (r: ReturnType<typeof createMock>, m: string, p: string, role: Role, b?: unknown) => r(m, `/api/v1${p}`, role, b);
const code = (res: { json?: unknown }) => (res.json as { error: { code: string } }).error.code;

test("取り込み: 管理者だけ。202で始まり、GETを繰り返すと完了し、実行中は409 BUSY", () => {
  const r = createMock();
  assert.equal(api(r, "POST", "/expense/imports", "member", { kind: "ledger", mode: "dry_run", csv: "a" }).status, 403);
  assert.equal(api(r, "POST", "/expense/imports", "admin", { kind: "ledger", mode: "dry_run", csv: "" }).status, 422);
  assert.equal(code(api(r, "POST", "/expense/imports", "admin", { kind: "ledger", mode: "apply", csv: "a" })), "DRY_RUN_REQUIRED");
  const s = api(r, "POST", "/expense/imports", "admin", { kind: "ledger", mode: "dry_run", csv: "a,b" });
  assert.equal(s.status, 202);
  const { id } = s.json as { id: string; status: string };
  assert.equal(code(api(r, "POST", "/expense/imports", "admin", { kind: "enrichment", mode: "dry_run" })), "BUSY");
  assert.equal((api(r, "GET", `/expense/imports/${id}`, "admin").json as { status: string }).status, "running");
  const j = api(r, "GET", `/expense/imports/${id}`, "admin").json as { status: string; report: { applied: boolean; purchasedYen: number } };
  assert.equal(j.status, "done");
  assert.equal(j.report.applied, false);
  assert.equal(j.report.purchasedYen, 436516);
  const list = api(r, "GET", "/expense/imports", "owner").json as { items: { id: string }[] };
  assert.equal(list.items[0].id, id);
});

test("取り込み: 問題のあるCSVは保留（held）で問題の一覧を返し、画像補完は上限で止まる", () => {
  const r = createMock();
  const run = (b: object) => {
    const { id } = api(r, "POST", "/expense/imports", "admin", b).json as { id: string };
    api(r, "GET", `/expense/imports/${id}`, "admin");
    return api(r, "GET", `/expense/imports/${id}`, "admin").json as { status: string; report: Record<string, unknown> };
  };
  const h = run({ kind: "ledger", mode: "auto", csv: "BAD" });
  assert.equal(h.status, "held");
  assert.equal(h.report.applied, false);
  assert.equal((h.report.problemList as string[]).length, 2);
  const img = run({ kind: "item_images", mode: "auto" });
  assert.equal(typeof img.report.stopped, "string");
  assert.equal(img.report.aiCalls, 25);
});

test("購入者: 一覧・紐付け・解除と、未精算の購入者別（停止中・未紐付けを含む）", () => {
  const r = createMock();
  assert.equal(api(r, "GET", "/expense/legacy-buyers", "editor").status, 403);
  const a = api(r, "GET", "/expense/legacy-buyers", "admin").json as { buyers: { name: string; linked: boolean; candidates: { loginId: string }[] }[]; members: { id: string }[] };
  assert.ok(a.members.length >= 4);
  assert.ok(a.buyers.some((b) => !b.linked && b.candidates.length > 0));
  assert.equal(api(r, "POST", "/expense/legacy-buyers/link", "admin", { name: "例示 三郎", userId: "nobody" }).status, 422);
  assert.deepEqual(api(r, "POST", "/expense/legacy-buyers/link", "admin", { name: "例示 三郎", userId: "u-member" }).json, { linked: 4 });
  const u = api(r, "GET", "/expense/unsettled", "admin").json as { items: { userId: string; userStatus: string }[]; totalUnsettledYen: number };
  assert.ok(u.items.some((x) => x.userStatus === "disabled"));
  assert.ok(u.items.some((x) => x.userId === ""));
  assert.equal(u.totalUnsettledYen, 30800);
  assert.deepEqual(api(r, "POST", "/expense/legacy-buyers/unlink", "admin", { name: "例示 三郎" }).json, { unlinked: 4 });
});
