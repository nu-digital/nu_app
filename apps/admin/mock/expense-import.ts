// 開発用モック: 台帳の取り込み・商品情報/画像の補完のジョブ・購入者の紐付け・未精算の購入者別。
// 契約は services/api/internal/api/expense_import.go（docs/design/phase3-accounting.md §27）。本物の認可・取り込みの検査には使わない。
// ジョブは「GETを2回するまで running」を模す。CSVに BAD を含むと台帳は保留（held）、画像補完の auto は1回上限（25件）で止まった報告を返す。
import type { MockResponse } from "./handler.ts";
import { ROLE_USERS, type Role } from "./fixtures.ts";

type Job = { id: string; kind: string; mode: string; status: string; report: Record<string, unknown>; startedAt: string; finishedAt: string | null; polls: number; final: { status: string; report: Record<string, unknown> } };
type Buyer = { name: string; count: number; purchasedYen: number; unsettledYen: number; userId: string };
type Member = { id: string; loginId: string; displayName: string; status: string };

const err = (status: number, code: string, message: string): MockResponse => ({ status, json: { error: { code, message } } });

const MEMBERS: Member[] = [
  ...Object.values(ROLE_USERS).map((u) => ({ id: u.id, loginId: u.loginId, displayName: u.displayName, status: "active" })),
  { id: "u-disabled", loginId: "disabled", displayName: "停止 五子", status: "disabled" },
];

export function createImportMock(now: string) {
  const jobs: Job[] = [];
  let seq = 0;
  const buyers: Buyer[] = [
    { name: "例示 三郎", count: 4, purchasedYen: 38400, unsettledYen: 12000, userId: "" },
    { name: "仮名 次", count: 2, purchasedYen: 9800, unsettledYen: 9800, userId: "" },
    { name: "停止 五子", count: 3, purchasedYen: 15000, unsettledYen: 6000, userId: "u-disabled" },
    { name: "不明 六郎", count: 1, purchasedYen: 3000, unsettledYen: 3000, userId: "" },
  ];

  const toView = (j: Job, done: boolean) => ({ id: j.id, kind: j.kind, mode: j.mode, status: done ? j.final.status : "running", report: done ? j.final.report : {}, startedAt: j.startedAt, finishedAt: done ? j.finishedAt : null });

  function finalOf(kind: string, mode: string, b: Record<string, unknown>): { status: string; report: Record<string, unknown> } {
    const apply = mode === "auto";
    if (kind === "ledger") {
      const bad = String(b.csv ?? "").includes("BAD");
      const base = { candidates: 120, created: apply && !bad ? 118 : 0, skipped: 2, purchasedYen: 436516, scheduledYen: 52000, unsettledYen: 30800, byStatus: { settled: 90, purchased: 20, approved: 10 }, flagCounts: { 要確認の価格: 3, URLなし: 12 }, unlinkedBuyers: 3, blankStatusLines: [14, 15, 77] };
      if (bad) return { status: "held", report: { ...base, applied: false, problems: 2, problemList: ["12行目: 金額が数値ではありません（架空）", "購入済額の合計が期待する額と一致しません（期待 436,516円 / 実際 431,516円）"] } };
      return { status: "done", report: { ...base, applied: apply, problems: 0, problemList: [] } };
    }
    if (kind === "enrichment") {
      return { status: "done", report: { applied: apply, problems: 0, problemList: [], notes: ["暫定の情報は「補完: 暫定」と表示します。"], entries: 42, skipped: 0, noMatch: 1, requestsUpdated: apply ? 30 : 0, inventoryCreated: apply ? 8 : 0, inventoryAdded: apply ? 12 : 0, assetsCreated: apply ? 5 : 0, imagesStored: apply ? 35 : 0, imagesFailed: apply ? 2 : 0 } };
    }
    if (mode !== "auto") return { status: "done", report: { itemsWithoutImage: 31, assetsWithoutImage: 6, perRun: 25, aiCalls: 0, targets: ["見本のスピーカー", "架空のオーディオIF", "例示の三脚"], notes: ["確認だけです。AIは使っていません。"] } };
    return { status: "done", report: { itemsWithoutImage: 31, assetsWithoutImage: 6, perRun: 25, stored: 20, notFound: 3, failed: 2, aiCalls: 25, stopped: "1回の上限に達しました（続きは次回）", notes: ["見つからなかったものは次回も探します。"] } };
  }

  function handle(method: string, p: string, b: Record<string, unknown>, role: Role): MockResponse | null {
    if (!p.startsWith("/expense/imports") && !p.startsWith("/expense/legacy-buyers") && p !== "/expense/unsettled") return null;
    if (role !== "admin" && role !== "owner") return err(403, "FORBIDDEN", "この操作を行う権限がありません。");
    let m: RegExpMatchArray | null;

    if (p === "/expense/imports" && method === "POST") {
      const kind = String(b.kind), mode = String(b.mode);
      if (!["ledger", "enrichment", "item_images"].includes(kind) || !["dry_run", "apply", "auto"].includes(mode)) return err(422, "VALIDATION", "種類と方式を指定してください");
      if (kind === "ledger" && !String(b.csv ?? "").trim()) return err(422, "VALIDATION", "支出管理シートのCSVが必要です");
      if (mode === "apply") return err(409, "DRY_RUN_REQUIRED", "同じ入力のdry-runが、24時間以内に問題なく完了している必要があります。先にdry-runを実行してください（または方式「自動」を使う）");
      if (jobs.some((j) => j.polls < 2)) return err(409, "BUSY", "別の取り込みを実行中です。終わってからもう一度お試しください");
      const id = `job-${++seq}`;
      jobs.unshift({ id, kind, mode, status: "running", report: {}, startedAt: now, finishedAt: null, polls: 0, final: finalOf(kind, mode, b) });
      return { status: 202, json: { id, status: "running" } };
    }
    if (p === "/expense/imports" && method === "GET") return { status: 200, json: { items: jobs.map((j) => toView(j, j.polls >= 2)) } };
    if ((m = p.match(/^\/expense\/imports\/([^/]+)$/)) && method === "GET") {
      const j = jobs.find((x) => x.id === m![1]);
      if (!j) return err(404, "NOT_FOUND", "見つかりません");
      j.polls++;
      if (j.polls >= 2) j.finishedAt = j.finishedAt ?? new Date().toISOString();
      return { status: 200, json: toView(j, j.polls >= 2) };
    }

    if (p === "/expense/legacy-buyers" && method === "GET") {
      const out = buyers.map((x) => ({
        name: x.name, linked: x.userId !== "", linkedUserId: x.userId, count: x.count, purchasedYen: x.purchasedYen, unsettledYen: x.unsettledYen,
        candidates: x.userId === "" ? MEMBERS.filter((u) => x.name.split(" ").some((w) => w.length > 1 && u.displayName.includes(w))) : [],
      }));
      return { status: 200, json: { buyers: out, members: MEMBERS } };
    }
    if (p === "/expense/legacy-buyers/link" && method === "POST") {
      const x = buyers.find((y) => y.name === b.name);
      if (!x || !MEMBERS.some((u) => u.id === b.userId)) return err(422, "VALIDATION", "購入者名とメンバーを指定してください");
      x.userId = String(b.userId);
      return { status: 200, json: { linked: x.count } };
    }
    if (p === "/expense/legacy-buyers/unlink" && method === "POST") {
      const x = buyers.find((y) => y.name === b.name);
      if (!x) return err(422, "VALIDATION", "購入者名を指定してください");
      const n = x.userId === "" ? 0 : x.count;
      x.userId = "";
      return { status: 200, json: { unlinked: n } };
    }
    if (p === "/expense/unsettled" && method === "GET") {
      const items = buyers.filter((x) => x.unsettledYen > 0).map((x) => {
        const u = MEMBERS.find((y) => y.id === x.userId);
        return { userId: x.userId, displayName: u?.displayName ?? "", userStatus: u?.status ?? "", legacyName: x.name, count: x.count, unsettledYen: x.unsettledYen };
      });
      return { status: 200, json: { items, totalUnsettledYen: items.reduce((a, r) => a + r.unsettledYen, 0) } };
    }
    return null;
  }

  return { handle };
}
