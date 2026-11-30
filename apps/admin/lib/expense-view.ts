// 会計の画面で使う型と純粋関数（HTTP・Reactに依存しない。単体テストの対象）。
export type ExpenseStatus = "draft" | "submitted" | "returned" | "approved" | "purchased" | "receipt_submitted" | "receipt_verified" | "settled" | "rejected" | "cancelled";
export type Kind = "purchase" | "transport" | "other";
export type PurposeKind = "work" | "event" | "learning" | "operation" | "other";

export type ExpenseRequest = {
  id: string; number: string; fiscalYearId: string; kind: Kind; status: ExpenseStatus; requesterId: string; requesterName?: string;
  categoryId: string; purposeKind: PurposeKind; projectId: string; title: string; vendor: string; url: string;
  quantity: number; unitPriceYen: number; shippingYen: number; discountYen: number; plannedTotalYen: number; actualTotalYen: number | null;
  reason: string; receiptConfirmed: boolean; reapprovalNeeded: boolean; purchasedOn: string | null; paperReceipt?: PaperReceipt;
  submittedAt: string | null; decidedAt: string | null; settledAt: string | null; version: number; createdAt: string; nextAction: string;
  /** 商品画像（サーバーに保存したコピー。出典・利用条件の扱いつき）。無いときは空文字 */
  imageMediaId?: string; imageSourceUrl?: string; imageNote?: string;
};
/** 紙の領収書: ""＝電子データ（または未申告）／promised＝紙で提出予定／received＝管理者が原本を受領 */
export type PaperReceipt = "" | "promised" | "received";
export type HistoryEntry = { at: string; actorName: string; action: string; fromStatus: string; toStatus: string; diff: unknown; note: string };

/** 領収書（API: GET /expense/requests/{id}/receipts）。差し替え前は superseded で残る。 */
export type Receipt = { id: string; seq: number; originalName: string; mime: string; sizeBytes: number; status: "submitted" | "verified" | "rejected" | "superseded"; uploadedAt: string; decidedAt: string | null; note: string };
export type RequestDetail = { request: ExpenseRequest; history: HistoryEntry[]; buyer?: PersonRefLite | null; manager?: PersonRefLite | null };
/** 購入者・管理担当者の表示用（assets-view の PersonRef と同じ形） */
export type PersonRefLite = { userId: string; displayName: string; avatarMediaId: string; linked: boolean };

export type Rule = { id: string; name: string; description: string; kind: "confirm" | "ai_hint" | "info"; keywords: string[]; active?: boolean };
export type Project = { id: string; name: string; kind: "work" | "event" | "other"; status: "planning" | "active" | "done"; /** 紐付いた記事・作品のID（無ければ空） */ contentId?: string };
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
  byStatus?: ByStatus; categories?: CategoryBudget[]; monthly?: MonthlyAmount[]; transfers?: BudgetTransfer[]; recent?: RecentRequest[]; transferLimitPct?: number; transferLimitBasis?: string;
};
/** 状態別の金額（二重計上なし）: 申請中・承認済み・購入済み（未精算）・精算済み */
export type ByStatus = { submittedYen: number; approvedYen: number; purchasedYen: number; settledYen: number };
export type CategoryBudget = { id: string; name: string; initialYen: number; budgetYen: number; purchasedYen: number; scheduledYen: number; unapprovedYen: number; remainingYen: number; afterScheduledYen: number; usedRate: number };
export type MonthlyAmount = { month: string; amountYen: number; count: number };
export type BudgetTransfer = { id: string; at: string; from: string; to: string; amountYen: number; reason: string; overLimitConfirmed: boolean; actor: string };
export type RecentRequest = { id: string; number: string; title: string; status: string; amountYen: number; requester: string; createdAt: string };
export type TransferInput = { fromCategoryId: string; toCategoryId: string; amountYen: number; reason: string; confirmOverLimit?: boolean };
export type SyncMode = "off" | "dry-run" | "on";
export type SyncStatus = {
  mode: SyncMode; counts: { pending: number; done: number; conflict: number; dead: number };
  stuck: { number: string; requestId: string; status: "conflict" | "dead" | "pending"; attempts: number; lastError: string; updatedAt: string }[];
  log: { at: string; number: string; mode: string; action: string; detail: string }[];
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
    change_buyer: "購入者・管理担当者を変更", link_buyer: "購入者を紐付け", unlink_buyer: "購入者の紐付けを解除",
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

// ---- 予算ダッシュボード・振替・紙の領収書・台帳の同期 ----

/** 状態別の積み上げバーの区分（順序＝申請の進み方。色と模様と文字で区別する） */
export const STATUS_SEGMENTS: { key: keyof ByStatus; label: string; note: string; cls: string }[] = [
  { key: "submittedYen", label: "申請中", note: "承認待ち。まだ予算には入りません", cls: "sw-unapproved" },
  { key: "approvedYen", label: "承認済み", note: "購入できる状態（購入予定）", cls: "sw-scheduled" },
  { key: "purchasedYen", label: "購入済み（未精算）", note: "購入を報告し、精算がまだ", cls: "sw-purchased" },
  { key: "settledYen", label: "精算済み", note: "支払いまで完了", cls: "sw-settled" },
];
export const statusTotal = (b: ByStatus) => b.submittedYen + b.approvedYen + b.purchasedYen + b.settledYen;
/** 積み上げバーの各区分の幅（%）。合計が0なら全て0。 */
export function segmentWidths(b: ByStatus): number[] {
  const t = statusTotal(b);
  return STATUS_SEGMENTS.map((s) => (t > 0 ? (b[s.key] / t) * 100 : 0));
}
/** 使用率（参考値）の表示。予算枠が0のときは「—」 */
export const usedRateText = (c: { budgetYen: number; usedRate: number }) => (c.budgetYen > 0 ? `${Math.round(c.usedRate * 100)}%` : "—");
/** 月別のバーの幅（%）。最大値を100%とする。 */
export function monthlyWidths(rows: MonthlyAmount[]): number[] {
  const max = Math.max(0, ...rows.map((r) => r.amountYen));
  return rows.map((r) => (max > 0 ? (Math.max(0, r.amountYen) / max) * 100 : 0));
}
/** "2026-04" → "2026年4月" */
export function monthLabel(m: string): string {
  const x = /^(\d{4})-(\d{2})/.exec(m);
  return x ? `${x[1]}年${Number(x[2])}月` : m;
}

/** 振替フォームの入力の検査（APIも検査する。画面の早めの案内）。問題がなければ null。 */
export function transferProblem(i: { fromCategoryId: string; toCategoryId: string; amount: string; reason: string }): string | null {
  if (!i.fromCategoryId) return "振替元のカテゴリを選んでください。";
  if (!i.toCategoryId) return "振替先のカテゴリを選んでください。";
  if (i.fromCategoryId === i.toCategoryId) return "振替元と振替先は、別のカテゴリにしてください。";
  if (!/^\d+$/.test(i.amount.trim()) || Number(i.amount) <= 0) return "金額は1円以上の整数で入力してください。";
  if (!i.reason.trim()) return "理由を入力してください（履歴に残ります）。";
  return null;
}
/** 振替の失敗の文言。上限超過（TRANSFER_LIMIT）は確認ダイアログへ回すので、ここでは null を返す。 */
export function transferErrorText(e: unknown): string | null {
  const x = (e ?? {}) as Err;
  if (x.code === "TRANSFER_LIMIT") return null;
  if (x.code === "INSUFFICIENT_BUDGET") return x.message || "振替元の予算枠を超える金額は移せません。";
  if (x.status === 403) return "予算の振替は管理者だけができます。";
  return null;
}
export const isTransferLimit = (e: unknown) => ((e ?? {}) as Err).code === "TRANSFER_LIMIT";

/** 紙の領収書の表示 */
export const PAPER_VIEW: Record<"promised" | "received", { label: string; tone: Tone; icon: string }> = {
  promised: { label: "紙で提出予定", tone: "warning", icon: "◐" },
  received: { label: "紙の原本を受領", tone: "success", icon: "✓" },
};
export const paperView = (p: string | undefined) => (p === "promised" || p === "received" ? PAPER_VIEW[p] : null);
export const PAPER_GUIDE = "紙の領収書は管理者に直接お渡しください。";
/** 管理者の待ち行列: 購入済みで、紙の領収書を渡すと申告している申請（原本の受領待ち） */
export const waitingPaper = (items: ExpenseRequest[]) => items.filter((r) => r.status === "purchased" && r.paperReceipt === "promised");
/** 紙の申告がなく、領収書も出ていない購入済みの申請 */
export const waitingElectronic = (items: ExpenseRequest[]) => items.filter((r) => r.status === "purchased" && r.paperReceipt !== "promised");
/** 精算できる状態か（領収書の確認が済んでいること）。精算は管理者の操作で、自分の申請は不可。 */
export const canSettle = (r: { status: string }) => r.status === "receipt_verified";
export const settleBlockedReason = (r: { status: string; paperReceipt?: string }): string => {
  if (r.status === "receipt_verified") return "";
  if (r.status === "purchased") return r.paperReceipt === "promised" ? "紙の原本をまだ受け取っていないため、精算できません。" : "領収書が未提出のため、精算できません。";
  return "領収書の確認が済むと、精算できます。";
};

/** 台帳の同期 */
export const SYNC_MODE: Record<SyncMode, { label: string; note: string; tone: Tone }> = {
  off: { label: "無効", note: "同期は無効です。台帳（Google Sheets）には何も書き込みません。", tone: "neutral" },
  "dry-run": { label: "試験運転", note: "試験運転です。書き込まず、書き込む内容だけを履歴に残します。", tone: "info" },
  on: { label: "有効", note: "承認以降の申請を台帳に反映しています。", tone: "success" },
};
export const syncModeView = (m: string) => SYNC_MODE[m as SyncMode] ?? { label: "確認中", note: "", tone: "neutral" as Tone };
export const SYNC_STUCK: Record<string, { label: string; tone: Tone; help: string; retry: boolean }> = {
  conflict: { label: "競合", tone: "warning", help: "台帳が手で編集されたため、反映を止めました。シート側を直すか元に戻してから再試行してください。", retry: true },
  dead: { label: "失敗", tone: "danger", help: "何度か試しましたが反映できませんでした。理由を確認し、原因を直してから再試行してください。", retry: true },
  pending: { label: "再試行待ち", tone: "info", help: "反映に失敗し、自動で再試行を待っています。", retry: false },
};
export const syncStuckView = (s: string) => SYNC_STUCK[s] ?? SYNC_STUCK.pending;
export const SYNC_ACTIONS: Record<string, string> = { upsert: "反映", update: "更新", insert: "追加", skip: "変更なし", conflict: "競合で停止", error: "失敗", dry_run: "試験運転", retry: "再試行" };
export const syncActionLabel = (a: string) => SYNC_ACTIONS[a] ?? a;

/** 作品・イベントの詳細（GET /expense/projects/{id}）。spending・requests は管理者と関係者だけ（canSeeSpending=false のときは無い）。 */
export type ProjectDetail = {
  id: string; name: string; kind: Project["kind"]; status: Project["status"]; note: string; contentId: string; startsOn: string | null; endsOn: string | null;
  canSeeSpending: boolean; createdBy: PersonRefLite | null;
  content?: { id: string; title: string; type: "article" | "project"; section: string; isPublished: boolean; hasUnpublishedChanges: boolean };
  members: { userId: string; displayName: string; avatarMediaId: string; role: string }[];
  assets: { id: string; name: string; vendor: string; url: string; usageScope: string; userCount: number }[];
  items: { id: string; name: string; quantity: number }[];
  spending?: { pendingOrApprovedYen: number; purchasedYen: number; settledYen: number; unsettledYen: number };
  requests?: { id: string; number: string; title: string; status: ExpenseStatus; amountYen: number; actual: boolean; buyer: PersonRefLite | null; itemId: string; itemName: string; assetId: string; assetName: string }[];
};

/** 記事・作品の下書きを同時に作るときの、URL用の名前の初期値（日付＋乱数。公開時のURLになり作成後は変えられないので、画面で直せる）。 */
export function suggestSlug(kind: "work" | "event" | "other", now: Date = new Date(), rand: () => number = Math.random): string {
  const d = `${now.getFullYear()}${String(now.getMonth() + 1).padStart(2, "0")}${String(now.getDate()).padStart(2, "0")}`;
  const r = Math.floor(rand() * 36 ** 4).toString(36).padStart(4, "0");
  return `${kind === "event" ? "event" : "work"}-${d}-${r}`;
}
