// 開発用モック: 会計の整合性の確認・予算振替の上限の設定・商品画像（docs/API.md「6. 会計」の契約に合わせた簡易版）。
// 契約は services/api/internal/api/expense_integrity.go・expense_budget.go（setTransferPolicy）・expense_image.go。本物の認可の検査には使わない。
// 画像は実APIと同じく「サーバーが取得して保存したコピー」を /media/{id} で返す想定（モックのIDは mock-img-N。/media/ はSVGの見本を返す）。
import type { MockResponse } from "./handler.ts";
import { ROLE_USERS, type Role } from "./fixtures.ts";

export type TransferPolicy = { pct: number; basis: "initial_outflow" | "current_outflow" | "per_transfer" };
type Issue = { id: number; kind: string; refId: string; detail: string; firstSeen: string };
type ReqLike = { id: string; status: string; requesterId: string; seq?: number } & Record<string, unknown>;
type Hooks = {
  now: string;
  find: (id: string) => ReqLike | undefined;
  view: (r: ReqLike, role: Role) => unknown;
  push: (id: string, actor: string, action: string, from: string, to: string, note?: string) => void;
  nameOf: (id: string) => string;
};

/**
 * デジタルアセットの画像・補完の状態（モックだけの拡張）。
 * 注意: 実APIの `GET /assets` は、現時点では image* と enrichmentStatus を返さない（services/api の assetView に無い）。
 * 画面は「返ってきたときだけ」表示する。モックは、その表示を確かめるために一部のアセットに付ける。
 */
export const ENRICHED_ASSETS: Record<string, { imageMediaId: string; imageSourceUrl: string; imageNote: string; enrichmentStatus: string }> = {
  "as-1": { imageMediaId: "mock-img-as-1", imageSourceUrl: "https://example.com/video-editor", imageNote: "公式ページの製品画像。引用として掲載（架空）", enrichmentStatus: "identified" },
  "as-2": { imageMediaId: "", imageSourceUrl: "", imageNote: "", enrichmentStatus: "provisional" },
  "as-3": { imageMediaId: "", imageSourceUrl: "", imageNote: "", enrichmentStatus: "" },
};

const err = (status: number, code: string, message: string): MockResponse => ({ status, json: { error: { code, message } } });

export function createExtrasMock(h: Hooks) {
  const policy: TransferPolicy = { pct: 30, basis: "initial_outflow" };
  const images = new Map<string, { mediaId: string; source: string; note: string }>();
  let imgSeq = 0;

  let lastRunAt: string | null = h.now;
  const issues: Issue[] = [
    { id: 1, kind: "receipt_missing_in_drive", refId: "ex-5", detail: "EX-0005 の領収書「2026-11-24_receipt.pdf」がDriveに見つかりません（ゴミ箱を含む）", firstSeen: h.now },
    { id: 2, kind: "verified_without_receipt", refId: "ex-10", detail: "EX-0010 は確認済みですが、有効な領収書も紙の受領の記録もありません", firstSeen: h.now },
    { id: 3, kind: "sync_stuck", refId: "ex-6", detail: "EX-0006 の台帳への同期が止まっています（競合）", firstSeen: h.now },
    { id: 4, kind: "receipt_pending_long", refId: "ex-4", detail: "EX-0004 は購入報告から18日、領収書が未提出です", firstSeen: h.now },
  ];
  const integrity = () => ({ issues: [...issues], lastRunAt, receiptsChecked: 3, driveChecked: 3, driveConfigured: true });

  /** 申請の view に足す商品画像の項目（無ければ空文字） */
  const imageFields = (id: string) => {
    const i = images.get(id);
    return { imageMediaId: i?.mediaId ?? "", imageSourceUrl: i?.source ?? "", imageNote: i?.note ?? "" };
  };

  /** 該当しなければ null */
  function handle(method: string, p: string, b: Record<string, unknown>, role: Role): MockResponse | null {
    const isAdmin = role === "admin" || role === "owner";
    const forbidden = () => err(403, "FORBIDDEN", "この操作を行う権限がありません。");
    const me = ROLE_USERS[role];
    let m: RegExpMatchArray | null;

    if (p === "/expense/integrity" && method === "GET") return isAdmin ? { status: 200, json: integrity() } : forbidden();
    if (p === "/expense/integrity/run" && method === "POST") {
      if (!isAdmin) return forbidden();
      // 読み取りだけ。解消した問題は閉じる（モックでは、領収書の提出が済んだ想定で receipt_pending_long が1回目に閉じる）
      const i = issues.findIndex((x) => x.kind === "receipt_pending_long");
      if (i >= 0) issues.splice(i, 1);
      lastRunAt = new Date().toISOString();
      return { status: 200, json: integrity() };
    }

    if ((m = p.match(/^\/expense\/years\/([^/]+)\/transfer-policy$/)) && method === "PATCH") {
      if (!isAdmin) return forbidden();
      if (m[1] !== "fy-2026") return err(404, "NOT_FOUND", "見つかりません");
      const pct = b.pct, basis = b.basis;
      if (!Number.isInteger(pct) || Number(pct) < 0 || Number(pct) > 100 || !["initial_outflow", "current_outflow", "per_transfer"].includes(String(basis))) {
        return err(422, "VALIDATION", "上限（0〜100%）と基準（initial_outflow・current_outflow・per_transfer）を指定してください");
      }
      policy.pct = Number(pct);
      policy.basis = basis as TransferPolicy["basis"];
      return { status: 200, json: { transferLimitPct: policy.pct, transferLimitBasis: policy.basis } };
    }

    if ((m = p.match(/^\/expense\/requests\/([^/]+)\/image$/)) && (method === "PUT" || method === "DELETE")) {
      const r = h.find(m[1]);
      if (!r || (r.requesterId !== me.id && !isAdmin)) return err(404, "NOT_FOUND", "見つかりません");
      if (method === "DELETE") {
        images.delete(r.id);
        return { status: 200, json: h.view(r, role) };
      }
      const src = String(b.sourceUrl ?? "");
      if (!/^https?:\/\/[^@/\s]+/i.test(src)) return err(422, "VALIDATION", "出典のURLが正しくありません");
      if (String(b.note ?? "").length > 500) return err(422, "VALIDATION", "メモは500文字までです");
      if (src.includes("nomedia")) return err(503, "MEDIA_DISABLED", "画像の保存先が設定されていません");
      if (src.includes("limit")) return err(429, "RATE_LIMITED", "画像の取得が多すぎます");
      if (src.includes("internal")) return err(422, "FORBIDDEN_URL", "このURLには接続できません");
      if (src.includes("unreadable")) return err(502, "FETCH_FAILED", "取得できませんでした");
      if (src.includes("notimage")) return err(422, "VALIDATION", "画像として読み込めませんでした（JPEG・PNG・WebP・GIFのみ）");
      if (r.status === "cancelled") return err(409, "INVALID_STATE", "取り消した申請には保存できません");
      images.set(r.id, { mediaId: `mock-img-${++imgSeq}`, source: String(b.pageUrl || src), note: String(b.note ?? "") });
      h.push(r.id, me.id, "update", r.status, r.status, `商品画像を保存（出典: ${String(b.pageUrl || src).slice(0, 200)}）`);
      return { status: 200, json: h.view(r, role) };
    }
    return null;
  }

  return { handle, policy, imageFields };
}
