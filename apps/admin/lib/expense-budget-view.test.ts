// 予算ダッシュボード・振替・紙の領収書・台帳の同期の純粋関数の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import {
  canSettle, isTransferLimit, monthLabel, monthlyWidths, paperView, segmentWidths, settleBlockedReason, statusTotal, syncModeView, syncStuckView, transferErrorText, transferProblem, usedRateText,
  waitingElectronic, waitingPaper, type ExpenseRequest,
} from "./expense-view.ts";

const req = (o: Partial<ExpenseRequest>) => ({ id: "x", status: "purchased", ...o }) as ExpenseRequest;

test("状態別の積み上げは合計に対する割合で、合計0なら全て0", () => {
  const b = { submittedYen: 100, approvedYen: 100, purchasedYen: 200, settledYen: 600 };
  assert.equal(statusTotal(b), 1000);
  assert.deepEqual(segmentWidths(b), [10, 10, 20, 60]);
  assert.deepEqual(segmentWidths({ submittedYen: 0, approvedYen: 0, purchasedYen: 0, settledYen: 0 }), [0, 0, 0, 0]);
});

test("使用率は参考値。予算枠が0なら「—」", () => {
  assert.equal(usedRateText({ budgetYen: 1000, usedRate: 0.256 }), "26%");
  assert.equal(usedRateText({ budgetYen: 0, usedRate: 0 }), "—");
});

test("月別のバーは最大値を100%にする。月は「年月」に直す", () => {
  assert.deepEqual(monthlyWidths([{ month: "2026-04", amountYen: 500, count: 1 }, { month: "2026-05", amountYen: 1000, count: 2 }]), [50, 100]);
  assert.deepEqual(monthlyWidths([]), []);
  assert.equal(monthLabel("2026-04"), "2026年4月");
  assert.equal(monthLabel("不明"), "不明");
});

test("振替フォームの検査", () => {
  const ok = { fromCategoryId: "a", toCategoryId: "b", amount: "1000", reason: "展示のため" };
  assert.equal(transferProblem(ok), null);
  assert.ok(transferProblem({ ...ok, fromCategoryId: "" }));
  assert.ok(transferProblem({ ...ok, toCategoryId: "a" }), "同じカテゴリは不可");
  assert.ok(transferProblem({ ...ok, amount: "0" }));
  assert.ok(transferProblem({ ...ok, amount: "12.5" }));
  assert.ok(transferProblem({ ...ok, reason: "  " }));
});

test("振替の失敗: 上限超過は確認ダイアログへ回し、予算不足はAPIの文言を出す", () => {
  const limit = { status: 422, code: "TRANSFER_LIMIT", message: "上限を超えます" };
  assert.equal(isTransferLimit(limit), true);
  assert.equal(transferErrorText(limit), null);
  assert.equal(transferErrorText({ status: 422, code: "INSUFFICIENT_BUDGET", message: "予算枠を超える金額は移せません" }), "予算枠を超える金額は移せません");
  assert.equal(isTransferLimit(null), false);
});

test("紙の領収書の札と、管理者の待ち行列の分け方", () => {
  assert.equal(paperView(""), null);
  assert.equal(paperView("promised")?.label, "紙で提出予定");
  assert.equal(paperView("received")?.label, "紙の原本を受領");
  const items = [req({ id: "1", paperReceipt: "promised" }), req({ id: "2", paperReceipt: "" }), req({ id: "3" }), req({ id: "4", status: "receipt_submitted", paperReceipt: "promised" })];
  assert.deepEqual(waitingPaper(items).map((r) => r.id), ["1"]);
  assert.deepEqual(waitingElectronic(items).map((r) => r.id), ["2", "3"]);
});

test("領収書が未提出のままでは精算できない。理由を言葉で示す", () => {
  assert.equal(canSettle({ status: "receipt_verified" }), true);
  assert.equal(canSettle({ status: "purchased" }), false);
  assert.equal(canSettle({ status: "receipt_submitted" }), false);
  assert.match(settleBlockedReason({ status: "purchased" }), /未提出/);
  assert.match(settleBlockedReason({ status: "purchased", paperReceipt: "promised" }), /紙の原本/);
  assert.equal(settleBlockedReason({ status: "receipt_verified" }), "");
});

test("台帳の同期: モードの案内と、止まっているものの説明", () => {
  assert.match(syncModeView("off").note, /同期は無効です/);
  assert.equal(syncModeView("dry-run").label, "試験運転");
  assert.equal(syncModeView("???").label, "確認中");
  assert.match(syncStuckView("conflict").help, /シート側を直すか元に戻してから再試行/);
  assert.equal(syncStuckView("conflict").retry, true);
  assert.equal(syncStuckView("dead").retry, true);
  assert.equal(syncStuckView("pending").retry, false);
});
