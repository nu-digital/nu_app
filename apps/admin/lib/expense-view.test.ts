// 会計の画面で使う純粋関数の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import { daysSince, groupQueue, hintTexts, historyLabel, matchHints, previewTotal, productErrorText, receiptErrorText, receiptProblem, statusView, yen, type ExpenseRequest, type Rule } from "./expense-view.ts";

test("合計の目安は 数量×単価＋送料−割引", () => {
  assert.equal(previewTotal(3, 1200, 500, 100), 4000);
  assert.equal(previewTotal(1, 0, 0, 0), 0);
});

test("金額は円で桁区切りする", () => {
  assert.equal(yen(1234567), "1,234,567円");
  assert.equal(yen(-500), "−500円");
});

test("状態は内部名ではなく、利用者向けの言葉と記号で表す", () => {
  for (const s of ["draft", "submitted", "returned", "approved", "purchased", "receipt_submitted", "receipt_verified", "settled", "rejected", "cancelled"]) {
    const v = statusView(s);
    assert.ok(v.label && v.icon, s);
    assert.ok(!/[a-z_]{4,}/.test(v.label), `内部名が見えている: ${v.label}`);
  }
  assert.equal(statusView("unknown").label, "状態を確認中");
});

test("購入日からの経過日数", () => {
  const now = new Date(2026, 10, 29);
  assert.equal(daysSince("2026-11-19", now), 10);
  assert.equal(daysSince("2026-11-29", now), 0);
  assert.equal(daysSince("2026-12-05", now), 0);
  assert.equal(daysSince(null, now), null);
  assert.equal(daysSince("不明", now), null);
});

test("待ち行列は状態ごとに分け、領収書未提出は古い購入日から並べる", () => {
  const mk = (id: string, status: string, purchasedOn: string | null) => ({ id, status, purchasedOn }) as unknown as ExpenseRequest;
  const g = groupQueue([mk("a", "submitted", null), mk("b", "purchased", "2026-11-20"), mk("c", "purchased", "2026-11-01"), mk("d", "settled", null), mk("e", "receipt_verified", null)]);
  assert.deepEqual(g.submitted.map((r) => r.id), ["a"]);
  assert.deepEqual(g.purchased.map((r) => r.id), ["c", "b"]);
  assert.deepEqual(g.receipt_verified.map((r) => r.id), ["e"]);
  assert.equal(g.receipt_submitted.length, 0);
});

test("規則の注意喚起は、キーワードに当たったものだけ（大文字小文字を区別しない）", () => {
  const rules: Rule[] = [
    { id: "1", name: "通信費", description: "", kind: "ai_hint", keywords: ["wifi", "回線"] },
    { id: "2", name: "確認", description: "", kind: "confirm", keywords: ["wifi"] },
    { id: "3", name: "空", description: "", kind: "ai_hint", keywords: [] },
  ];
  assert.deepEqual(matchHints(rules, "モバイルWiFiルーター").map((r) => r.id), ["1"]);
  assert.deepEqual(matchHints(rules, "ケーブル"), []);
});

test("商品情報の注意喚起は文字列にそろえる", () => {
  assert.deepEqual(hintTexts([{ ruleId: "r", name: "通信費", description: "認められません" }]), ["通信費：認められません"]);
  assert.deepEqual(hintTexts(null), []);
});

test("履歴の操作名は、APIのactionの値から付ける", () => {
  assert.equal(historyLabel({ action: "transition", toStatus: "approved" }), "承認");
  assert.equal(historyLabel({ action: "transition", toStatus: "returned" }), "差し戻し");
  assert.equal(historyLabel({ action: "receipt_rejected", toStatus: "purchased" }), "領収書を差し戻し");
  assert.equal(historyLabel({ action: "receipt_replaced", toStatus: "receipt_submitted" }), "領収書を差し替え");
  assert.equal(historyLabel({ action: "legacy_import", toStatus: "settled" }), "既存の台帳から取り込み");
});

test("領収書・商品情報のエラーは、利用者向けの文言にする", () => {
  assert.match(receiptErrorText({ status: 503, code: "GOOGLE_NOT_CONFIGURED" }) ?? "", /保存先がまだ設定されていません/);
  assert.match(receiptErrorText({ status: 502, code: "DRIVE_FAILED" }) ?? "", /保存されていません/);
  assert.match(receiptErrorText({ status: 409, code: "DUPLICATE" }) ?? "", /すでに提出/);
  assert.equal(receiptErrorText({ status: 422, code: "VALIDATION" }), null);
  assert.match(productErrorText({ status: 502 }), /手で入力/);
  assert.match(productErrorText({ status: 429 }), /少し待つ/);
});

test("領収書のファイルは形式と10MiBで検査する", () => {
  assert.equal(receiptProblem({ name: "a.pdf", size: 1000, type: "application/pdf" }), null);
  assert.equal(receiptProblem({ name: "a.HEIC", size: 1000, type: "" }), null);
  assert.match(receiptProblem({ name: "a.zip", size: 1000, type: "application/zip" }) ?? "", /PDF/);
  assert.match(receiptProblem({ name: "a.pdf", size: 10 * 1024 * 1024 + 1, type: "application/pdf" }) ?? "", /10MiB/);
});
