import assert from "node:assert/strict";
import test from "node:test";

import { blankLines, countMap, fileProblem, importBody, isFinished, ledgerInputProblem, memberLabel, MAX_CSV_BYTES, sortBuyers, startErrorText, statusNote, statusView, strList, unsettledKind, unsettledName, type LegacyBuyer } from "./expense-import-view.ts";

test("実行の入力の検査と送る本文（期待額は空なら送らない）", () => {
  assert.ok(ledgerInputProblem("", "2026年度", "1"));
  assert.ok(ledgerInputProblem("a,b", " ", "1"));
  assert.ok(ledgerInputProblem("a,b", "2026年度", "1.5"));
  assert.equal(ledgerInputProblem("a,b", "2026年度", ""), null);
  assert.equal(ledgerInputProblem("a,b", "2026年度", "436516"), null);
  assert.deepEqual(importBody({ csv: "x", year: " 2026年度 ", skipBlankStatus: true, expect: "436516", mode: "dry_run" }), { kind: "ledger", mode: "dry_run", csv: "x", year: "2026年度", skipBlankStatus: true, expectPurchasedYen: 436516 });
  assert.equal("expectPurchasedYen" in importBody({ csv: "x", year: "y", skipBlankStatus: false, expect: "", mode: "auto" }), false);
  assert.equal(fileProblem(MAX_CSV_BYTES), null);
  assert.ok(fileProblem(MAX_CSV_BYTES + 1));
});

test("状態: heldは反映していないと明示し、終わった状態ではポーリングを止める", () => {
  assert.match(statusNote({ status: "held", mode: "auto", report: {} }), /反映していません/);
  assert.match(statusView("held").label, /反映していません/);
  assert.match(statusNote({ status: "done", mode: "dry_run", report: { applied: false } }), /何も書き込んでいません/);
  assert.equal(statusNote({ status: "done", mode: "auto", report: { applied: true } }), "反映しました。");
  assert.equal(statusNote({ status: "failed", mode: "auto", report: { error: "壊れた" } }), "壊れた");
  assert.deepEqual(["running", "done", "held", "failed"].map(isFinished), [false, true, true, true]);
});

test("開始エラーの文言: BUSY・DRY_RUN_REQUIRED。それ以外はnull", () => {
  assert.match(startErrorText({ status: 409, code: "BUSY" })!, /実行中/);
  assert.match(startErrorText({ status: 409, code: "DRY_RUN_REQUIRED" })!, /確認だけ/);
  assert.equal(startErrorText({ status: 422, code: "VALIDATION" }), null);
});

test("報告の読み取りは、足りない・型の違う項目でも壊れない", () => {
  assert.deepEqual(strList({ a: ["x", 1, "y"] }, "a"), ["x", "y"]);
  assert.deepEqual(strList(null, "a"), []);
  assert.deepEqual(countMap({ m: { a: 1, b: 3, c: "x" } }, "m"), [["b", 3], ["a", 1]]);
  assert.deepEqual(countMap({ m: [1] }, "m"), []);
  assert.deepEqual(blankLines({ blankStatusLines: [3, "x", 5] }), [3, 5]);
});

test("購入者: 未紐付けが先、未精算の多い順。メンバー名の表示", () => {
  const b = (name: string, linked: boolean, unsettledYen: number): LegacyBuyer => ({ name, linked, linkedUserId: "", count: 1, purchasedYen: 0, unsettledYen, candidates: [] });
  assert.deepEqual(sortBuyers([b("a", true, 9), b("b", false, 1), b("c", false, 5)]).map((x) => x.name), ["c", "b", "a"]);
  assert.equal(memberLabel({ loginId: "x", displayName: "架空 名", status: "active" }), "架空 名（x）");
  assert.match(memberLabel({ loginId: "x", displayName: "", status: "disabled" }), /x（x）・停止中/);
});

test("未精算: 停止中と未紐付けを区別する", () => {
  assert.equal(unsettledKind({ userId: "", userStatus: "" }).key, "unlinked");
  assert.equal(unsettledKind({ userId: "u", userStatus: "disabled" }).key, "disabled");
  assert.equal(unsettledKind({ userId: "u", userStatus: "active" }).key, "active");
  assert.equal(unsettledName({ displayName: "", legacyName: "台帳名" }), "台帳名");
});
