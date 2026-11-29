// 会計の運用（整合性の確認・予算振替の上限の設定・商品画像）の型と純粋関数（HTTPに依存しない。単体テストの対象）。
// 契約は docs/API.md「6. 会計」。認可はGo APIが決める（画面の出し分けは案内）。
import type { Tone } from "./expense-view";

// ---- 整合性の確認（読み取りだけ。自動では直さない） ----
export type IntegrityIssue = { id: number; kind: string; refId: string; detail: string; firstSeen: string };
export type IntegrityStatus = { issues: IntegrityIssue[] | null; lastRunAt: string | null; receiptsChecked: number; driveChecked: number; driveConfigured: boolean };


/** 種類ごとの日本語・対処の案内。refId が申請のIDのもの（link=true）は、リンクを出す */
export const INTEGRITY_KINDS: Record<string, { label: string; help: string; tone: Tone; link: boolean }> = {
  receipt_missing_in_drive: { label: "領収書のファイルがDriveに見つかりません", help: "Googleドライブのゴミ箱に入っていないか確認してください。見つからなければ、申請者に領収書の再提出を依頼してください。", tone: "danger", link: true },
  verified_without_receipt: { label: "確認済みなのに有効な領収書がありません", help: "領収書（電子データ・紙の受領）の記録を確認してください。必要なら申請者に再提出を依頼し、確認し直してください。", tone: "danger", link: true },
  sync_stuck: { label: "台帳の同期が止まっています", help: "「台帳の同期」の画面で、止まっている原因を確認し、シートを直してから再試行してください。", tone: "warning", link: true },
  sheet_manual_edit: { label: "台帳の行が手で変更されています", help: "スプレッドシートの該当行が、nu_appが最後に反映した内容と違います。nu_appの内容を正とするなら、シートの行を元に戻してください（次の更新で上書きはされず、競合として止まります）。シート側を正とする場合は、nu_appの申請を同じ内容に直してください。", tone: "warning", link: true },
  sheet_row_missing: { label: "台帳に行が見つかりません", help: "以前に書いた行が、シートから削除された（または申請IDが書き換えられた）可能性があります。シートを確認し、元に戻してください。", tone: "warning", link: true },
  sheet_row_duplicate: { label: "台帳に同じ申請IDの行が複数あります", help: "行がコピーされた可能性があります。重複した行を削除してください（集計が二重になります）。", tone: "warning", link: true },
  receipt_pending_long: { label: "領収書が未提出のまま長くなっています", help: "申請者に領収書の提出（または紙で提出する旨の申告）を促してください。", tone: "warning", link: true },
};
export const integrityKind = (k: string) => INTEGRITY_KINDS[k] ?? { label: "確認が必要な項目", help: "内容（詳細）を確認してください。", tone: "neutral" as Tone, link: false };
/** 台帳の同期の問題は、申請ではなく同期の画面へ案内する */
export const integrityLink = (i: { kind: string; refId: string }): { href: string; label: string } | null => {
  if (!integrityKind(i.kind).link || !i.refId) return null;
  return i.kind === "sync_stuck" ? { href: "/expense/admin/sync", label: "台帳の同期を開く" } : { href: `/expense/requests/${encodeURIComponent(i.refId)}`, label: "申請を開く" };
};
export const integrityResultText = (n: number) => (n === 0 ? "問題は見つかりませんでした。" : `${n}件の問題があります。`);

// ---- 予算振替の上限の設定 ----
export type TransferBasis = "initial_outflow" | "current_outflow" | "per_transfer";
export const TRANSFER_BASES: { value: TransferBasis; label: string; text: (pct: number) => string }[] = [
  { value: "initial_outflow", label: "渡した合計 ÷ 当初予算（既定）", text: (p) => `振替元が年度内に渡した合計が、当初予算の${p}％以内` },
  { value: "current_outflow", label: "渡した合計 ÷ 現在の予算枠", text: (p) => `渡した合計が、現在の予算枠（振替後）の${p}％以内` },
  { value: "per_transfer", label: "1回の振替 ÷ 当初予算", text: (p) => `1回の振替が、当初予算の${p}％以内（累計は見ない）` },
];
export const basisText = (basis: string | undefined, pct: number) => (TRANSFER_BASES.find((b) => b.value === basis) ?? TRANSFER_BASES[0]).text(pct);
/** 入力の検査（APIも検査する）。問題がなければ null */
export function transferPolicyProblem(pct: string): string | null {
  if (!/^\d+$/.test(pct.trim())) return "上限は0〜100の整数（％）で入力してください。";
  const n = Number(pct);
  return n < 0 || n > 100 ? "上限は0〜100％の範囲で入力してください。" : null;
}

// ---- 商品画像 ----
export type ImageInput = { sourceUrl: string; pageUrl?: string; note?: string };
/** 画像の保存の失敗の文言（422/502/429/503）。分からなければ null（APIのメッセージを使う） */
export function imageErrorText(e: unknown): string | null {
  const x = (e ?? {}) as { status?: number; code?: string };
  if (x.status === 429) return "画像の取得が多すぎます。少し待ってからもう一度お試しください。";
  if (x.status === 503) return "画像の保存先が設定されていないため、保存できません。管理者に伝えてください。";
  if (x.status === 502) return "画像を取得できませんでした。画像のURLが正しいか確認してください。";
  if (x.code === "FORBIDDEN_URL" || x.code === "BAD_URL") return "このURLの画像は取得できません。公開されている画像のURL（http/https）を入れてください。";
  if (x.status === 422) return "画像として読み込めませんでした。JPEG・PNG・WebP・GIFの画像のURLを入れてください。";
  return null;
}
export const httpUrlProblem = (u: string): string | null => (/^https?:\/\/[^\s@/]+/i.test(u.trim()) ? null : "画像のURLは http:// または https:// で始まる形式で入力してください。");
