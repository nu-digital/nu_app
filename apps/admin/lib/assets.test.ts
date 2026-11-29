// デジタルアセット・分類・AI補助の純粋関数の検査（node --test）。
import assert from "node:assert/strict";
import test from "node:test";

import { assetErrorText, assistErrorText, chatProblem, expiryState, licenseLabel, planFromRequest, planProblem, registerErrorText, sortAssets, suggestionView, type Asset, type ChatMsg } from "./assets-view.ts";

const now = new Date(2026, 10, 29);
const asset = (name: string, expiresOn: string | null): Asset => ({ id: name, name, kind: "software", vendor: "", url: "", licenseType: "unknown", seats: null, purchasedOn: null, priceYen: null, expiresOn, autoRenew: null, purchaser: "", requestId: "", note: "", userCount: 0 });

test("契約期限: 期限切れ・30日以内は強調し、色だけでなく記号と文字でも示す", () => {
  assert.equal(expiryState("2026-11-01", now).key, "expired");
  assert.match(expiryState("2026-11-01", now).label, /期限切れ/);
  assert.equal(expiryState("2026-12-20", now).key, "soon");
  assert.equal(expiryState("2026-11-29", now).label, "今日が期限");
  assert.equal(expiryState("2027-03-01", now).key, "ok");
  assert.equal(expiryState(null, now).key, "none");
  for (const d of ["2026-11-01", "2026-12-20", "2027-03-01"]) assert.ok(expiryState(d, now).icon);
});

test("アセットは契約期限が近い順（期限切れが先頭・期限なしは最後）", () => {
  const s = sortAssets([asset("c", null), asset("b", "2027-01-01"), asset("a", "2026-11-01")]);
  assert.deepEqual(s.map((x) => x.name), ["a", "b", "c"]);
});

test("ライセンス形態は日本語ラベル", () => {
  assert.equal(licenseLabel("perpetual"), "永続");
  assert.equal(licenseLabel("seat"), "シート");
  assert.equal(licenseLabel("unknown"), "不明");
});

test("人数超過とアセットの登録エラーは説明する", () => {
  assert.match(assetErrorText({ code: "SEATS_EXCEEDED", message: "利用可能人数（2人）を超えています。" }) ?? "", /利用可能人数（2人）/);
  assert.equal(assetErrorText({ code: "OTHER" }), null);
  assert.match(registerErrorText({ code: "ALREADY_REGISTERED" }) ?? "", /すでに登録/);
  assert.match(registerErrorText({ code: "NOT_QUANTITY_MODE" }) ?? "", /個体管理/);
});

test("登録の準備は、申請の商品名・数量を引き継ぐ。保存済みの準備があればそれを優先する", () => {
  assert.deepEqual(planFromRequest({ title: "三脚", quantity: 3 }, null, "cat-1"), { name: "三脚", categoryId: "cat-1", quantity: 3, location: "", description: "" });
  const saved = { name: "三脚（改）", categoryId: "c", quantity: 1, location: "棚", description: "" };
  assert.deepEqual(planFromRequest({ title: "三脚", quantity: 3 }, saved), saved);
  assert.equal(planProblem({ name: "", categoryId: "", quantity: 1, location: "", description: "" }) !== null, true);
  assert.equal(planProblem({ name: "a", categoryId: "", quantity: 0, location: "", description: "" }) !== null, true);
  assert.equal(planProblem({ name: "a", categoryId: "", quantity: 2, location: "", description: "" }), null);
});

test("提案は確からしさが高くなければ「要確認」。判断できなければ出さない", () => {
  assert.equal(suggestionView({ kind: "inventory", confidence: "high", rule: "" })?.needsCheck, false);
  assert.equal(suggestionView({ kind: "digital_asset", confidence: "low", rule: "" })?.needsCheck, true);
  assert.equal(suggestionView({ kind: "", confidence: "", rule: "" }), null);
  assert.equal(suggestionView(undefined), null);
});

test("ぬるとの会話は最大12件・各2000文字・合計8000文字。超えたら新しい会話を促す", () => {
  assert.notEqual(chatProblem([], "  "), null);
  assert.match(chatProblem([], "あ".repeat(2001)) ?? "", /2000文字/);
  assert.equal(chatProblem([], "こんにちは"), null);
  const long: ChatMsg[] = Array.from({ length: 12 }, (_, i) => ({ role: i % 2 ? "assistant" : "user", text: "a" }));
  assert.match(chatProblem(long, "続き") ?? "", /新しい会話/);
  const big: ChatMsg[] = [{ role: "user", text: "あ".repeat(2000) }, { role: "assistant", text: "あ".repeat(2000) }, { role: "user", text: "あ".repeat(2000) }, { role: "assistant", text: "あ".repeat(1900) }];
  assert.match(chatProblem(big, "あ".repeat(200)) ?? "", /新しい会話/);
});

test("AI補助のエラー: 無効は手入力を案内（パネルを出さない）・枠なし・多すぎ", () => {
  assert.equal(assistErrorText({ status: 503, code: "ASSIST_DISABLED" }).disabled, true);
  assert.match(assistErrorText({ status: 503, code: "ASSIST_BUDGET" }).text, /利用枠/);
  assert.match(assistErrorText({ status: 429 }).text, /多すぎ/);
  assert.match(assistErrorText({ status: 409, code: "NOT_EDITABLE" }).text, /直せません/);
});

import { filterAssets, EMPTY_ASSET_FILTER, seatsText, usageScopeLabel, vendorBrand } from "./assets-view.ts";

const base = { id: "x", name: "A", kind: "asset", vendor: "", url: "", licenseType: "unknown", seats: null, purchasedOn: null, priceYen: null, expiresOn: null, autoRenew: null, purchaser: "", requestId: "", note: "", userCount: 0 } as const;

test("購入元の判定: Unity・BOOTH・Adobeを見分け、不明な購入元は名前のまま、空なら無し", () => {
  assert.equal(vendorBrand("Unity Asset Store")?.key, "unity");
  assert.equal(vendorBrand("", "https://example.booth.pm/items/1")?.key, "booth");
  assert.equal(vendorBrand("Adobe Inc.")?.key, "adobe");
  assert.deepEqual(vendorBrand("架空商店")?.label, "架空商店");
  assert.equal(vendorBrand("  "), null);
});

test("席数の表示: 上限が無ければ無し、満席は full", () => {
  assert.equal(seatsText({ ...base, seats: null }), null);
  assert.deepEqual(seatsText({ ...base, seats: 3, userCount: 1, seatsRemaining: 2 }), { text: "1/3席（残り2）", full: false });
  assert.equal(seatsText({ ...base, seats: 2, userCount: 2, seatsRemaining: 0 })?.full, true);
});

test("利用形態の名前・既定は未確認", () => {
  assert.equal(usageScopeLabel(undefined), "未確認");
  assert.equal(usageScopeLabel("org_shared"), "団体内で共有");
});

test("一覧の絞り込み: 検索語（名前・購入元・購入者・メンバー・作品）・利用形態", () => {
  const items = [
    { ...base, id: "1", name: "Toon Shader", vendor: "Unity Asset Store", usageScope: "org_shared" as const, members: [{ userId: "u", displayName: "試験 花子", projectId: "", projectName: "" }], projects: ["夏の展示"] },
    { ...base, id: "2", name: "Brush Pack", vendor: "BOOTH" },
  ];
  assert.deepEqual(filterAssets(items, { ...EMPTY_ASSET_FILTER, q: "unity" }).map((a) => a.id), ["1"]);
  assert.deepEqual(filterAssets(items, { ...EMPTY_ASSET_FILTER, q: "花子" }).map((a) => a.id), ["1"]);
  assert.deepEqual(filterAssets(items, { ...EMPTY_ASSET_FILTER, q: "夏の" }).map((a) => a.id), ["1"]);
  assert.deepEqual(filterAssets(items, { ...EMPTY_ASSET_FILTER, scope: "unconfirmed" }).map((a) => a.id), ["2"]);
  assert.equal(filterAssets(items, EMPTY_ASSET_FILTER).length, 2);
});
