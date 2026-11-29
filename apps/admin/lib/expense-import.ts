// 取り込み・購入者の紐付け・未精算のAPIクライアント。契約は services/api/internal/api/expense_import.go。認可はGo APIが決める。
import { call, ok } from "./api";
import type { ImportJob, ImportKind, LegacyBuyers, Unsettled } from "./expense-import-view";

export * from "./expense-import-view";

export const startImport = async (b: { kind: ImportKind } & Record<string, unknown>) => ok<{ id: string; status: string }>(await call("POST", "/expense/imports", b), 202);
export const getImport = async (id: string) => ok<ImportJob>(await call("GET", `/expense/imports/${encodeURIComponent(id)}`), 200);
export const listImports = async () => ok<{ items: ImportJob[] | null }>(await call("GET", "/expense/imports"), 200);
export const getLegacyBuyers = async () => ok<LegacyBuyers>(await call("GET", "/expense/legacy-buyers"), 200);
export const linkBuyer = async (name: string, userId: string) => ok<{ linked: number }>(await call("POST", "/expense/legacy-buyers/link", { name, userId }), 200);
export const unlinkBuyer = async (name: string) => ok<{ unlinked: number }>(await call("POST", "/expense/legacy-buyers/unlink", { name }), 200);
export const getUnsettled = async () => ok<Unsettled>(await call("GET", "/expense/unsettled"), 200);
