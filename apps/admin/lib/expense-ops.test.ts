import assert from "node:assert/strict";
import test from "node:test";

import { basisText, httpUrlProblem, imageErrorText, integrityKind, integrityLink, integrityResultText, transferPolicyProblem } from "./expense-ops-view.ts";
import { enrichmentView } from "./assets-view.ts";

test("整合性の種類は日本語になり、未知の種類でも壊れない。同期の問題は同期の画面へ、他は申請へ案内する", () => {
  assert.match(integrityKind("receipt_missing_in_drive").label, /Driveに見つかりません/);
  assert.match(integrityKind("verified_without_receipt").label, /有効な領収書がありません/);
  assert.match(integrityKind("sync_stuck").label, /同期が止まっています/);
  assert.match(integrityKind("receipt_pending_long").label, /未提出のまま/);
  assert.equal(integrityKind("zzz").link, false);
  assert.equal(integrityLink({ kind: "sync_stuck", refId: "ex-1" })?.href, "/expense/admin/sync");
  assert.equal(integrityLink({ kind: "receipt_missing_in_drive", refId: "ex-1" })?.href, "/expense/requests/ex-1");
  assert.equal(integrityLink({ kind: "receipt_missing_in_drive", refId: "" }), null);
  assert.equal(integrityLink({ kind: "zzz", refId: "ex-1" }), null);
  assert.equal(integrityResultText(0), "問題は見つかりませんでした。");
  assert.equal(integrityResultText(3), "3件の問題があります。");
});

test("振替の上限: 基準の説明と入力の検査", () => {
  assert.match(basisText("initial_outflow", 30), /当初予算の30％以内/);
  assert.match(basisText("current_outflow", 20), /現在の予算枠（振替後）の20％以内/);
  assert.match(basisText("per_transfer", 10), /1回の振替が、当初予算の10％以内（累計は見ない）/);
  assert.match(basisText(undefined, 30), /当初予算/);
  assert.equal(transferPolicyProblem("30"), null);
  assert.equal(transferPolicyProblem("0"), null);
  assert.equal(transferPolicyProblem("100"), null);
  for (const bad of ["", "-1", "101", "1.5", "abc"]) assert.ok(transferPolicyProblem(bad), bad);
});

test("商品画像: 失敗の文言とURLの検査", () => {
  assert.match(imageErrorText({ status: 429 })!, /多すぎ/);
  assert.match(imageErrorText({ status: 503 })!, /保存先/);
  assert.match(imageErrorText({ status: 502 })!, /取得できません/);
  assert.match(imageErrorText({ status: 422, code: "FORBIDDEN_URL" })!, /取得できません/);
  assert.match(imageErrorText({ status: 422, code: "VALIDATION" })!, /読み込めません/);
  assert.equal(imageErrorText({ status: 500 }), null);
  assert.equal(httpUrlProblem("https://example.com/a.jpg"), null);
  assert.ok(httpUrlProblem("ftp://example.com/a.jpg"));
  assert.ok(httpUrlProblem("javascript:alert(1)"));
});

test("補完の状態は、確認済み・暫定・未補完を文字と記号で示す", () => {
  assert.deepEqual(["identified", "provisional", "", undefined].map((s) => enrichmentView(s).label), ["確認済み", "暫定（要確認）", "未補完", "未補完"]);
  assert.ok(new Set(["identified", "provisional", ""].map((s) => enrichmentView(s).icon)).size === 3);
});
