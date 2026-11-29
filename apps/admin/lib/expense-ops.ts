// 会計の運用（整合性の確認・予算振替の上限の設定・商品画像）のAPIクライアント。契約は docs/API.md「6. 会計」。認可はGo APIが決める。
import { call, ok } from "./api";
import type { ExpenseRequest } from "./expense-view";
import type { ImageInput, IntegrityStatus, TransferBasis } from "./expense-ops-view";

export * from "./expense-ops-view";

export const getIntegrity = async () => ok<IntegrityStatus>(await call("GET", "/expense/integrity"), 200);
/** 今すぐ実行する（読み取りだけ）。結果は GET と同じ形 */
export const runIntegrity = async () => ok<IntegrityStatus>(await call("POST", "/expense/integrity/run", {}), 200);
export const putTransferPolicy = async (yearId: string, b: { pct: number; basis: TransferBasis }) =>
  ok<{ transferLimitPct: number; transferLimitBasis: TransferBasis }>(await call("PATCH", `/expense/years/${encodeURIComponent(yearId)}/transfer-policy`, b), 200);
export const saveRequestImage = async (id: string, b: ImageInput) => ok<ExpenseRequest>(await call("PUT", `/expense/requests/${encodeURIComponent(id)}/image`, b), 200);
export const clearRequestImage = async (id: string) => ok<ExpenseRequest>(await call("DELETE", `/expense/requests/${encodeURIComponent(id)}/image`), 200);
