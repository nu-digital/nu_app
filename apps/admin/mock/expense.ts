// 開発用モック: 会計（支出申請・予算）。実APIの契約（docs/API.md「6. 会計」）に合わせた簡易版。
// 状態遷移・自分の申請は承認不可・予算集計は services/api/internal/expense の規則を写したもの。本物の認可の検査には使わない。
// 領収書（P5）・商品情報の取得（P2）・商品画像は docs/API.md「6. 会計」の契約に合わせている（Driveは使わず、ファイルの中身も保存しない）。
import type { MockResponse } from "./handler.ts";
import { createAssetsMock } from "./assets.ts";
import { ROLE_USERS, type Role } from "./fixtures.ts";
import { createBudgetMock } from "./expense-budget.ts";
import { createExtrasMock } from "./expense-extras.ts";
import { createImportMock } from "./expense-import.ts";

type Status = "draft" | "submitted" | "returned" | "approved" | "purchased" | "receipt_submitted" | "receipt_verified" | "settled" | "rejected" | "cancelled";
type Req = {
  id: string; seq: number; fiscalYearId: string; kind: string; status: Status; requesterId: string; categoryId: string; purposeKind: string; projectId: string;
  title: string; vendor: string; url: string; quantity: number; unitPriceYen: number; shippingYen: number; discountYen: number; plannedTotalYen: number;
  actualTotalYen: number | null; reason: string; receiptConfirmed: boolean; reapprovalNeeded: boolean; purchasedOn: string | null;
  submittedAt: string | null; decidedAt: string | null; settledAt: string | null; version: number; createdAt: string; paperReceipt?: string;
};
type Hist = { at: string; actorName: string; action: string; fromStatus: string; toStatus: string; diff: unknown; note: string };
type Receipt = { id: string; requestId: string; seq: number; originalName: string; mime: string; sizeBytes: number; status: "submitted" | "verified" | "rejected" | "superseded"; uploadedAt: string; decidedAt: string | null; note: string };

const TRANSITIONS: [Status, Status, boolean, boolean][] = [
  ["draft", "submitted", true, false], ["draft", "cancelled", true, false], ["submitted", "approved", false, true], ["submitted", "returned", false, true], ["submitted", "rejected", false, true],
  ["submitted", "cancelled", true, false], ["returned", "submitted", true, false], ["returned", "cancelled", true, false], ["approved", "purchased", true, false], ["approved", "cancelled", true, true],
  ["purchased", "receipt_submitted", true, false], ["purchased", "cancelled", false, true], ["receipt_submitted", "receipt_verified", false, true], ["receipt_submitted", "purchased", false, true],
  ["receipt_verified", "settled", false, true], ["receipt_verified", "receipt_submitted", false, true],
];
const NEXT: Record<Status, [string, string]> = {
  draft: ["内容を確認して申請する", ""], submitted: ["承認・差し戻し・却下を判断する", "承認待ち"], returned: ["指摘を直して再申請する", "申請者の修正待ち"], approved: ["購入したら購入報告をする", "購入待ち"],
  purchased: ["領収書を提出する", "領収書の提出待ち"], receipt_submitted: ["領収書を確認する", "領収書の確認待ち"], receipt_verified: ["精算する", "精算待ち"],
  settled: ["完了", "完了"], rejected: ["却下", "却下"], cancelled: ["取り消し", "取り消し"],
};

const err = (status: number, code: string, message: string): MockResponse => ({ status, json: { error: { code, message } } });
const invalid = (m: string) => err(422, "VALIDATION", m);
const day = (offset: number) => new Date(Date.now() - offset * 86400000).toISOString().slice(0, 10);
const svg = (label: string, hue: number): MockResponse => ({ status: 200, contentType: "image/svg+xml", raw: `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="240"><rect width="320" height="240" fill="hsl(${hue},40%,85%)"/><text x="160" y="125" font-size="20" text-anchor="middle" fill="#333">${label}</text></svg>` });

export function createExpenseMock(now: string, db: { items: Record<string, unknown>[] } = { items: [] }) {
  const years = [{ id: "fy-2026", label: "2026年度", startsOn: "2026-04-01", endsOn: "2027-03-31", budgetYen: 900000 }];
  const categories = ["物品", "印刷", "通信費", "交通費", "アセット・ソフトウェア", "その他"].map((name, i) => ({ id: `ec-${i + 1}`, name }));
  const alloc: Record<string, Record<string, number>> = { "fy-2026": { "ec-1": 500000, "ec-2": 100000, "ec-4": 150000 } };
  const projects: { id: string; name: string; kind: string; status: string; contentId?: string }[] = [
    { id: "pj-1", name: "秋の展示『光の庭』", kind: "event", status: "active" }, { id: "pj-2", name: "短編アニメ制作（架空）", kind: "work", status: "active", contentId: "c-2" },
  ];
  const rules: { id: string; name: string; description: string; kind: string; keywords: string[]; active: boolean }[] = [
    { id: "er-1", name: "領収書が発行されないもの", description: "領収書が発行されない支出は認められない。購入前に領収書が発行されることを確認する", kind: "confirm", keywords: [], active: true },
    { id: "er-2", name: "個人で備えるべきもの", description: "通常、個人で備えるべきものは認められない", kind: "ai_hint", keywords: [], active: true },
    { id: "er-3", name: "通信費", description: "インターネット・携帯電話などの通信費は認められない", kind: "ai_hint", keywords: ["回線", "wifi", "sim"], active: true },
    { id: "er-4", name: "飲食に関わる経費", description: "飲食に関わる経費は認められない", kind: "ai_hint", keywords: ["飲料", "弁当", "お菓子"], active: true },
  ];
  let seq = 0;
  const reqs: Req[] = [];
  const allReqs = reqs; // 作品・イベントの詳細用の別名（handle 内で reqs を局所変数が覆うため）
  const hist: Record<string, Hist[]> = {};
  const receipts: Receipt[] = [];
  const nameOf = (id: string) => Object.values(ROLE_USERS).find((u) => u.id === id)?.displayName ?? "不明";
  const push = (id: string, actor: string, action: string, from: string, to: string, note = "") => (hist[id] ??= []).push({ at: now, actorName: nameOf(actor), action, fromStatus: from, toStatus: to, diff: {}, note });
  const add = (o: Partial<Req> & { title: string; requesterId: string; status: Status }): Req => {
    seq++;
    const q = o.quantity ?? 1, u = o.unitPriceYen ?? 1000, s = o.shippingYen ?? 0, d = o.discountYen ?? 0;
    const r: Req = {
      id: `ex-${seq}`, seq, fiscalYearId: "fy-2026", kind: "purchase", categoryId: "ec-1", purposeKind: "work", projectId: "pj-2", vendor: "架空ストア", url: "", quantity: q, unitPriceYen: u, shippingYen: s, discountYen: d,
      plannedTotalYen: q * u + s - d, actualTotalYen: null, reason: "短編アニメの背景制作に必要なため。", receiptConfirmed: true, reapprovalNeeded: false, purchasedOn: null, submittedAt: now, decidedAt: null, settledAt: null, version: 1, createdAt: now, ...o,
    };
    reqs.push(r);
    push(r.id, r.requesterId, "create", "", "draft");
    return r;
  };
  add({ title: "ペンタブレット（下書き）", requesterId: "u-member", status: "draft", unitPriceYen: 8800, receiptConfirmed: false });
  const ret = add({ title: "展示用の額縁", requesterId: "u-member", status: "returned", purposeKind: "event", projectId: "pj-1", unitPriceYen: 2200, quantity: 4 });
  push(ret.id, "u-admin", "transition", "submitted", "returned", "購入理由に、何点の展示に使うかを書いてください。");
  add({ title: "液晶モニターアーム", requesterId: "u-member", status: "approved", unitPriceYen: 5980 });
  const pu = add({ title: "背景素材の本", requesterId: "u-member", status: "purchased", purposeKind: "learning", projectId: "", unitPriceYen: 3300, actualTotalYen: 3300, purchasedOn: day(18) });
  push(pu.id, "u-member", "transition", "approved", "purchased");
  const rs = add({ title: "展示用LEDライト", requesterId: "u-member", status: "receipt_submitted", purposeKind: "event", projectId: "pj-1", unitPriceYen: 4400, actualTotalYen: 4400, purchasedOn: day(5) });
  receipts.push({ id: "rc-1", requestId: rs.id, seq: 1, originalName: "2026-11-24_receipt.pdf", mime: "application/pdf", sizeBytes: 182000, status: "submitted", uploadedAt: now, decidedAt: null, note: "" });
  add({ title: "ポスター印刷", requesterId: "u-member", status: "settled", categoryId: "ec-2", purposeKind: "event", projectId: "pj-1", unitPriceYen: 12000, actualTotalYen: 12000, purchasedOn: day(30) });
  add({ title: "サウンド素材ライセンス", requesterId: "u-editor", status: "submitted", categoryId: "ec-5", unitPriceYen: 9800, reason: "短編アニメのBGMに使うため。商用利用できるものを選んだ。" });
  add({ title: "スキャナー（自分の申請）", requesterId: "u-admin", status: "submitted", unitPriceYen: 21800 });
  add({ title: "モバイルWi-Fi回線の契約", requesterId: "u-editor", status: "submitted", categoryId: "ec-3", unitPriceYen: 3000, reason: "外出先で作業するための回線。" });
  const rv = add({ title: "三脚", requesterId: "u-editor", status: "receipt_verified", unitPriceYen: 6500, actualTotalYen: 6500, purchasedOn: day(9), purposeKind: "event", projectId: "pj-1" });
  receipts.push({ id: "rc-2", requestId: rv.id, seq: 1, originalName: "tripod.jpg", mime: "image/jpeg", sizeBytes: 940000, status: "verified", uploadedAt: now, decidedAt: now, note: "" });

  // 紙の領収書で提出する購入（管理者の待ち行列の確認用）
  const pp = add({ title: "資料用の書籍（紙の領収書）", requesterId: "u-member", status: "purchased", categoryId: "ec-2", purposeKind: "learning", projectId: "", unitPriceYen: 2700, actualTotalYen: 2700, purchasedOn: day(3) });
  pp.paperReceipt = "promised";

  const view = (r: Req, role: Role) => {
    const isReq = r.requesterId === ROLE_USERS[role].id, isAdmin = role === "admin" || role === "owner";
    const [yes, no] = NEXT[r.status];
    const act = r.status === "draft" || r.status === "returned" || r.status === "approved" || r.status === "purchased" ? isReq : ["submitted", "receipt_submitted", "receipt_verified"].includes(r.status) ? isAdmin && !isReq : true;
    const { seq: sq, ...rest } = r;
    return { ...rest, paperReceipt: r.paperReceipt ?? "", ...extras.imageFields(r.id), number: `EX-${String(sq).padStart(4, "0")}`, requesterName: nameOf(r.requesterId), nextAction: act ? yes : no };
  };
  const find = (id: string) => reqs.find((x) => x.id === id);
  // 購入品の分類・物品登録・デジタルアセット・AI補助（mock/assets.ts）
  const assetsMock = createAssetsMock(db, {
    find: (id) => find(id) as never, view: view as never, push, projects, nameOf,
    categoryName: (id) => categories.find((c) => c.id === id)?.name ?? "",
  });
  // 予算ダッシュボードの拡張・予算振替・紙の領収書・台帳の同期は expense-budget.ts
  // 整合性の確認・振替の上限の設定・商品画像は expense-extras.ts
  const extras = createExtrasMock({ now, find, view: (r, role) => view(r as never, role), push, nameOf });
  const importMock = createImportMock(now);
  const budget = createBudgetMock({ now, years, categories, alloc, reqs, find, view: view as never, push, nameOf, policy: extras.policy });

  function summary(fyId: string) {
    const fy = years.find((y) => y.id === fyId) ?? years[0];
    const rows = reqs.filter((r) => r.fiscalYearId === fy.id);
    const kindOf = (r: Req) => (["purchased", "receipt_submitted", "receipt_verified", "settled"].includes(r.status) ? "p" : r.status === "approved" ? "s" : ["draft", "submitted"].includes(r.status) ? "u" : "");
    const amt = (r: Req) => (kindOf(r) === "p" ? (r.actualTotalYen ?? r.plannedTotalYen) : r.plannedTotalYen);
    const sum = (k: string, f: (r: Req) => boolean = () => true) => rows.filter((r) => kindOf(r) === k && f(r)).reduce((a, r) => a + amt(r), 0);
    const purchased = sum("p"), scheduled = sum("s"), unapproved = sum("u");
    const al = alloc[fy.id] ?? {};
    const brk = (key: (r: Req) => string, names: Record<string, string>, empty: string, withBudget: boolean) => {
      const ids = [...new Set(rows.filter((r) => kindOf(r)).map(key))].sort();
      return ids.map((id) => {
        const m = rows.filter((r) => kindOf(r) && key(r) === id);
        const part = (k: string) => m.filter((r) => kindOf(r) === k).reduce((a, r) => a + amt(r), 0);
        return { id, name: id === "" ? empty : names[id], ...(withBudget && id in al ? { budgetYen: al[id] } : {}), purchasedYen: part("p"), scheduledYen: part("s"), unapprovedYen: part("u"), count: m.length };
      });
    };
    return {
      ...budget.summaryExtra(fy.id),
      fiscalYear: { id: fy.id, label: fy.label }, budgetYen: fy.budgetYen, purchasedYen: purchased, scheduledYen: scheduled, unapprovedYen: unapproved, remainingYen: fy.budgetYen - purchased,
      afterScheduledYen: fy.budgetYen - purchased - scheduled, unsettledYen: sum("p", (r) => r.status !== "settled"), unallocatedYen: fy.budgetYen - Object.values(al).reduce((a, b) => a + b, 0),
      receiptMissing: rows.filter((r) => r.status === "purchased").length, receiptPending: rows.filter((r) => r.status === "receipt_submitted").length, settlePending: rows.filter((r) => r.status === "receipt_verified").length,
      consumptionRate: fy.budgetYen > 0 ? purchased / fy.budgetYen : 0,
      byCategory: brk((r) => r.categoryId, Object.fromEntries(categories.map((c) => [c.id, c.name])), "（カテゴリなし）", true),
      byProject: brk((r) => r.projectId, Object.fromEntries(projects.map((p) => [p.id, p.name])), "（紐付けなし）", false),
    };
  }

  function check(b: Record<string, unknown>, forSubmit: boolean): string | null {
    if (!["purchase", "transport", "other"].includes(String(b.kind))) return "種別が正しくありません";
    if (!["work", "event", "learning", "operation", "other"].includes(String(b.purposeKind))) return "目的の区分が正しくありません";
    const q = Number(b.quantity), u = Number(b.unitPriceYen), s = Number(b.shippingYen ?? 0), d = Number(b.discountYen ?? 0);
    if (![q, u, s, d].every(Number.isInteger) || q < 1 || q > 10000 || u < 0 || s < 0 || d < 0 || q * u + s - d < 0) return "金額が正しくありません";
    if (b.url && !/^https?:\/\/[^@/]+/i.test(String(b.url))) return "URLはhttp://またはhttps://で始まる形式で入力してください";
    if (forSubmit) {
      if (!String(b.title ?? "").trim()) return "件名を入力してください";
      if (!String(b.reason ?? "").trim()) return "購入理由を入力してください";
      if (!b.categoryId) return "カテゴリを選んでください";
      if (!b.receiptConfirmed) return "領収書が発行されることを確認してください（領収書が発行されない支出は認められません）";
      if ((b.purposeKind === "work" || b.purposeKind === "event") && !b.projectId) return "作品制作・イベントの支出は、対象の作品・イベントを選んでください";
    }
    return null;
  }
  const fields = (b: Record<string, unknown>) => {
    const q = Number(b.quantity), u = Number(b.unitPriceYen), s = Number(b.shippingYen ?? 0), d = Number(b.discountYen ?? 0);
    return {
      kind: String(b.kind), purposeKind: String(b.purposeKind), categoryId: String(b.categoryId ?? ""), projectId: String(b.projectId ?? ""), title: String(b.title ?? "").trim(), vendor: String(b.vendor ?? "").trim(),
      url: String(b.url ?? "").trim(), quantity: q, unitPriceYen: u, shippingYen: s, discountYen: d, plannedTotalYen: q * u + s - d, reason: String(b.reason ?? "").trim(), receiptConfirmed: Boolean(b.receiptConfirmed),
    };
  };

  /** 会計のAPI。該当しなければ null を返す（呼び出し側が404にする）。 */
  return function handle(method: string, p: string, q: URLSearchParams, b: Record<string, unknown>, role: Role): MockResponse | null {
    const im = importMock.handle(method, p, b, role);
    if (im) return im;
    const ex2 = extras.handle(method, p, b, role);
    if (ex2) return ex2;
    const extra = assetsMock.handle(method, p, q, b, role);
    if (extra) return extra;
    if (!p.startsWith("/expense/")) return null;
    const me = ROLE_USERS[role];
    const isAdmin = role === "admin" || role === "owner";
    const forbidden = () => err(403, "FORBIDDEN", "この操作を行う権限がありません。");
    let m: RegExpMatchArray | null;
    const ext = budget.handle(method, p, q, b, role);
    if (ext) return ext;

    if (p === "/expense/meta" && method === "GET") {
      return { status: 200, json: { years: years.map(({ budgetYen, ...y }) => (void budgetYen, y)), categories, rules: rules.filter((r) => r.active).map(({ active, ...r }) => (void active, r)), projects } };
    }
    if (p === "/expense/years" && method === "POST") {
      if (!isAdmin) return forbidden();
      if (!String(b.label ?? "").trim() || !b.startsOn || !b.endsOn || String(b.endsOn) <= String(b.startsOn)) return invalid("期間（開始日・終了日）が正しくありません");
      if (!Number.isInteger(b.budgetYen) || Number(b.budgetYen) < 0) return invalid("使用可能額が正しくありません");
      const y = { id: `fy-${years.length + 2026}`, label: String(b.label), startsOn: String(b.startsOn), endsOn: String(b.endsOn), budgetYen: Number(b.budgetYen) };
      years.push(y);
      return { status: 201, json: { id: y.id, label: y.label, budgetYen: y.budgetYen } };
    }
    if ((m = p.match(/^\/expense\/years\/([^/]+)\/budget$/)) && method === "PUT") {
      if (!isAdmin) return forbidden();
      const y = years.find((x) => x.id === m![1]);
      if (!y) return invalid("年度が見つかりません");
      if (!Number.isInteger(b.budgetYen) || Number(b.budgetYen) < 0) return invalid("使用可能額が正しくありません");
      y.budgetYen = Number(b.budgetYen);
      alloc[y.id] = Object.fromEntries(((b.allocations as { categoryId: string; amountYen: number }[]) ?? []).map((a) => [a.categoryId, a.amountYen]));
      budget.resetBudget(y.id);
      return { status: 200, json: { ok: true } };
    }
    if (p === "/expense/projects" && method === "POST") {
      const name = String(b.name ?? "").trim();
      if (!name || name.length > 80) return invalid("名前は1〜80文字で入力してください");
      if (!["work", "event", "other"].includes(String(b.kind))) return invalid("種別が正しくありません");
      const pj = { id: `pj-${projects.length + 1}`, name, kind: String(b.kind), status: String(b.status || "planning") };
      projects.push(pj);
      return { status: 201, json: pj };
    }
    if ((m = p.match(/^\/expense\/projects\/([^/]+)$/)) && method === "GET") {
      const pj = projects.find((x) => x.id === m![1]);
      if (!pj) return err(404, "NOT_FOUND", "見つかりません");
      const involved = isAdmin || pj.id === "pj-1"; // 簡易: 管理者と、展示の関係者（member）にだけ金額を見せる
      const reqs = allReqs.filter((r) => r.projectId === pj.id && !["draft", "cancelled", "rejected", "returned"].includes(r.status));
      const actual = (r: (typeof reqs)[number]) => ["purchased", "receipt_submitted", "receipt_verified", "settled"].includes(r.status);
      const amt = (r: (typeof reqs)[number]) => (actual(r) ? (r.actualTotalYen ?? r.plannedTotalYen) : r.plannedTotalYen);
      const purchasedYen = reqs.filter(actual).reduce((a, r) => a + amt(r), 0);
      const settledYen = reqs.filter((r) => r.status === "settled").reduce((a, r) => a + amt(r), 0);
      return { status: 200, json: {
        id: pj.id, name: pj.name, kind: pj.kind, status: pj.status, note: "", contentId: pj.id === "pj-2" ? "c-2" : "", startsOn: null, endsOn: null, canSeeSpending: involved,
        createdBy: { userId: "u-admin", displayName: nameOf("u-admin"), avatarMediaId: "", linked: true },
        ...(pj.id === "pj-2" ? { content: { id: "c-2", title: pj.name, type: "project", section: "project", isPublished: false, hasUnpublishedChanges: false } } : {}),
        members: [{ userId: "u-admin", displayName: nameOf("u-admin"), avatarMediaId: "", role: "この作品・イベントを登録" }, { userId: "u-editor", displayName: nameOf("u-editor"), avatarMediaId: "", role: "共同編集者" }],
        assets: pj.id === "pj-2" ? [{ id: "as-1", name: "動画編集ソフト 年間ライセンス（架空）", vendor: "架空ソフト社", url: "", usageScope: "seat_limited", userCount: 1 }] : [],
        items: [],
        ...(involved ? {
          spending: { pendingOrApprovedYen: reqs.filter((r) => !actual(r)).reduce((a, r) => a + amt(r), 0), purchasedYen, settledYen, unsettledYen: purchasedYen - settledYen },
          requests: reqs.map((r) => ({ id: r.id, number: `EX-${String(r.seq).padStart(4, "0")}`, title: r.title, status: r.status, amountYen: amt(r), actual: actual(r), buyer: { userId: r.requesterId, displayName: nameOf(r.requesterId), avatarMediaId: "", linked: true }, itemId: "", itemName: "", assetId: "", assetName: "" })),
        } : {}),
      } };
    }
    if ((m = p.match(/^\/expense\/projects\/([^/]+)$/)) && method === "PATCH") {
      if (!isAdmin) return forbidden();
      const pj = projects.find((x) => x.id === m![1]);
      if (!pj) return err(404, "NOT_FOUND", "見つかりません");
      Object.assign(pj, { name: String(b.name ?? pj.name).trim(), kind: String(b.kind ?? pj.kind), status: String(b.status ?? pj.status) });
      return { status: 200, json: pj };
    }
    if (p === "/expense/rules" && method === "POST") {
      if (!isAdmin) return forbidden();
      const name = String(b.name ?? "").trim();
      if (!name) return invalid("名前を入力してください");
      const r = { id: `er-${rules.length + 1}`, name, description: String(b.description ?? ""), kind: String(b.kind), keywords: (b.keywords as string[]) ?? [], active: true };
      rules.push(r);
      return { status: 201, json: { id: r.id, name: r.name, kind: r.kind, active: true } };
    }
    if ((m = p.match(/^\/expense\/rules\/([^/]+)$/)) && method === "PATCH") {
      if (!isAdmin) return forbidden();
      const r = rules.find((x) => x.id === m![1]);
      if (!r) return err(404, "NOT_FOUND", "見つかりません");
      if (typeof b.active !== "boolean") return invalid("有効/無効を指定してください");
      Object.assign(r, { name: String(b.name ?? r.name), description: String(b.description ?? r.description), keywords: (b.keywords as string[]) ?? r.keywords, active: b.active });
      return { status: 200, json: { id: r.id, name: r.name, kind: r.kind, active: r.active } };
    }
    if (p === "/expense/summary" && method === "GET") return isAdmin ? { status: 200, json: summary(q.get("fiscalYearId") ?? "") } : forbidden();

    if (p === "/expense/requests" && method === "GET") {
      const all = q.get("scope") === "all";
      if (all && !isAdmin) return forbidden();
      const items = reqs.filter((r) => (all || r.requesterId === me.id) && (!q.get("status") || r.status === q.get("status"))).reverse().map((r) => view(r, role));
      return { status: 200, json: { items } };
    }
    if (p === "/expense/requests" && method === "POST") {
      const e = check(b, false);
      if (e) return invalid(e);
      const r = add({ ...fields(b), requesterId: me.id, status: "draft", submittedAt: null });
      return { status: 201, json: view(r, role) };
    }
    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/buyer$/)) && method === "PATCH") {
      if (!isAdmin) return err(403, "FORBIDDEN", "この操作を行う権限がありません。");
      const r = find(m[1]);
      if (!r) return err(404, "NOT_FOUND", "見つかりません");
      if (!String(b.note ?? "").trim()) return err(422, "VALIDATION", "変更の理由を入力してください");
      const before = nameOf(r.requesterId);
      if (typeof b.buyerUserId === "string" && b.buyerUserId) r.requesterId = b.buyerUserId;
      push(r.id, me.id, "change_buyer", "", "", `${before} → ${nameOf(r.requesterId)}（${String(b.note)}）`);
      return { status: 200, json: { request: view(r, role), buyer: { userId: r.requesterId, displayName: nameOf(r.requesterId), avatarMediaId: "", linked: true }, manager: null } };
    }
    if ((m = p.match(/^\/expense\/requests\/([^/]+)$/))) {
      const r = find(m[1]);
      if (!r || (r.requesterId !== me.id && !isAdmin)) return err(404, "NOT_FOUND", "見つかりません");
      if (method === "GET") return { status: 200, json: { request: view(r, role), history: hist[r.id] ?? [], buyer: { userId: r.requesterId, displayName: nameOf(r.requesterId), avatarMediaId: "", linked: true }, manager: null, ...(isAdmin ? { classification: assetsMock.classificationOf(r as never) } : {}) } };
      if (method === "PATCH") {
        if (r.requesterId !== me.id) return forbidden();
        if (r.status !== "draft" && r.status !== "returned") return err(409, "NOT_EDITABLE", "申請後は内容を直せません（差し戻されたときに直せます）");
        const e = check({ kind: r.kind, ...b }, false);
        if (e) return invalid(e);
        Object.assign(r, fields({ kind: r.kind, ...b }));
        push(r.id, me.id, "update", r.status, r.status);
        return { status: 200, json: view(r, role) };
      }
    }
    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/transition$/)) && method === "POST") {
      const r = find(m[1]);
      if (!r || (r.requesterId !== me.id && !isAdmin)) return err(404, "NOT_FOUND", "見つかりません");
      const to = String(b.to) as Status;
      const isReq = r.requesterId === me.id;
      const t = TRANSITIONS.find(([f, x]) => f === r.status && x === to);
      if (!t) return err(409, "INVALID_TRANSITION", "その操作はできない状態です。");
      if (isAdmin && t[3] && isReq) return forbidden();
      if (!((isReq && t[2]) || (isAdmin && t[3] && !isReq))) return forbidden();
      if (to === "receipt_submitted" || to === "receipt_verified") return err(409, "RECEIPT_REQUIRED", "領収書のアップロード（Google Driveへの保存）が必要です。");
      const note = String(b.note ?? "").trim();
      if ((to === "returned" || to === "rejected") && !note) return invalid("差し戻し・却下の理由（メモ）を入力してください");
      let next = to;
      if (to === "submitted") {
        const e = check({ ...r }, true);
        if (e) return invalid(e);
        r.submittedAt = now;
      }
      if (to === "purchased" && r.status === "approved") {
        if (!Number.isInteger(b.actualYen) || Number(b.actualYen) < 0) return invalid("実際の購入金額（円）を入力してください");
        if (!b.purchasedOn || String(b.purchasedOn) > day(-1)) return invalid("購入日が正しくありません（未来の日付は指定できません）");
        r.actualTotalYen = Number(b.actualYen);
        r.purchasedOn = String(b.purchasedOn);
        if (r.actualTotalYen > r.plannedTotalYen + Math.max(r.plannedTotalYen * 0.1, 3000)) { next = "submitted"; r.reapprovalNeeded = true; }
      }
      const from = r.status;
      r.status = next;
      r.version++;
      if (to === "approved" || to === "returned" || to === "rejected") r.decidedAt = now;
      if (to === "settled") r.settledAt = now;
      push(r.id, me.id, "transition", from, next, note);
      return { status: 200, json: view(r, role) };
    }
    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/receipts$/))) {
      const r = find(m[1]);
      if (!r || (r.requesterId !== me.id && !isAdmin)) return err(404, "NOT_FOUND", "見つかりません");
      if (method === "GET") return { status: 200, json: { items: receipts.filter((x) => x.requestId === r.id).map(({ requestId, ...x }) => (void requestId, x)) } };
      if (method === "POST") {
        if (r.requesterId !== me.id) return forbidden();
        if (r.status !== "purchased" && r.status !== "receipt_submitted" && r.status !== "receipt_verified") return err(409, "INVALID_STATE", "購入報告の後に領収書を提出できます");
        const n = receipts.filter((x) => x.requestId === r.id).length + 1;
        const rc: Receipt = { id: `rc-${receipts.length + 1}`, requestId: r.id, seq: n, originalName: `領収書${n}.pdf`, mime: "application/pdf", sizeBytes: 120000, status: "submitted", uploadedAt: now, decidedAt: null, note: "" };
        receipts.push(rc);
        const from = r.status;
        if (from !== "receipt_submitted") { r.status = "receipt_submitted"; r.version++; }
        push(r.id, me.id, "receipt_submitted", from, r.status);
        const { requestId, ...out } = rc;
        void requestId;
        return { status: 201, json: out };
      }
    }
    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/receipts\/decision$/)) && method === "POST") {
      if (!isAdmin) return forbidden();
      const r = find(m[1]);
      if (!r) return err(404, "NOT_FOUND", "見つかりません");
      if (r.requesterId === me.id) return forbidden();
      if (b.decision !== "verified" && b.decision !== "rejected") return invalid("decisionはverifiedまたはrejectedです");
      const note = String(b.note ?? "").trim();
      if (b.decision === "rejected" && !note) return invalid("差し戻しの理由（不備の内容）を入力してください");
      const pending = receipts.filter((x) => x.requestId === r.id && x.status === "submitted");
      if (r.status !== "receipt_submitted" || (pending.length === 0 && r.paperReceipt !== "received")) return err(409, "NO_RECEIPT", "確認待ちの領収書がありません");
      if (b.decision === "rejected") r.paperReceipt = ""; // 紙は再提出待ちに戻る
      for (const x of pending) { x.status = b.decision === "verified" ? "verified" : "rejected"; x.decidedAt = now; x.note = note; }
      const to: Status = b.decision === "verified" ? "receipt_verified" : "purchased";
      push(r.id, me.id, b.decision === "verified" ? "receipt_verified" : "receipt_rejected", r.status, to, note);
      r.status = to;
      r.version++;
      return { status: 200, json: view(r, role) };
    }
    if ((m = p.match(/^\/expense\/receipts\/([^/]+)\/file$/)) && method === "GET") return receipts.some((x) => x.id === m![1]) ? svg("領収書（見本）", 40) : err(404, "NOT_FOUND", "見つかりません");
    if (p === "/expense/product-info" && method === "POST") {
      const url = String(b.url ?? "");
      if (!/^https?:\/\/[^@/]+/.test(url)) return err(422, "BAD_URL", "URLはhttp://またはhttps://で始まる形式で入力してください");
      if (url.includes("internal")) return err(422, "FORBIDDEN_URL", "このURLには接続できません");
      if (url.includes("unreadable")) return err(502, "FETCH_FAILED", "ページを読み取れませんでした。商品名や価格は手動で入力してください");
      if (url.includes("limit")) return err(429, "RATE_LIMITED", "商品情報の取得が多すぎます。少し待ってから、または手動で入力してください");
      if (url.includes("partial")) return { status: 200, json: { product: { title: "名前だけ読めた商品", priceYen: null, sources: ["og"] }, hints: null, finalUrl: url } };
      const usd = url.includes("usd");
      return {
        status: 200,
        json: {
          product: { title: "高耐久HDMIケーブル 2m（架空）", siteName: "example-shop.test", brand: "", imageUrl: "https://example-shop.test/img/hdmi.jpg", description: "", priceYen: usd ? null : 1280, priceRaw: usd ? "12.99" : "1280", currency: usd ? "USD" : "JPY", sku: "", sources: ["json-ld"] },
          hints: url.includes("wifi") ? [{ ruleId: "er-3", name: "通信費", description: "インターネット・携帯電話などの通信費は認められない" }] : [],
          finalUrl: url,
        },
      };
    }
    if (p === "/expense/product-image" && method === "GET") return svg("商品画像（見本）", 200);
    return null;
  };
}
