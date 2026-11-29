// 会計（支出申請・予算）のAPIクライアントと、画面で使う純粋関数。
// 契約は docs/API.md「6. 会計」。金額はすべて整数円。**保存される合計はサーバーが計算する**（画面の合計は目安の表示）。
// 認証・認可はGo APIが決める。画面の出し分けは案内のためで、セキュリティの根拠にしない。
import { call, callForm, ok, toError } from "./api";

export * from "./expense-view";
import type { ExpenseRequest, Meta, Project, ProjectDetail, ProductInfo, Receipt, RequestDetail, RequestInput, Rule, Summary, SyncStatus, BudgetTransfer, TransferInput } from "./expense-view";

export const getMeta = async () => ok<Meta>(await call("GET", "/expense/meta"), 200);
export const listRequests = async (scopeAll: boolean) => ok<{ items: ExpenseRequest[] }>(await call("GET", `/expense/requests${scopeAll ? "?scope=all" : ""}`), 200);
export const getRequest = async (id: string) => ok<RequestDetail>(await call("GET", `/expense/requests/${id}`), 200);
export const createRequest = async (b: RequestInput) => ok<ExpenseRequest>(await call("POST", "/expense/requests", b), 201);
export const updateRequest = async (id: string, b: RequestInput) => ok<ExpenseRequest>(await call("PATCH", `/expense/requests/${id}`, b), 200);
export const transition = async (id: string, b: { to: string; note?: string; actualYen?: number; purchasedOn?: string }) =>
  ok<ExpenseRequest>(await call("POST", `/expense/requests/${id}/transition`, b), 200);
export const createProject = async (b: { name: string; kind: string; status?: string; contentId?: string }) => ok<Project>(await call("POST", "/expense/projects", { status: "planning", ...b }), 201);
export const getProject = async (id: string) => ok<ProjectDetail>(await call("GET", `/expense/projects/${id}`), 200);
/** 作品・イベントの編集（Admin）。送らなかった項目は変わらない（記事・作品への紐付け・日付・メモを保つ）。 */
export const updateProject = async (id: string, b: { name?: string; kind?: string; status?: string; contentId?: string; note?: string; startsOn?: string; endsOn?: string }) => ok<Project>(await call("PATCH", `/expense/projects/${id}`, b), 200);
export const getSummary = async (fiscalYearId?: string) => ok<Summary>(await call("GET", `/expense/summary${fiscalYearId ? `?fiscalYearId=${encodeURIComponent(fiscalYearId)}` : ""}`), 200);
export const createYear = async (b: { label: string; startsOn: string; endsOn: string; budgetYen: number }) => ok<{ id: string; label: string; budgetYen: number }>(await call("POST", "/expense/years", b), 201);
export const putBudget = async (id: string, b: { budgetYen: number; allocations: { categoryId: string; amountYen: number }[] }) => ok<{ ok: boolean }>(await call("PUT", `/expense/years/${id}/budget`, b), 200);
export const createRule = async (b: { name: string; description: string; kind: string; keywords: string[] }) => ok<Rule>(await call("POST", "/expense/rules", b), 201);
export const updateRule = async (id: string, b: { name: string; description: string; keywords: string[]; active: boolean }) => ok<Rule>(await call("PATCH", `/expense/rules/${id}`, b), 200);
export const readProduct = async (url: string) => ok<ProductInfo>(await call("POST", "/expense/product-info", { url }), 200);
export const listReceipts = async (requestId: string) => ok<{ items: Receipt[] }>(await call("GET", `/expense/requests/${requestId}/receipts`), 200);
/** 確認待ちの領収書をまとめて確認（verified）／不備で差し戻し（rejected。note必須）。状態の遷移はAPIが行う。 */
export const decideReceipts = async (requestId: string, decision: "verified" | "rejected", note?: string) =>
  ok<ExpenseRequest>(await call("POST", `/expense/requests/${requestId}/receipts/decision`, { decision, note: note ?? "" }), 200);

/** 商品画像の表示URL（外部サイトへ直接接続せず、APIの中継を使う）。 */
export const productImageUrl = (url: string) => `/api/v1/expense/product-image?url=${encodeURIComponent(url)}`;
export const receiptFileUrl = (id: string) => `/api/v1/expense/receipts/${encodeURIComponent(id)}/file`;

/** 領収書をアップロードする（multipart）。replaces は差し替え元の領収書ID。 */
export async function uploadReceipt(requestId: string, file: File, replaces?: string): Promise<Receipt> {
  const fd = new FormData();
  fd.append("file", file);
  if (replaces) fd.append("replaces", replaces);
  const r = await callForm(`/expense/requests/${requestId}/receipts`, fd);
  if (r.status !== 201 && r.status !== 200) throw toError(r);
  return r.json as Receipt;
}


/** 予算振替（管理者）。上限超過は422 TRANSFER_LIMIT。確認のうえ confirmOverLimit:true で再送する。 */
export const createTransfer = async (yearId: string, b: TransferInput) =>
  ok<{ id: string; amountYen: number; overLimit: boolean; limitYen: number }>(await call("POST", `/expense/years/${encodeURIComponent(yearId)}/transfers`, b), 201);
export const listTransfers = async (yearId: string) => ok<{ items: BudgetTransfer[] }>(await call("GET", `/expense/years/${encodeURIComponent(yearId)}/transfers`), 200);
/** 紙の領収書: 申請者が「紙で提出します」と申告／管理者が原本を受領 */
export const declarePaperReceipt = async (id: string) => ok<ExpenseRequest>(await call("POST", `/expense/requests/${id}/paper-receipt`, {}), 200);
export const receivePaperReceipt = async (id: string) => ok<ExpenseRequest>(await call("POST", `/expense/requests/${id}/paper-receipt/received`, {}), 200);
/** 台帳（Google Sheets）の同期状況と再試行（管理者。{id}は申請ID） */
export const getSync = async () => ok<SyncStatus>(await call("GET", "/expense/sync"), 200);
export const retrySync = async (requestId: string) => ok<unknown>(await call("POST", `/expense/sync/${encodeURIComponent(requestId)}/retry`, {}), 200);
