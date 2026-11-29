// 開発用モック: 購入品の分類・物品登録・デジタルアセット・ぬるによる下書き補助。
// 契約は docs/API.md「6. 会計」（services/api/internal/api/expense_assets.go・expense_assist.go）に合わせた簡易版。本物の認可の検査には使わない。
// 実Claude APIは呼ばない。assist は規則ベースの偽の応答（文中の「◯円」「◯個」「件名は◯◯」を読む）。
import type { MockResponse } from "./handler.ts";
import { ENRICHED_ASSETS } from "./expense-extras.ts";
import { ROLE_USERS, type Role } from "./fixtures.ts";

type Kind = "inventory" | "digital_asset" | "expense_only";
type Plan = { name: string; categoryId: string; quantity: number; location: string; description: string };
type Asset = {
  id: string; name: string; kind: string; vendor: string; url: string; licenseType: string; seats: number | null; purchasedOn: string | null; priceYen: number | null; expiresOn: string | null;
  autoRenew: boolean | null; purchaserId: string; requestId: string; note: string; users: { userId: string; projectId: string }[];
  usageScope: string; scopeProjectId: string; managerId: string; legacyBuyerName: string;
  history: { at: string; actorName: string; field: string; before: string; after: string; note: string }[];
};
/** expense.ts のモックから渡される、申請の最小限の操作 */
export type ExpenseHooks = {
  find: (id: string) => ({ id: string; status: string; title: string; quantity: number; requesterId: string; categoryId: string; vendor: string; url: string; actualTotalYen: number | null; plannedTotalYen: number; purchasedOn: string | null; version: number } & Record<string, unknown>) | undefined;
  view: (r: never, role: Role) => unknown;
  push: (id: string, actor: string, action: string, from: string, to: string, note?: string) => void;
  projects: { id: string; name: string }[];
  categoryName: (id: string) => string;
  nameOf: (id: string) => string;
};
type Db = { items: Record<string, unknown>[] };

const err = (status: number, code: string, message: string): MockResponse => ({ status, json: { error: { code, message } } });
const invalid = (m: string) => err(422, "VALIDATION", m);
const RECEIVED = ["purchased", "receipt_submitted", "receipt_verified", "settled"];
const norm = (s: string) => s.toLowerCase().replace(/[\s　（）()・]/g, "");

/** キーワードによる提案（確定ではない）。強い手がかり=high、カテゴリだけ=low、判断できなければ kind が空 */
export function suggest(title: string, category: string): { kind: Kind | ""; confidence: "high" | "low" | ""; rule: string } {
  const t = title.toLowerCase();
  if (/ライセンス|ソフト|サブスク|月額|素材集|フォント|プラグイン/.test(t)) return { kind: "digital_asset", confidence: "high", rule: "ソフトウェア・ライセンスのキーワード" };
  if (/三脚|ケーブル|モニター|ライト|タブレット|カメラ|マイク|スキャナー|アーム/.test(t)) return { kind: "inventory", confidence: "high", rule: "機材のキーワード" };
  if (/印刷|ポスター|交通|切符|送料/.test(t)) return { kind: "expense_only", confidence: "high", rule: "消耗・サービスのキーワード" };
  if (category === "アセット・ソフトウェア") return { kind: "digital_asset", confidence: "low", rule: "カテゴリから推測" };
  if (category === "物品") return { kind: "inventory", confidence: "low", rule: "カテゴリから推測" };
  return { kind: "", confidence: "", rule: "" };
}

const day = (offset: number) => new Date(Date.now() + offset * 86400000).toISOString().slice(0, 10);

export function createAssetsMock(db: Db, h: ExpenseHooks) {
  const plans = new Map<string, Plan | null>();
  const classes = new Map<string, Kind>();
  const links = new Map<string, string>(); // requestId → itemId
  const assetByReq = new Map<string, string>();
  const seedAssets: Omit<Asset, "usageScope" | "scopeProjectId" | "managerId" | "legacyBuyerName" | "history">[] = [
    { id: "as-1", name: "動画編集ソフト 年間ライセンス（架空）", kind: "subscription", vendor: "架空ソフト社", url: "https://example.com/video-editor", licenseType: "seat", seats: 3, purchasedOn: "2026-04-10", priceYen: 36000, expiresOn: day(12), autoRenew: true, purchaserId: "u-admin", requestId: "", note: "更新の判断は11月中に。", users: [{ userId: "u-editor", projectId: "pj-2" }, { userId: "u-member", projectId: "" }] },
    { id: "as-2", name: "効果音ライブラリ（架空）", kind: "asset", vendor: "音素材ストア", url: "https://example.com/se", licenseType: "perpetual", seats: null, purchasedOn: "2026-05-02", priceYen: 8800, expiresOn: null, autoRenew: null, purchaserId: "u-owner", requestId: "", note: "", users: [{ userId: "u-member", projectId: "pj-1" }] },
    { id: "as-3", name: "3Dモデリングソフト（旧プラン・架空）", kind: "software", vendor: "架空3D社", url: "", licenseType: "unknown", seats: 2, purchasedOn: "2025-09-01", priceYen: 24000, expiresOn: day(-20), autoRenew: false, purchaserId: "u-admin", requestId: "", note: "", users: [] },
    { id: "as-4", name: "作画用フォントセット（架空）", kind: "asset", vendor: "フォント工房", url: "", licenseType: "team", seats: null, purchasedOn: null, priceYen: null, expiresOn: day(200), autoRenew: null, purchaserId: "u-editor", requestId: "", note: "", users: [] },
  ];
  const assets: Asset[] = seedAssets.map((a) => ({ ...a, usageScope: a.id === "as-1" ? "seat_limited" : a.id === "as-4" ? "org_shared" : "unconfirmed", scopeProjectId: "", managerId: a.id === "as-2" ? "u-admin" : "", legacyBuyerName: "", history: [] }));
  let assetSeq = assets.length;
  const userName = (id: string) => Object.values(ROLE_USERS).find((u) => u.id === id)?.displayName ?? "不明";
  const person = (id: string, legacy = "") => (id ? { userId: id, displayName: userName(id), avatarMediaId: "", linked: true } : legacy ? { userId: "", displayName: legacy, avatarMediaId: "", linked: false } : null);
  const asView = (a: Asset, detail: boolean, admin = false) => ({
    id: a.id, name: a.name, kind: a.kind, vendor: a.vendor, url: a.url, licenseType: a.licenseType, seats: a.seats, purchasedOn: a.purchasedOn, priceYen: a.priceYen, expiresOn: a.expiresOn,
    autoRenew: a.autoRenew, purchaser: userName(a.purchaserId), requestId: a.requestId, note: a.note, userCount: a.users.length, ...(ENRICHED_ASSETS[a.id] ?? {}),
    usageScope: a.usageScope, scopeProjectId: a.scopeProjectId, scopeProjectName: h.projects.find((p) => p.id === a.scopeProjectId)?.name ?? "",
    seatsRemaining: a.seats != null ? a.seats - a.users.length : null, buyer: person(a.purchaserId, a.legacyBuyerName), manager: person(a.managerId),
    ...(!detail && a.users.length ? { members: a.users.slice(0, 6).map((u) => ({ userId: u.userId, displayName: userName(u.userId), avatarMediaId: "", projectId: "", projectName: "" })), projects: [...new Set(a.users.map((u) => h.projects.find((p) => p.id === u.projectId)?.name).filter(Boolean))] } : {}),
    ...(detail && admin && a.history.length ? { history: a.history } : {}),
    ...(detail && a.users.length ? { users: a.users.map((u) => ({ userId: u.userId, displayName: userName(u.userId), projectId: u.projectId, projectName: h.projects.find((p) => p.id === u.projectId)?.name ?? "" })) } : {}),
  });
  function checkAsset(b: Record<string, unknown>): string | null {
    if (!String(b.name ?? "").trim() || String(b.name).length > 200) return "名前は1〜200文字で入力してください";
    if (!["asset", "software", "subscription", "other"].includes(String(b.kind))) return "種類が正しくありません";
    if (!["perpetual", "subscription", "personal", "team", "seat", "unknown"].includes(String(b.licenseType))) return "ライセンス形態が正しくありません";
    if (b.seats != null && (!Number.isInteger(b.seats) || Number(b.seats) < 1 || Number(b.seats) > 10000)) return "利用可能人数は1〜10000です";
    if (b.url && !/^https?:\/\/[^@/]+/i.test(String(b.url))) return "URLはhttp://またはhttps://で始まる形式で入力してください";
    return null;
  }
  const fromBody = (b: Record<string, unknown>) => ({
    name: String(b.name ?? "").trim(), kind: String(b.kind), vendor: String(b.vendor ?? ""), url: String(b.url ?? ""), licenseType: String(b.licenseType), seats: b.seats == null ? null : Number(b.seats),
    purchasedOn: b.purchasedOn ? String(b.purchasedOn) : null, priceYen: b.priceYen == null ? null : Number(b.priceYen), expiresOn: b.expiresOn ? String(b.expiresOn) : null,
    autoRenew: typeof b.autoRenew === "boolean" ? b.autoRenew : null, note: String(b.note ?? ""),
  });
  const scopeOf = (b: Record<string, unknown>) => ({ usageScope: b.usageScope ? String(b.usageScope) : "", scopeProjectId: b.usageScope === "project_only" ? String(b.scopeProjectId ?? "") : "" });
  const SCOPES = ["unconfirmed", "org_shared", "seat_limited", "named_members", "project_only"];
  const scopeError = (b: Record<string, unknown>): string | null => {
    const s = String(b.usageScope ?? "");
    if (!s) return null;
    if (!SCOPES.includes(s)) return "利用形態が正しくありません";
    if (s === "seat_limited" && b.seats == null) return "「人数（席）に上限あり」では、利用可能人数を入力してください";
    if (s === "project_only" && !b.scopeProjectId) return "「特定の作品・イベントに限定」では、対象の作品・イベントを選んでください";
    return null;
  };
  const note = (a: Asset, me: string, field: string, before: string, after: string, why = "") => a.history.unshift({ at: new Date().toISOString(), actorName: me, field, before, after, note: why });

  const activeItems = () => (db.items as { id: string; name: string; archived: boolean; mode: string; totalQuantity: number }[]).filter((i) => !i.archived);

  /** 管理者向けの申請の詳細に付ける classification（GET /expense/requests/{id}） */
  function classificationOf(r: NonNullable<ReturnType<ExpenseHooks["find"]>>) {
    const dups = activeItems().filter((i) => norm(i.name).length >= 2 && (norm(r.title).includes(norm(i.name)) || norm(i.name).includes(norm(r.title)))).map((i) => ({ itemId: i.id, name: i.name }));
    return {
      classification: classes.get(r.id) ?? "", suggestion: suggest(r.title, h.categoryName(r.categoryId)), registerPlan: plans.get(r.id) ?? null,
      linkedItemId: links.get(r.id) ?? "", assetId: assetByReq.get(r.id) ?? "", duplicates: dups,
    };
  }

  // --- assist（偽のAI。規則ベース） ---
  const aiCalls: number[] = [];
  function assist(r: NonNullable<ReturnType<ExpenseHooks["find"]>>, b: Record<string, unknown>, me: string, role: Role): MockResponse {
    if (r.requesterId !== me) return err(404, "NOT_FOUND", "見つかりません");
    if (r.status !== "draft" && r.status !== "returned") return err(409, "NOT_EDITABLE", "申請後は内容を直せません（差し戻されたときに直せます）");
    const msgs = Array.isArray(b.messages) ? (b.messages as { role: string; text: string }[]) : [];
    if (msgs.length === 0 || msgs.length > 12 || msgs.some((m) => typeof m.text !== "string" || m.text.length > 2000) || msgs[msgs.length - 1].role !== "user") return invalid("会話の形式が正しくありません（最大12件・各2000文字・最後はuser）");
    const last = msgs[msgs.length - 1].text;
    if (last.includes("無効")) return err(503, "ASSIST_DISABLED", "AI補助はまだ設定されていません。手入力で申請できます");
    if (last.includes("枠")) return err(503, "ASSIST_BUDGET", "今月のAI補助の利用枠を使い切りました。手入力で申請できます");
    aiCalls.push(Date.now());
    if (last.includes("多すぎ") || aiCalls.filter((t) => Date.now() - t < 60000).length > 6) return err(429, "RATE_LIMITED", "AI補助の利用が多すぎます。少し待ってください");
    const changed: string[] = [];
    const notes: string[] = [];
    const patch: Record<string, unknown> = {};
    const m1 = /([0-9,]+)\s*円/.exec(last);
    if (m1) { patch.unitPriceYen = Number(m1[1].replace(/,/g, "")); changed.push("unitPriceYen"); }
    const m2 = /([0-9]+)\s*(個|本|台|枚)/.exec(last);
    if (m2) { patch.quantity = Number(m2[1]); changed.push("quantity"); }
    const m3 = /件名は[「『]?([^」』。\n]+)/.exec(last);
    const m4 = /(?:を買いたい|が欲しい|を購入)/.exec(last);
    if (m3) { patch.title = m3[1].trim(); changed.push("title"); }
    else if (m4 && !r.title) { patch.title = last.slice(0, m4.index).replace(/[0-9]+\s*(個|本|台|枚)|[0-9,]+\s*円|で|、/g, "").trim() || "購入品"; changed.push("title"); }
    if (last.includes("理由")) { patch.reason = "展示の準備に必要なため。複数の会場で使うので、予備を含めた数を用意したい。"; changed.push("reason"); }
    if (last.includes("交通")) notes.push("「交通」は種類（購入・交通費・その他）の指定に関わるため、画面で選んでください。");
    if (last.includes("確定") || last.includes("申請して")) notes.push("申請の確定はできません。内容を確認して、「申請する」を押してください。");
    Object.assign(r, patch);
    r.plannedTotalYen = Number(r.quantity) * Number(r.unitPriceYen) + Number(r.shippingYen ?? 0) - Number(r.discountYen ?? 0);
    r.version++;
    h.push(r.id, me, "update", r.status, r.status, "ぬるとの対話で更新");
    const hints = last.includes("wifi") || last.includes("Wi-Fi") ? [{ ruleId: "er-3", name: "通信費", description: "インターネット・携帯電話などの通信費は認められない" }] : [];
    const reply = changed.length ? "下書きを更新しました。内容を確認して、足りないところは直してください。" : "どんなものを買いたいか、数や金額、使い道を教えてください。";
    return { status: 200, json: { reply, changed, notes, hints, draft: h.view(r as never, role) } };
  }

  /** 該当しなければ null */
  function handle(method: string, p: string, _q: URLSearchParams, b: Record<string, unknown>, role: Role): MockResponse | null {
    const me = ROLE_USERS[role].id;
    const isAdmin = role === "admin" || role === "owner";
    const forbidden = () => err(403, "FORBIDDEN", "この操作を行う権限がありません。");
    let m: RegExpMatchArray | null;

    if (p === "/assets" && method === "GET") return { status: 200, json: { items: assets.map((a) => asView(a, false)) } };
    if (p === "/assets" && method === "POST") {
      if (!isAdmin) return forbidden();
      const e = checkAsset(b) ?? scopeError(b);
      if (e) return invalid(e);
      const sc = scopeOf(b);
      const a: Asset = { id: `as-${++assetSeq}`, ...fromBody(b), purchaserId: "", requestId: "", users: [], usageScope: sc.usageScope || "unconfirmed", scopeProjectId: sc.scopeProjectId, managerId: "", legacyBuyerName: "", history: [] };
      assets.push(a);
      return { status: 201, json: asView(a, false) };
    }
    if ((m = p.match(/^\/assets\/([^/]+)$/))) {
      const a = assets.find((x) => x.id === m![1]);
      if (!a) return err(404, "NOT_FOUND", "見つかりません");
      if (method === "GET") return { status: 200, json: asView(a, true, isAdmin) };
      if (method === "PATCH") {
        if (!isAdmin) return forbidden();
        const e = checkAsset(b) ?? scopeError(b);
        if (e) return invalid(e);
        const sc = scopeOf(b);
        if (sc.usageScope && sc.usageScope !== a.usageScope) note(a, userName(me), "usage_scope", a.usageScope, sc.usageScope);
        Object.assign(a, fromBody(b));
        if (sc.usageScope) Object.assign(a, sc);
        return { status: 200, json: asView(a, false) };
      }
    }
    if ((m = p.match(/^\/assets\/([^/]+)\/users$/)) && method === "PUT") {
      if (!isAdmin) return forbidden();
      const a = assets.find((x) => x.id === m![1]);
      if (!a) return err(404, "NOT_FOUND", "見つかりません");
      const users = (b.users as { userId: string; projectId: string }[]) ?? [];
      if (new Set(users.map((u) => u.userId)).size !== users.length || users.some((u) => !u.userId)) return invalid("利用者の指定が正しくありません（重複・ID）");
      if (a.seats != null && users.length > a.seats) return err(422, "SEATS_EXCEEDED", `利用可能人数（${a.seats}人）を超えています。ライセンス条件を確認してください`);
      a.users = users.map((u) => ({ userId: u.userId, projectId: u.projectId ?? "" }));
      return { status: 200, json: { ok: true, count: users.length } };
    }

    if ((m = p.match(/^\/assets\/([^/]+)\/assign-members$/)) && method === "POST") {
      if (!isAdmin) return forbidden();
      const a = assets.find((x) => x.id === m![1]);
      if (!a) return err(404, "NOT_FOUND", "見つかりません");
      if (a.usageScope === "unconfirmed") return err(409, "LICENSE_UNCONFIRMED", "ライセンス条件が未確認です。利用形態を設定してから割り当ててください");
      const missing = Object.values(ROLE_USERS).filter((u) => !a.users.some((x) => x.userId === u.id));
      if (a.seats != null && a.users.length + missing.length > a.seats) return err(422, "SEATS_EXCEEDED", `利用可能人数（${a.seats}人）を超えます。残りは${Math.max(0, a.seats - a.users.length)}席です`);
      for (const u of missing) a.users.push({ userId: u.id, projectId: a.scopeProjectId });
      return { status: 200, json: { added: missing.length, total: a.users.length, seatsRemaining: a.seats != null ? a.seats - a.users.length : null } };
    }
    if ((m = p.match(/^\/assets\/([^/]+)\/buyer$/)) && method === "PATCH") {
      if (!isAdmin) return forbidden();
      const a = assets.find((x) => x.id === m![1]);
      if (!a) return err(404, "NOT_FOUND", "見つかりません");
      const why = String(b.note ?? "").trim();
      if (!why) return invalid("変更の理由を入力してください");
      const before = a.purchaserId ? userName(a.purchaserId) : a.legacyBuyerName ? `${a.legacyBuyerName}（未紐付け）` : "（未設定）";
      if (typeof b.buyerUserId === "string") {
        if (b.buyerUserId === "") { if (a.requestId) return invalid("このデータはアカウントを外せません（購入者は必ずメンバーです）。別のメンバーを選んでください"); a.purchaserId = ""; a.legacyBuyerName = String(b.buyerName ?? "").trim(); }
        else a.purchaserId = b.buyerUserId;
        note(a, userName(me), "buyer", before, a.purchaserId ? userName(a.purchaserId) : `${a.legacyBuyerName}（未紐付け）`, why);
      }
      if (typeof b.managerUserId === "string") { const prev = a.managerId ? userName(a.managerId) : "（未設定）"; a.managerId = b.managerUserId; note(a, userName(me), "manager", prev, a.managerId ? userName(a.managerId) : "（未設定）", why); }
      return { status: 200, json: { buyer: person(a.purchaserId, a.legacyBuyerName), manager: person(a.managerId) } };
    }

    let r: ReturnType<ExpenseHooks["find"]>;
    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/(classify|register-inventory|register-asset|assist)$/)) && method === "POST") {
      r = h.find(m[1]);
      const op = m[2];
      if (!r) return err(404, "NOT_FOUND", "見つかりません");
      if (op === "assist") return assist(r, b, me, role);
      if (!isAdmin) return forbidden();
      if (op === "classify") {
        if (["draft", "cancelled", "rejected"].includes(r.status)) return err(409, "INVALID_STATE", "申請中以降の申請だけ分類できます");
        const kind = String(b.kind ?? "");
        if (!["", "inventory", "digital_asset", "expense_only"].includes(kind)) return invalid("分類が正しくありません");
        if (links.has(r.id) && kind !== "inventory") return err(409, "ALREADY_REGISTERED", "物品管理に登録済みの申請の分類は変えられません");
        if (kind) classes.set(r.id, kind as Kind); else classes.delete(r.id);
        const pl = b.plan as Plan | undefined;
        if (pl && kind && kind !== "expense_only") {
          if (!String(pl.name ?? "").trim() || String(pl.name).length > 100) return invalid("名前は1〜100文字で入力してください");
          if (!Number.isInteger(pl.quantity) || pl.quantity < 1 || pl.quantity > 10000) return invalid("数量は1〜10000で入力してください");
          plans.set(r.id, { name: pl.name.trim(), categoryId: pl.categoryId ?? "", quantity: pl.quantity, location: pl.location ?? "", description: pl.description ?? "" });
        }
        h.push(r.id, me, "classify", r.status, r.status, `分類: ${kind}`);
        return { status: 200, json: h.view(r as never, role) };
      }
      if (b.received !== true) return invalid(op === "register-inventory" ? "実物を受け取ったことを確認してください（受領が確認できてから貸出可能になります）" : "購入・受領（入手）を確認してください");
      if (!RECEIVED.includes(r.status)) return err(409, "INVALID_STATE", "購入報告の後（購入・受領の後）に登録できます");
      if (links.has(r.id) || assetByReq.has(r.id)) return err(409, "ALREADY_REGISTERED", "この申請は登録済みです（二重には登録しません）");
      if (op === "register-inventory") {
        const base = plans.get(r.id);
        const plan: Plan = { name: String(b.name || base?.name || r.title), categoryId: String(b.categoryId || base?.categoryId || ""), quantity: Number(b.quantity || base?.quantity || r.quantity), location: String(b.location || base?.location || ""), description: String(b.description || base?.description || "") };
        if (!plan.name.trim() || !Number.isInteger(plan.quantity) || plan.quantity < 1) return invalid("名前・数量が正しくありません");
        let itemId: string;
        let kind: "created" | "added" = "created";
        if (b.existingItemId) {
          const it = activeItems().find((x) => x.id === b.existingItemId) as { id: string; mode: string; totalQuantity: number; available?: number } | undefined;
          if (!it) return invalid("追加先の物品が見つかりません");
          if (it.mode !== "quantity") return err(409, "NOT_QUANTITY_MODE", "個体管理の物品には、数量を追加できません（個体を登録してください）");
          it.totalQuantity += plan.quantity;
          if (typeof it.available === "number") it.available += plan.quantity;
          itemId = it.id;
          kind = "added";
        } else {
          const cat = (db as unknown as { categories?: { id: string; name: string }[] }).categories?.find((c) => c.id === plan.categoryId);
          itemId = `i-new-${db.items.length + 1}`;
          db.items.push({ ...db.items[0], id: itemId, name: plan.name.trim(), description: plan.description, category: cat?.name ?? "その他", categoryId: cat?.id ?? "cat-other", location: plan.location, mode: "quantity", totalQuantity: plan.quantity, outstanding: 0, unitCount: 0, available: plan.quantity, photoMediaId: null, borrowedByMe: 0, archived: false });
        }
        links.set(r.id, itemId);
        classes.set(r.id, "inventory");
        h.push(r.id, me, "register_inventory", r.status, r.status, `物品管理に登録（${kind === "created" ? "新規" : "既存へ追加"}・数量${plan.quantity}）`);
        return { status: 201, json: { itemId, kind, quantity: plan.quantity } };
      }
      const input = { name: r.title, kind: "other", licenseType: "unknown", ...b };
      const e = checkAsset(input);
      if (e) return invalid(e);
      const a: Asset = { id: `as-${++assetSeq}`, ...fromBody(input), purchaserId: r.requesterId, requestId: r.id, users: [], usageScope: "unconfirmed", scopeProjectId: "", managerId: "", legacyBuyerName: "", history: [] };
      assets.push(a);
      assetByReq.set(r.id, a.id);
      classes.set(r.id, "digital_asset");
      h.push(r.id, me, "register_asset", r.status, r.status, "デジタルアセットとして登録");
      return { status: 201, json: asView(a, false) };
    }
    return null;
  }
  return { handle, classificationOf };
}
