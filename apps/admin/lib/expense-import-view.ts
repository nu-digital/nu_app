// 取り込み・購入者の紐付け・未精算の型と純粋関数（HTTPに依存しない。単体テストの対象）。
// 契約は services/api/internal/api/expense_import.go（docs/design/phase3-accounting.md §27）。認可はGo APIが決める。

export type ImportKind = "ledger" | "enrichment" | "item_images";
export type ImportMode = "dry_run" | "auto";
export type ImportStatus = "running" | "done" | "held" | "failed";

/** 報告（report）はジョブの種類ごとに形が違い、足りない項目もあり得る。画面は存在する項目だけを使う */
export type ImportReport = Record<string, unknown>;
export type ImportJob = { id: string; kind: ImportKind | string; mode: string; status: ImportStatus | string; report: ImportReport | null; startedAt: string; finishedAt: string | null };

export const MAX_CSV_BYTES = 3 * 1024 * 1024;
export const DEFAULT_YEAR = "2026年度";
export const DEFAULT_EXPECT_YEN = "436516";

export const KIND_LABEL: Record<string, string> = { ledger: "台帳の取り込み", enrichment: "商品情報の補完", item_images: "商品画像の補完" };
export const MODE_LABEL: Record<string, string> = { dry_run: "確認だけ", auto: "自動", apply: "反映" };
export const kindLabel = (k: string) => KIND_LABEL[k] ?? k;
export const modeLabel = (m: string) => MODE_LABEL[m] ?? m;

export const STATUS_VIEW: Record<string, { label: string; tone: "info" | "success" | "warning" | "danger" | "neutral"; icon: string }> = {
  running: { label: "実行中", tone: "info", icon: "…" },
  done: { label: "完了", tone: "success", icon: "✓" },
  held: { label: "保留（反映していません）", tone: "warning", icon: "!" },
  failed: { label: "失敗", tone: "danger", icon: "✕" },
};
export const statusView = (s: string) => STATUS_VIEW[s] ?? { label: s, tone: "neutral" as const, icon: "・" };

/** ポーリングを続けるか（終わった状態では止める） */
export const isFinished = (s: string) => s === "done" || s === "held" || s === "failed";

/** 実行の入力の検査。問題がなければ null */
export function ledgerInputProblem(csv: string, year: string, expect: string): string | null {
  if (!csv.trim()) return "台帳のCSVファイルを選んでください。";
  if (!year.trim()) return "年度名を入力してください。";
  if (expect.trim() !== "" && !/^\d+$/.test(expect.trim())) return "期待する購入済額は、円の整数で入力してください（空欄なら照合しません）。";
  return null;
}
export const fileProblem = (size: number): string | null => (size > MAX_CSV_BYTES ? "ファイルが大きすぎます（3MiBまで）。" : null);

export function importBody(i: { csv: string; year: string; skipBlankStatus: boolean; expect: string; mode: ImportMode }) {
  const e = i.expect.trim();
  return { kind: "ledger" as const, mode: i.mode, csv: i.csv, year: i.year.trim(), skipBlankStatus: i.skipBlankStatus, ...(e === "" ? {} : { expectPurchasedYen: Number(e) }) };
}

export const num = (r: ImportReport | null | undefined, k: string): number | null => {
  const v = r?.[k];
  return typeof v === "number" && Number.isFinite(v) ? v : null;
};
export const strList = (r: ImportReport | null | undefined, k: string): string[] => {
  const v = r?.[k];
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
};
export const text = (r: ImportReport | null | undefined, k: string): string => {
  const v = r?.[k];
  return typeof v === "string" ? v : "";
};
export const countMap = (r: ImportReport | null | undefined, k: string): [string, number][] => {
  const v = r?.[k];
  if (!v || typeof v !== "object" || Array.isArray(v)) return [];
  return Object.entries(v as Record<string, unknown>).filter((e): e is [string, number] => typeof e[1] === "number").sort((a, b) => b[1] - a[1]);
};
/** 空行（購入状況が空）として除いた行番号 */
export function blankLines(r: ImportReport | null | undefined): number[] {
  const v = r?.blankStatusLines;
  return Array.isArray(v) ? v.filter((x): x is number => typeof x === "number") : [];
}

/** 状態の説明。held は「反映していません」を必ず含める */
export function statusNote(j: Pick<ImportJob, "status" | "mode" | "report">): string {
  const applied = j.report?.applied === true;
  switch (j.status) {
    case "running": return "実行しています。このページを開いたままお待ちください。";
    case "held": return "重大な問題が見つかったため、反映していません。下の問題を直してから、もう一度実行してください。";
    case "failed": return text(j.report, "error") || "失敗しました。";
    case "done":
      if (applied) return "反映しました。";
      if (j.mode === "dry_run") return "確認だけを行いました。何も書き込んでいません。";
      // 画像の補完の報告には applied が無い（保存した件数で示す）
      return j.report && "applied" in j.report ? "完了しました（反映はしていません）。" : "完了しました。";
    default: return "";
  }
}

/** 実行開始の失敗の文言。それ以外は null（APIの文言を使う） */
export function startErrorText(e: { status?: number; code?: string }): string | null {
  if (e.status === 409 && e.code === "BUSY") return "別の取り込みを実行中です。終わってからもう一度お試しください。";
  if (e.status === 409 && e.code === "DRY_RUN_REQUIRED") return "先に「確認だけ」を実行して、問題がないことを確かめてください。";
  if (e.status === 503) return "画像の保存先が設定されていません。運用担当に連絡してください。";
  return null;
}

// ---- 購入者の紐付け ----
export type MemberOpt = { id: string; loginId: string; displayName: string; status: string };
export type LegacyBuyer = { name: string; linked: boolean; linkedUserId: string; count: number; purchasedYen: number; unsettledYen: number; candidates: MemberOpt[] | null };
export type LegacyBuyers = { buyers: LegacyBuyer[] | null; members: MemberOpt[] | null };

export const memberLabel = (m: Pick<MemberOpt, "loginId" | "displayName" | "status">) => `${m.displayName || m.loginId}（${m.loginId}）${m.status === "active" ? "" : "・停止中"}`;

/** 紐付けの対象（未紐付け→紐付け済みの順。それぞれ未精算の多い順） */
export function sortBuyers(b: LegacyBuyer[]): LegacyBuyer[] {
  return [...b].sort((x, y) => Number(x.linked) - Number(y.linked) || y.unsettledYen - x.unsettledYen || x.name.localeCompare(y.name, "ja"));
}

// ---- 未精算の購入者別 ----
export type UnsettledRow = { userId: string; displayName: string; userStatus: string; legacyName: string; count: number; unsettledYen: number };
export type Unsettled = { items: UnsettledRow[] | null; totalUnsettledYen: number };

/** 購入者の区分: 停止中（卒業・退団）／未紐付け／利用中 */
export function unsettledKind(r: Pick<UnsettledRow, "userId" | "userStatus">): { key: "disabled" | "unlinked" | "active"; label: string; tone: "warning" | "info" | "neutral"; icon: string; help: string } {
  if (!r.userId) return { key: "unlinked", label: "未紐付け", tone: "info", icon: "?", help: "台帳の購入者名のままです。アカウントができたら「購入者の紐付け」で紐付けてください。" };
  if (r.userStatus === "disabled") return { key: "disabled", label: "停止中のアカウント", tone: "warning", icon: "!", help: "卒業・退団などでアカウントが停止しています。精算の漏れがないよう、本人に連絡してください。" };
  return { key: "active", label: "利用中", tone: "neutral", icon: "・", help: "" };
}
export const unsettledName = (r: Pick<UnsettledRow, "displayName" | "legacyName">) => r.displayName || r.legacyName || "（名前なし）";
