// 開発用モックの、分類・物品登録・デジタルアセット・ぬるの下書き補助の検査（node --test）。実APIの契約（docs/API.md「6. 会計」）を写せているか。
import assert from "node:assert/strict";
import test from "node:test";

import { createMock } from "./handler.ts";

type Role = "member" | "admin" | "owner" | "editor";
const api = (r: ReturnType<typeof createMock>, m: string, p: string, role: Role, b?: unknown) => r(m, `/api/v1${p}`, role, b);
const base = { kind: "purchase", purposeKind: "work", categoryId: "ec-1", projectId: "pj-2", title: "三脚（予備）", vendor: "", url: "", quantity: 2, unitPriceYen: 3000, shippingYen: 0, discountYen: 0, reason: "展示で使うため", receiptConfirmed: true };

/** 申請して承認し、購入報告まで進める（member が申請、admin が承認）。 */
function purchased(r: ReturnType<typeof createMock>, over: Record<string, unknown> = {}): string {
  const id = (api(r, "POST", "/expense/requests", "member", { ...base, ...over }).json as { id: string }).id;
  api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "submitted" });
  api(r, "POST", `/expense/requests/${id}/transition`, "admin", { to: "approved" });
  api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "purchased", actualYen: 6000, purchasedOn: "2026-11-20" });
  return id;
}

test("分類は管理者の詳細にだけ付く。提案は確定ではなく、重複の候補（既存の物品との名前の類似）が出る", () => {
  const r = createMock();
  const id = purchased(r);
  const admin = api(r, "GET", `/expense/requests/${id}`, "admin").json as { classification: { suggestion: { kind: string; confidence: string }; duplicates: { name: string }[]; classification: string } };
  assert.equal(admin.classification.suggestion.kind, "inventory");
  assert.equal(admin.classification.classification, "", "提案しただけでは確定しない");
  assert.ok(admin.classification.duplicates.some((d) => d.name === "三脚"));
  assert.equal("classification" in (api(r, "GET", `/expense/requests/${id}`, "member").json as object), false, "申請者には出さない");
  assert.equal(api(r, "POST", `/expense/requests/${id}/classify`, "member", { kind: "inventory" }).status, 403);
});

test("物品への登録: 受領の確認が必須・既存へ数量追加・二重登録は409", () => {
  const r = createMock();
  const id = purchased(r);
  const plan = { name: "三脚（予備）", categoryId: "cat-gear", quantity: 2, location: "部室", description: "" };
  assert.equal(api(r, "POST", `/expense/requests/${id}/classify`, "admin", { kind: "inventory", plan }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/register-inventory`, "admin", { received: false }).status, 422);
  const add = api(r, "POST", `/expense/requests/${id}/register-inventory`, "admin", { received: true, existingItemId: "i-tripod" });
  assert.equal(add.status, 201);
  assert.equal((add.json as { kind: string }).kind, "added");
  assert.equal(api(r, "POST", `/expense/requests/${id}/register-inventory`, "admin", { received: true }).status, 409, "二重登録はALREADY_REGISTERED");
  const tripod = (api(r, "GET", "/inventory/items/i-tripod", "admin").json as { totalQuantity: number }).totalQuantity;
  assert.equal(tripod, 6);
  const approved = (api(r, "POST", "/expense/requests", "member", { ...base, title: "新しいケーブル" }).json as { id: string }).id;
  api(r, "POST", `/expense/requests/${approved}/transition`, "member", { to: "submitted" });
  api(r, "POST", `/expense/requests/${approved}/transition`, "admin", { to: "approved" });
  assert.equal(api(r, "POST", `/expense/requests/${approved}/register-inventory`, "admin", { received: true }).status, 409, "購入報告の前は登録できない");
  const indiv = purchased(r, { title: "別の機材" });
  assert.equal(api(r, "POST", `/expense/requests/${indiv}/register-inventory`, "admin", { received: true, existingItemId: "i-camera" }).status, 409, "個体管理には数量を追加できない");
});

test("デジタルアセット: 一覧は全員・登録/編集/利用者は管理者・人数超過は422 SEATS_EXCEEDED・秘密は返さない", () => {
  const r = createMock();
  const list = api(r, "GET", "/assets", "member").json as { items: { id: string; seats: number | null }[] };
  assert.ok(list.items.length >= 3);
  assert.equal(api(r, "POST", "/assets", "member", { name: "x", kind: "software", licenseType: "unknown" }).status, 403);
  const c = api(r, "POST", "/assets", "admin", { name: "新しいソフト（架空）", kind: "software", licenseType: "seat", seats: 1, licenseKey: "SECRET-1234" });
  assert.equal(c.status, 201);
  assert.ok(!JSON.stringify(c.json).includes("SECRET"), "ライセンスキーは保存も表示もしない");
  const id = (c.json as { id: string }).id;
  assert.equal(api(r, "PUT", `/assets/${id}/users`, "admin", { users: [{ userId: "u-member", projectId: "" }, { userId: "u-editor", projectId: "" }] }).status, 422);
  assert.equal(api(r, "PUT", `/assets/${id}/users`, "admin", { users: [{ userId: "u-member", projectId: "pj-1" }] }).status, 200);
  const d = api(r, "GET", `/assets/${id}`, "member").json as { users: { displayName: string; projectName: string }[]; userCount: number };
  assert.equal(d.userCount, 1);
  assert.equal(d.users[0].projectName, "秋の展示『光の庭』");
  assert.equal(api(r, "POST", "/assets", "admin", { name: "", kind: "software", licenseType: "unknown" }).status, 422);
});

test("申請からのアセット登録: ライセンス形態が不明のまま登録でき、二重登録は409", () => {
  const r = createMock();
  const id = purchased(r, { title: "動画ソフトのライセンス", categoryId: "ec-5" });
  assert.equal(api(r, "POST", `/expense/requests/${id}/register-asset`, "admin", { received: true, kind: "software", licenseType: "unknown" }).status, 201);
  assert.equal(api(r, "POST", `/expense/requests/${id}/register-asset`, "admin", { received: true, kind: "software", licenseType: "unknown" }).status, 409);
});

test("ぬるの下書き補助: draftとchangedを返す。下書き・差し戻しの本人だけ。無効・枠・多すぎのエラー", () => {
  const r = createMock();
  const id = (api(r, "POST", "/expense/requests", "member", { ...base, title: "", unitPriceYen: 0, quantity: 1, reason: "" }).json as { id: string }).id;
  const ok = api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "HDMIケーブルを3本、1,280円で買いたい。理由も書いて" }] });
  assert.equal(ok.status, 200);
  const j = ok.json as { reply: string; changed: string[]; draft: { quantity: number; unitPriceYen: number; plannedTotalYen: number } };
  assert.ok(j.reply);
  assert.deepEqual([...j.changed].sort(), ["quantity", "reason", "unitPriceYen"]);
  assert.equal(j.draft.plannedTotalYen, 3840);
  assert.equal(api(r, "POST", `/expense/requests/${id}/assist`, "admin", { messages: [{ role: "user", text: "a" }] }).status, 404, "他人の申請には使えない");
  assert.equal(api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "assistant", text: "a" }] }).status, 422, "最後はuser");
  assert.equal((api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "無効" }] }).json as { error: { code: string } }).error.code, "ASSIST_DISABLED");
  assert.equal((api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "枠" }] }).json as { error: { code: string } }).error.code, "ASSIST_BUDGET");
  assert.equal(api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "多すぎ" }] }).status, 429);
  assert.equal(api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "件名はHDMIケーブル" }] }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/transition`, "member", { to: "submitted" }).status, 200);
  assert.equal(api(r, "POST", `/expense/requests/${id}/assist`, "member", { messages: [{ role: "user", text: "500円" }] }).status, 409, "申請後はNOT_EDITABLE");
});
