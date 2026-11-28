// 会計の画面で使う型と純粋関数（HTTP・Reactに依存しない。単体テストの対象）。
export type ExpenseStatus = "draft" | "submitted" | "returned" | "approved" | "purchased" | "receipt_submitted" | "receipt_verified" | "settled" | "rejected" | "cancelled";
export type Kind = "purchase" | "transport" | "other";
export type PurposeKind = "work" | "event" | "learning" | "operation" | "other";

export type ExpenseRequest = {
  id: string; number: string; fiscalYearId: string; kind: Kind; status: ExpenseStatus; requesterId: string; requesterName?: string;
  categoryId: string; purposeKind: PurposeKind; projectId: string; title: string; vendor: string; url: string;
  quantity: number; unitPriceYen: number; shippingYen: number; discountYen: number; plannedTotalYen: number; actualTotalYen: number | null;
  reason: string; receiptConfirmed: boolean; reapprovalNeeded: boolean; purchasedOn: string | null;
  submittedAt: string | null; decidedAt: string | null; settledAt: string | null; version: number; createdAt: string; nextAction: string;
};
export type HistoryEntry = { at: string; actorName: string; action: string; fromStatus: string; toStatus: string; diff: unknown; note: string };

/** 領収書（API: GET /expense/requests/{id}/receipts）。差し替え前は superseded で残る。 */
export type Receipt = { id: string; seq: number; originalName: string; mime: string; sizeBytes: number; status: "submitted" | "verified" | "rejected" | "superseded"; uploadedAt: string; decidedAt: string | null; note: string };
export type RequestDetail = { request: ExpenseRequest; history: HistoryEntry[] };

export type Rule = { id: string; name: string; description: string; kind: "confirm" | "ai_hint" | "info"; keywords: string[]; active?: boolean };
export type Project = { id: string; name: string; kind: "work" | "event" | "other"; status: "planning" | "active" | "done" };
export type Meta = { years: { id: string; label: string; startsOn: string; endsOn: string }[]; categories: { id: string; name: string }[]; rules: Rule[]; projects: Project[] };

export type RequestInput = {
  fiscalYearId?: string; kind: Kind; purposeKind: PurposeKind; categoryId: string; projectId: string; title: string; vendor: string; url: string;
  quantity: number; unitPriceYen: number; shippingYen: number; discountYen: number; reason: string; receiptConfirmed: boolean;
};
export type Breakdown = { id: string; name: string; budgetYen?: number; purchasedYen: number; scheduledYen: number; unapprovedYen: number; count: number };
export type Summary = {
  fiscalYear: { id: string; label: string }; budgetYen: number; purchasedYen: number; scheduledYen: number; unapprovedYen: number; remainingYen: number; afterScheduledYen: number;
  unsettledYen: number; unallocatedYen: number; receiptMissing: number; receiptPending: number; settlePending: number; consumptionRate: number;
  byCategory: Breakdown[]; byProject: Breakdown[];
};
export type ProductHint = { ruleId: string; name: string; description: string };
export type ProductInfo = {
  product: { title?: string; siteName?: string; brand?: string; imageUrl?: string; description?: string; priceYen?: number | null; priceRaw?: string; currency?: string; sku?: string; sources?: string[] };
  hints: ProductHint[] | null; finalUrl: string;
};

// ---- 表示用の定義・純粋関数 ----

export type Tone = "success" | "warning" | "danger" | "info" | "neutral";
/** 状態の表示。内部の状態名は出さず、利用者に分かる言葉にする。 */
export const STATUS_VIEW: Record<ExpenseStatus, { label: string; tone: Tone; icon: string }> = {
  draft: { label: "下書き", tone: "neutral", icon: "✎" },
  submitted: { label: "承認待ち", tone: "info", icon: "…" },
  returned: { label: "修正が必要", tone: "warning", icon: "!" },
  approved: { label: "購入できます", tone: "success", icon: "✓" },
  purchased: { label: "領収書の提出待ち", tone: "warning", icon: "◐" },
  receipt_submitted: { label: "領収書の確認待ち", tone: "info", icon: "…" },
  receipt_verified: { label: "精算待ち", tone: "info", icon: "…" },
  settled: { label: "完了", tone: "success", icon: "✓" },
  rejected: { label: "却下", tone: "danger", icon: "✕" },
  cancelled: { label: "取り消し", tone: "neutral", icon: "－" },
};
export const statusView = (s: string) => STATUS_VIEW[s as ExpenseStatus] ?? { label: "状態を確認中", tone: "neutral" as Tone, icon: "・" };

export const KINDS: { value: Kind; label: string }[] = [{ value: "purchase", label: "購入" }, { value: "transport", label: "交通費" }, { value: "other", label: "その他" }];
export const PURPOSES: { value: PurposeKind; label: string; hint: string }[] = [
  { value: "work", label: "作品制作", hint: "作っている作品に使う" },
  { value: "event", label: "イベント・展示", hint: "イベントや展示に使う" },
  { value: "learning", label: "技術習得・学習", hint: "技術書・学習に必要なもの" },
  { value: "operation", label: "団体運営", hint: "団体の運営に必要な経費" },
  { value: "other", label: "その他", hint: "上のどれにも当てはまらない" },
];
export const kindLabel = (v: string) => KINDS.find((k) => k.value === v)?.label ?? v;
export const purposeLabel = (v: string) => PURPOSES.find((k) => k.value === v)?.label ?? v;
/** 作品・イベントの選択が必須の目的（API: 作品制作・イベントは紐付けが必須） */
export const needsProject = (p: PurposeKind) => p === "work" || p === "event";
export const PROJECT_KINDS: { value: Project["kind"]; label: string }[] = [{ value: "work", label: "作品" }, { value: "event", label: "イベント" }, { value: "other", label: "その他" }];
export const PROJECT_STATUSES: { value: Project["status"]; label: string }[] = [{ value: "planning", label: "準備中" }, { value: "active", label: "進行中" }, { value: "done", label: "終了" }];
export const projectKindLabel = (v: string) => PROJECT_KINDS.find((k) => k.value === v)?.label ?? v;
export const projectStatusLabel = (v: string) => PROJECT_STATUSES.find((k) => k.value === v)?.label ?? v;

export const yen = (n: number) => `${n < 0 ? "−" : ""}${Math.abs(Math.trunc(n)).toLocaleString("ja-JP")}円`;

/** 画面に出す合計の目安（数量×単価＋送料−割引）。保存される値はサーバーが計算する。 */
export function previewTotal(quantity: number, unitPriceYen: number, shippingYen: number, discountYen: number): number {
  return quantity * unitPriceYen + shippingYen - discountYen;
}

/** 申請者が内容を直せる状態（下書き・差し戻し） */
export const isEditable = (s: ExpenseStatus) => s === "draft" || s === "returned";
/** 申請者が取り消せる状態 */
export const canCancelByRequester = (s: ExpenseStatus) => s === "draft" || s === "submitted" || s === "returned" || s === "approved";

/** 購入日（YYYY-MM-DD）から今日までの日数（領収書未提出の経過日数）。日付が読めなければ null。 */
export function daysSince(date: string | null | undefined, now: Date = new Date()): number | null {
  if (!date) return null;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(date);
  if (!m) return null;
  const a = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  const b = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
  return Math.max(0, Math.round((b - a) / 86400000));
}

/** 管理者の待ち行列の分類（申請の状態から） */
export type QueueKey = "submitted" | "receipt_submitted" | "receipt_verified" | "purchased";
export function groupQueue(items: ExpenseRequest[]): Record<QueueKey, ExpenseRequest[]> {
  const g: Record<QueueKey, ExpenseRequest[]> = { submitted: [], receipt_submitted: [], receipt_verified: [], purchased: [] };
  for (const r of items) if (r.status in g) g[r.status as QueueKey].push(r);
  g.purchased.sort((a, b) => (a.purchasedOn ?? "").localeCompare(b.purchasedOn ?? ""));
  return g;
}

/** 規則の注意喚起キーワードに、件名・購入理由が当たるか（画面の目安。止めない。判定は管理者） */
export function matchHints(rules: Rule[], text: string): Rule[] {
  const t = text.toLowerCase();
  return rules.filter((r) => r.kind === "ai_hint" && r.keywords.some((k) => k && t.includes(k.toLowerCase())));
}

/** 商品情報の注意喚起（hints）を表示用の文字列にそろえる */
export function hintTexts(h: ProductInfo["hints"] | undefined): string[] {
  return (h ?? []).map((x) => [x.name, x.description].filter(Boolean).join("：")).filter(Boolean);
}

/** 履歴の操作名（API の history.action の値）。transition は遷移先の状態から決める。 */
export function historyLabel(h: { action: string; toStatus: string }): string {
  const A: Record<string, string> = {
    create: "下書きを作成", update: "内容を修正", legacy_import: "既存の台帳から取り込み", receipt_submitted: "領収書を提出", receipt_replaced: "領収書を差し替え",
    receipt_verified: "領収書を確認", receipt_rejected: "領収書を差し戻し",
  };
  if (h.action !== "transition") return A[h.action] ?? "更新";
  const T: Record<string, string> = { submitted: "申請", approved: "承認", returned: "差し戻し", rejected: "却下", purchased: "購入を報告", settled: "精算", cancelled: "取り消し" };
  return T[h.toStatus] ?? "状態を更新";
}

export const RECEIPT_STATUS: Record<Receipt["status"], { label: string; tone: Tone }> = {
  submitted: { label: "確認待ち", tone: "info" }, verified: { label: "確認済み", tone: "success" }, rejected: { label: "差し戻し", tone: "warning" }, superseded: { label: "差し替え前", tone: "neutral" },
};
export const RECEIPT_MAX_BYTES = 10 * 1024 * 1024;
export const RECEIPT_TYPES = ["application/pdf", "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif"];
export const receiptProblem = (f: { name: string; size: number; type: string }): string | null => {
  if (f.size > RECEIPT_MAX_BYTES) return "ファイルが大きすぎます（10MiBまで）。";
  const okType = RECEIPT_TYPES.includes(f.type) || /\.(pdf|jpe?g|png|webp|heic|heif)$/i.test(f.name);
  return okType ? null : "PDF・JPEG・PNG・WebP・HEICのファイルを選んでください。";
};

type Err = { status?: number; code?: string; message?: string };
/** 領収書の提出の失敗を、利用者向けの文言にする。当てはまらなければ null（呼び出し側がAPIの文言を使う）。 */
export function receiptErrorText(e: unknown): string | null {
  const x = (e ?? {}) as Err;
  if (x.status === 503 && x.code === "GOOGLE_NOT_CONFIGURED") return "領収書の保存先がまだ設定されていません。管理者に連絡してください。";
  if (x.status === 502) return "保存されていません。もう一度お試しください。";
  if (x.code === "DUPLICATE") return "同じ内容の領収書が、すでに提出されています。";
  if (x.code === "INVALID_STATE") return "購入報告の後に領収書を提出できます。";
  return null;
}
/** 商品情報の読み取りの失敗の文言（いずれも手入力を促す） */
export function productErrorText(e: unknown): string {
  const x = (e ?? {}) as Err;
  if (x.status === 429) return "読み取りが多すぎます。少し待つか、手で入力してください。";
  if (x.status === 422) return "このURLは読み取れません。件名・購入先・単価を手で入力してください。";
  return "読み取れませんでした。お手数ですが、件名・購入先・単価を手で入力してください。";
}
