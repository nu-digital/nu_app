// デジタルアセットと、購入品の分類・物品登録・AI補助の型と純粋関数（HTTP・Reactに依存しない。単体テストの対象）。
// 契約は docs/API.md「6. 会計」。ライセンスキー・パスワードは保存も表示もしない。
import type { ExpenseRequest, Tone } from "./expense-view";

export type AssetKind = "asset" | "software" | "subscription" | "other";
export type LicenseType = "perpetual" | "subscription" | "personal" | "team" | "seat" | "unknown";
export type AssetUser = { userId: string; displayName: string; avatarMediaId?: string; projectId: string; projectName: string };
/** 購入者・管理担当者の表示用（アカウントに紐付いていない購入者は linked=false で、台帳の表記だけを持つ） */
export type PersonRef = { userId: string; displayName: string; avatarMediaId: string; linked: boolean };
/** 利用形態（ライセンス条件に応じて管理者が設定。購入元だけで全員が使えるとは判断しない） */
export type UsageScope = "unconfirmed" | "org_shared" | "seat_limited" | "named_members" | "project_only";
export type AssetHistoryItem = { at: string; actorName: string; field: "buyer" | "manager" | "usage_scope" | "scope_project" | "seats"; before: string; after: string; note: string };
export type Asset = {
  id: string; name: string; kind: AssetKind; vendor: string; url: string; licenseType: LicenseType; seats: number | null; purchasedOn: string | null;
  priceYen: number | null; expiresOn: string | null; autoRenew: boolean | null; purchaser: string; requestId: string; note: string; userCount: number; users?: AssetUser[];
  /** 画像と補完の状態（APIが返すときだけ。identified=確認済み／provisional=暫定／空=未補完） */
  imageMediaId?: string; imageSourceUrl?: string; imageNote?: string; enrichmentStatus?: string;
  usageScope?: UsageScope; scopeProjectId?: string; scopeProjectName?: string;
  /** seats があるときの残り席数（seats − 割り当て人数） */
  seatsRemaining?: number | null;
  buyer?: PersonRef | null; manager?: PersonRef | null;
  /** 一覧のカード用: 利用できるメンバー（先頭から）と、使っている作品・イベント名 */
  members?: AssetUser[]; projects?: string[];
  history?: AssetHistoryItem[];
};
export type AssetInput = {
  name: string; kind: AssetKind; vendor: string; url: string; licenseType: LicenseType; seats: number | null; purchasedOn: string; priceYen: number | null;
  expiresOn: string; autoRenew: boolean | null; note: string;
  usageScope?: UsageScope; scopeProjectId?: string;
};

export const ASSET_KINDS: { value: AssetKind; label: string }[] = [
  { value: "asset", label: "素材・アセット" }, { value: "software", label: "ソフトウェア" }, { value: "subscription", label: "サブスクリプション" }, { value: "other", label: "その他" },
];
export const LICENSE_TYPES: { value: LicenseType; label: string }[] = [
  { value: "perpetual", label: "永続" }, { value: "subscription", label: "サブスク" }, { value: "personal", label: "個人" }, { value: "team", label: "団体" }, { value: "seat", label: "シート" }, { value: "unknown", label: "不明" },
];
export const assetKindLabel = (v: string) => ASSET_KINDS.find((k) => k.value === v)?.label ?? v;
export const licenseLabel = (v: string) => LICENSE_TYPES.find((k) => k.value === v)?.label ?? v;

/** 契約期限の状態。期限切れ・30日以内を強調する（色だけに頼らず、文字と記号でも示す）。 */
export type ExpiryState = { key: "none" | "expired" | "soon" | "ok"; label: string; tone: Tone; icon: string; days: number | null };
export const EXPIRY_SOON_DAYS = 30;
export function expiryState(expiresOn: string | null | undefined, now: Date = new Date()): ExpiryState {
  const m = expiresOn ? /^(\d{4})-(\d{2})-(\d{2})/.exec(expiresOn) : null;
  if (!m) return { key: "none", label: "期限なし", tone: "neutral", icon: "・", days: null };
  const days = Math.round((Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) - Date.UTC(now.getFullYear(), now.getMonth(), now.getDate())) / 86400000);
  if (days < 0) return { key: "expired", label: `期限切れ（${-days}日前）`, tone: "danger", icon: "✕", days };
  if (days <= EXPIRY_SOON_DAYS) return { key: "soon", label: days === 0 ? "今日が期限" : `期限まで${days}日`, tone: "warning", icon: "!", days };
  return { key: "ok", label: `期限まで${days}日`, tone: "success", icon: "✓", days };
}

/** 一覧の並び: 契約期限が近い順（期限切れが先頭）。期限なしは最後、同じなら名前順。 */
export function sortAssets(items: Asset[]): Asset[] {
  return [...items].sort((a, b) => {
    if (a.expiresOn && b.expiresOn) return a.expiresOn.localeCompare(b.expiresOn) || a.name.localeCompare(b.name, "ja");
    if (a.expiresOn) return -1;
    if (b.expiresOn) return 1;
    return a.name.localeCompare(b.name, "ja");
  });
}

/** 利用者の設定の失敗の文言 */
export function assetErrorText(e: unknown): string | null {
  const x = (e ?? {}) as { code?: string; message?: string };
  if (x.code === "SEATS_EXCEEDED") return `${x.message ?? "利用可能人数を超えています。"} 人数を減らすか、「利用可能人数」がライセンスの条件と合っているか確認してください。`;
  return null;
}

// ---- 購入品の分類・物品登録 ----
export type ClassKind = "inventory" | "digital_asset" | "expense_only";
export type RegisterPlan = { name: string; categoryId: string; quantity: number; location: string; description: string };
export type Classification = {
  classification: ClassKind | "";
  suggestion: { kind: ClassKind | ""; confidence: "high" | "low" | ""; rule: string };
  registerPlan: RegisterPlan | null;
  linkedItemId: string; assetId: string;
  duplicates: { itemId: string; name: string }[] | null;
};
export type AdminRequestDetail = {
  request: ExpenseRequest;
  history: { at: string; actorName: string; action: string; fromStatus: string; toStatus: string; diff: unknown; note: string }[];
  classification?: Classification;
};

export const CLASS_CHOICES: { value: ClassKind | "later"; label: string; hint: string }[] = [
  { value: "inventory", label: "物品管理に追加", hint: "実物を受け取ったあと、貸出できる物品として登録します。" },
  { value: "digital_asset", label: "デジタルアセットとして管理", hint: "ソフトウェア・素材・サブスクなど。ライセンスや利用者を管理します。" },
  { value: "expense_only", label: "会計記録のみ", hint: "消耗品・交通費など。物品やアセットには登録しません。" },
  { value: "later", label: "あとで決める", hint: "分類せずに進めます。購入後でも決められます。" },
];
export const classLabel = (v: string) => CLASS_CHOICES.find((c) => c.value === v)?.label ?? "未分類";
/** 実物の受領を確認できる状態（購入報告の後）。登録の操作はここから有効になる */
export const isReceivedStatus = (s: string) => ["purchased", "receipt_submitted", "receipt_verified", "settled"].includes(s);

/** 申請から、登録の準備フォームの初期値（商品名・数量を引き継ぐ。保存済みの準備があればそれを優先） */
export function planFromRequest(r: Pick<ExpenseRequest, "title" | "quantity">, saved: RegisterPlan | null, defaultCategoryId = ""): RegisterPlan {
  if (saved && saved.name) return { ...saved };
  return { name: r.title, categoryId: defaultCategoryId, quantity: r.quantity, location: "", description: "" };
}
export function planProblem(p: RegisterPlan): string | null {
  if (!p.name.trim()) return "物品名を入力してください。";
  if (p.name.length > 100) return "名前は100文字までです。";
  if (!Number.isInteger(p.quantity) || p.quantity < 1 || p.quantity > 10000) return "数量は1〜10000で入力してください。";
  if (p.location.length > 50) return "保管場所は50文字までです。";
  if (p.description.length > 1000) return "説明は1000文字までです。";
  return null;
}
/** 提案の表示。確からしさが high 以外は「要確認」。提案は確定ではない */
export function suggestionView(s: Classification["suggestion"] | undefined): { kind: ClassKind; label: string; needsCheck: boolean } | null {
  if (!s || !s.kind) return null;
  return { kind: s.kind, label: classLabel(s.kind), needsCheck: s.confidence !== "high" };
}
export function registerErrorText(e: unknown): string | null {
  const x = (e ?? {}) as { code?: string };
  if (x.code === "ALREADY_REGISTERED") return "この申請は、すでに登録されています（二重には登録しません）。";
  if (x.code === "NOT_QUANTITY_MODE") return "個体管理の物品には数量を追加できません。新しい物品として登録するか、物品の画面で個体を登録してください。";
  if (x.code === "INVALID_STATE") return "購入報告のあとに登録できます。";
  return null;
}

// ---- 商品情報の補完の状態（会計台帳からの移行など。色だけに頼らず、記号と文字で示す） ----
export type EnrichmentView = { key: "identified" | "provisional" | "none"; label: string; tone: Tone; icon: string; help: string };
export function enrichmentView(status: string | undefined | null): EnrichmentView {
  if (status === "identified") return { key: "identified", label: "確認済み", tone: "success", icon: "✓", help: "商品が特定され、情報を確認済みです。" };
  if (status === "provisional") return { key: "provisional", label: "暫定（要確認）", tone: "warning", icon: "!", help: "自動で補った暫定の情報です。商品名・画像・出典が合っているか確認してください。" };
  return { key: "none", label: "未補完", tone: "neutral", icon: "・", help: "商品の画像や説明は、まだ補われていません。" };
}

// ---- ぬるとの対話（申請の下書き補助） ----
export type ChatMsg = { role: "user" | "assistant"; text: string };
export const ASSIST_MAX_MESSAGES = 12;
export const ASSIST_MAX_CHARS = 2000;
export const ASSIST_MAX_TOTAL = 8000;
/** 項目名（APIの changed の値）→ 画面の項目名 */
export const FIELD_LABELS: Record<string, string> = {
  title: "件名", vendor: "購入先", url: "商品のURL", quantity: "数量", unitPriceYen: "単価", shippingYen: "送料", discountYen: "割引", reason: "購入理由", purposeKind: "目的", categoryId: "カテゴリ", projectId: "作品・イベント",
};
export const fieldLabel = (k: string) => FIELD_LABELS[k] ?? k;
/** 送信できるか（件数・文字数）。できなければ理由（新しい会話を促す）を返す */
export function chatProblem(history: ChatMsg[], next: string): string | null {
  const t = next.trim();
  if (!t) return "メッセージを入力してください。";
  if (t.length > ASSIST_MAX_CHARS) return `1回のメッセージは${ASSIST_MAX_CHARS}文字までです。`;
  if (history.length + 1 > ASSIST_MAX_MESSAGES || history.reduce((a, m) => a + m.text.length, 0) + t.length > ASSIST_MAX_TOTAL) return "会話が長くなりました。「新しい会話にする」を押して、続きを相談してください。";
  return null;
}
export function assistErrorText(e: unknown): { text: string; disabled: boolean } {
  const x = (e ?? {}) as { status?: number; code?: string; message?: string };
  if (x.code === "ASSIST_DISABLED") return { text: "AI補助は、まだ設定されていません。手入力で申請できます。", disabled: true };
  if (x.code === "ASSIST_BUDGET") return { text: "今月のAI補助の利用枠を使い切りました。手入力で申請できます。", disabled: false };
  if (x.status === 429) return { text: "AI補助の利用が多すぎます。少し待つか、手入力で進めてください。", disabled: false };
  if (x.code === "NOT_EDITABLE") return { text: "申請したあとは、内容を直せません。", disabled: false };
  return { text: x.message || "AI補助を使えませんでした。手入力で進めてください。", disabled: false };
}

export const USAGE_SCOPES: { value: UsageScope; label: string; hint: string }[] = [
  { value: "unconfirmed", label: "未確認", hint: "ライセンス条件をまだ確認していません。確認できるまで、一括の割り当てはできません。" },
  { value: "org_shared", label: "団体内で共有", hint: "団体の対象メンバーで共有できます。一括で割り当てられます。" },
  { value: "seat_limited", label: "人数（席）に上限あり", hint: "利用可能人数までしか使えません。残りの席数を管理します。" },
  { value: "named_members", label: "特定のメンバーのみ", hint: "指定したメンバーだけが使えます。" },
  { value: "project_only", label: "特定の作品・イベントに限定", hint: "対象の作品・イベントでの利用に限られます。" },
];
export const usageScopeLabel = (v: string | undefined) => USAGE_SCOPES.find((x) => x.value === (v ?? "unconfirmed"))?.label ?? "未確認";

/** 利用形態の札の色（未確認は注意） */
export function usageScopeTone(v: string | undefined): Tone {
  switch (v ?? "unconfirmed") {
    case "unconfirmed": return "warning";
    case "org_shared": return "success";
    default: return "info";
  }
}

/** 残り席数の表示（seats が無ければ空）。0以下は注意として扱う */
export function seatsText(a: Pick<Asset, "seats" | "seatsRemaining" | "userCount">): { text: string; full: boolean } | null {
  if (!a.seats) return null;
  const left = a.seatsRemaining ?? a.seats - a.userCount;
  return { text: `${a.userCount}/${a.seats}席（残り${Math.max(0, left)}）`, full: left <= 0 };
}

/** 購入元の見た目（名前・URLから判定。視覚的に分かるように色つきの札にする）。該当しなければ購入元の文字だけ。 */
export type Brand = { key: string; label: string; color: string };
const BRANDS: { key: string; label: string; color: string; re: RegExp }[] = [
  { key: "unity", label: "Unity Asset Store", color: "#222c37", re: /unity|assetstore\.unity/i },
  { key: "booth", label: "BOOTH", color: "#fc4d50", re: /booth/i },
  { key: "adobe", label: "Adobe", color: "#eb1000", re: /adobe/i },
  { key: "clip", label: "CLIP STUDIO", color: "#3a6fd8", re: /clip\s*studio|celsys|クリップスタジオ/i },
  { key: "steam", label: "Steam", color: "#1b2838", re: /steam/i },
  { key: "epic", label: "Epic / Fab", color: "#2a2a2a", re: /epic|fab\.com|unreal/i },
  { key: "github", label: "GitHub", color: "#24292f", re: /github/i },
  { key: "google", label: "Google", color: "#4285f4", re: /google/i },
  { key: "amazon", label: "Amazon", color: "#ff9900", re: /amazon/i },
];
export function vendorBrand(vendor: string, url = ""): Brand | null {
  const hay = `${vendor} ${url}`;
  const b = BRANDS.find((x) => x.re.test(hay));
  if (b) return { key: b.key, label: b.label, color: b.color };
  return vendor.trim() ? { key: "other", label: vendor.trim(), color: "#6b7280" } : null;
}

/** 一覧の絞り込み（検索語・種類・利用形態・期限） */
export type AssetFilter = { q: string; kind: "" | AssetKind; scope: "" | UsageScope; expiring: boolean };
export const EMPTY_ASSET_FILTER: AssetFilter = { q: "", kind: "", scope: "", expiring: false };
export function filterAssets(items: Asset[], f: AssetFilter, now: Date = new Date()): Asset[] {
  const q = f.q.trim().toLowerCase();
  return items.filter((a) => {
    if (f.kind && a.kind !== f.kind) return false;
    if (f.scope && (a.usageScope ?? "unconfirmed") !== f.scope) return false;
    if (f.expiring) { const e = expiryState(a.expiresOn, now); if (e.key !== "soon" && e.key !== "expired") return false; }
    if (!q) return true;
    return [a.name, a.vendor, a.purchaser, a.note, ...(a.projects ?? []), ...(a.members ?? []).map((m) => m.displayName)].some((t) => (t ?? "").toLowerCase().includes(q));
  });
}
