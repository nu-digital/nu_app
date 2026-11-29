// デジタルアセット・分類・登録・AI補助のAPIクライアント（契約は docs/API.md「6. 会計」）。認可はAPIが決める。
import { call, ok } from "./api";
import type { Asset, AssetInput, AdminRequestDetail, ChatMsg, ClassKind, RegisterPlan } from "./assets-view";
import type { ExpenseRequest, ProductHint, ProductInfo } from "./expense-view";

export * from "./assets-view";

export const listAssets = async () => ok<{ items: Asset[] }>(await call("GET", "/assets"), 200);
export const getAsset = async (id: string) => ok<Asset>(await call("GET", `/assets/${id}`), 200);
export const createAsset = async (b: AssetInput) => ok<Asset>(await call("POST", "/assets", b), 201);
export const updateAsset = async (id: string, b: AssetInput) => ok<Asset>(await call("PATCH", `/assets/${id}`, b), 200);
export const putAssetUsers = async (id: string, users: { userId: string; projectId: string }[]) => ok<{ ok: boolean; count: number }>(await call("PUT", `/assets/${id}/users`, { users }), 200);

/** 管理者向けの申請の詳細（classification つき）。 */
export const getAdminRequest = async (id: string) => ok<AdminRequestDetail>(await call("GET", `/expense/requests/${id}`), 200);
export const classifyRequest = async (id: string, kind: ClassKind | "", plan?: RegisterPlan) => ok<ExpenseRequest>(await call("POST", `/expense/requests/${id}/classify`, plan ? { kind, plan } : { kind }), 200);
export const registerInventory = async (id: string, b: { received: true; existingItemId?: string } & Partial<RegisterPlan>) =>
  ok<{ itemId: string; kind: "created" | "added"; quantity: number }>(await call("POST", `/expense/requests/${id}/register-inventory`, b), 201);
export const registerAsset = async (id: string, b: Partial<AssetInput> & { received: true }) => ok<Asset>(await call("POST", `/expense/requests/${id}/register-asset`, b), 201);

export type AssistResult = { reply: string; changed: string[] | null; notes: string[] | null; hints: ProductHint[] | null; draft: ExpenseRequest };
export type AssistProduct = Pick<NonNullable<ProductInfo["product"]>, "title" | "siteName" | "brand" | "description" | "priceRaw" | "currency"> & { url: string };
export const assistDraft = async (id: string, messages: ChatMsg[], product?: AssistProduct) =>
  ok<AssistResult>(await call("POST", `/expense/requests/${id}/assist`, product ? { messages, product } : { messages }), 200);

/** 購入者・管理担当者の変更（Admin）。指定した項目だけが変わる（buyerUserId:"" はアカウントを外す＝既存台帳の行・申請に紐付かないアセットだけ）。理由は必須で、履歴に残る。 */
export type BuyerChange = { buyerUserId?: string; buyerName?: string; managerUserId?: string; note: string };
export const changeAssetBuyer = async (id: string, b: BuyerChange) => ok<{ buyer: unknown; manager: unknown }>(await call("PATCH", `/assets/${id}/buyer`, b), 200);
export const changeRequestBuyer = async (id: string, b: BuyerChange) => ok<{ request: ExpenseRequest; buyer: unknown; manager: unknown }>(await call("PATCH", `/expense/requests/${id}/buyer`, b), 200);
/** 有効なメンバーを追加で一括割り当て（利用形態が「未確認」以外のとき）。席数を超えると422 SEATS_EXCEEDED */
export const assignAllMembers = async (id: string) => ok<{ added: number; total: number; seatsRemaining: number | null }>(await call("POST", `/assets/${id}/assign-members`, { all: true }), 200);
