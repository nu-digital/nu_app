// APIクライアント。/api/v1 は同一オリジン（Nextが中継）。CSRFトークンはメモリに保持する（Cookieは HttpOnly で読めない）。
import type { PublicItem } from "./home";

export type Me = {
  user: { id: string; loginId: string; displayName: string; roles: string[] };
  csrfToken: string;
  sessionExpiresAt: string;
};

export type ApiError = { status: number; code: string; message: string; retryAfter?: number; body?: unknown };

let csrfToken = "";

export function setCsrf(token: string) {
  csrfToken = token;
}

export async function call(method: string, path: string, body?: unknown, extraHeaders?: Record<string, string>): Promise<{ status: number; json: unknown; retryAfter?: number }> {
  const headers: Record<string, string> = { ...extraHeaders };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && csrfToken) headers["X-CSRF-Token"] = csrfToken;
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
    cache: "no-store",
  });
  let json: unknown = null;
  const text = await res.text();
  if (text) {
    try {
      json = JSON.parse(text);
    } catch {
      json = null;
    }
  }
  const ra = Number(res.headers.get("Retry-After"));
  return { status: res.status, json, retryAfter: Number.isFinite(ra) && ra > 0 ? ra : undefined };
}

export function toError(r: { status: number; json: unknown; retryAfter?: number }): ApiError {
  const e = (r.json as { error?: { code?: string; message?: string } } | null)?.error;
  return { status: r.status, code: e?.code ?? "UNKNOWN", message: e?.message ?? "通信に失敗しました。もう一度お試しください。", retryAfter: r.retryAfter, body: r.json };
}

export async function fetchMe(): Promise<Me | null> {
  const r = await call("GET", "/auth/me");
  if (r.status === 401) return null;
  if (r.status !== 200) throw toError(r);
  const me = r.json as Me;
  setCsrf(me.csrfToken);
  return me;
}

export async function login(loginId: string, password: string): Promise<Me> {
  const r = await call("POST", "/auth/login", { loginId, password });
  if (r.status !== 200) throw toError(r);
  const me = r.json as Me;
  setCsrf(me.csrfToken);
  return me;
}

export async function logout(): Promise<void> {
  const r = await call("POST", "/auth/logout");
  if (r.status !== 204 && r.status !== 401) throw toError(r);
  setCsrf("");
}

export async function submitToken(kind: "accept-invite" | "reset-password", token: string, password: string): Promise<void> {
  const r = await call("POST", `/auth/${kind}`, { token, password });
  if (r.status !== 204) throw toError(r);
}

/** 利用者向けの文言へ変換する（サーバーの文言が日本語で短いものはそのまま使う）。 */
export function describe(e: unknown): string {
  const err = e as Partial<ApiError>;
  if (err?.status === 429) return "試行が多すぎます。しばらくしてからお試しください。";
  // Bot未設定の503は「混み合っている」ではなく、設定が必要という案内そのものを出す
  if (err?.code === "BOT_NOT_CONFIGURED" && err.message) return err.message;
  if (err?.status === 503) return "混み合っています。しばらくしてからお試しください。";
  if (err?.message) return err.message;
  return "通信に失敗しました。もう一度お試しください。";
}

// ---- 管理（ユーザー管理）。権限はAPIが強制する。画面側の出し分けは案内のためだけ。 ----

export type AdminUser = {
  id: string;
  loginId: string;
  displayName: string;
  status: "invited" | "active" | "disabled";
  roles: string[];
  createdAt: string;
  activatedAt: string | null;
};

export type LinkResult = { url: string; expiresAt: string; user?: { id: string; loginId: string; displayName: string; status: string } };

export async function listUsers(q: string, cursor?: string): Promise<{ items: AdminUser[]; nextCursor: string | null }> {
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (cursor) params.set("cursor", cursor);
  params.set("limit", "50");
  const r = await call("GET", `/admin/users?${params.toString()}`);
  if (r.status !== 200) throw toError(r);
  return r.json as { items: AdminUser[]; nextCursor: string | null };
}

export async function createUser(loginId: string, displayName: string): Promise<LinkResult> {
  const r = await call("POST", "/admin/users", { loginId, displayName });
  if (r.status !== 201) throw toError(r);
  return r.json as LinkResult;
}

export async function issueLink(userId: string, kind: "invite-link" | "reset-link"): Promise<LinkResult> {
  const r = await call("POST", `/admin/users/${userId}/${kind}`);
  if (r.status !== 200) throw toError(r);
  return r.json as LinkResult;
}

export async function setUserStatus(userId: string, status: "disabled" | "active"): Promise<void> {
  const r = await call("PATCH", `/admin/users/${userId}/status`, { status });
  if (r.status !== 200) throw toError(r);
}

export async function setRole(userId: string, role: "editor" | "admin", enabled: boolean): Promise<void> {
  const path = role === "editor" ? `/admin/users/${userId}/editor-role` : `/owner/users/${userId}/admin-role`;
  const r = await call("PUT", path, { enabled });
  if (r.status !== 200) throw toError(r);
}

// ---- プロフィール・メンバー ----

export type Visibility = "private" | "members";

export type MyProfile = {
  avatarMediaId: string | null;
  displayName: string;
  bio: string | null;
  faculty: string | null;
  department: string | null;
  schoolYear: number | null;
  visibility: Record<"bio" | "faculty" | "department" | "schoolYear", Visibility>;
  private: { legalName: string | null; studentNumber: string | null; universityEmail: string | null; nearestStation: string | null };
  links: { id: string; label: string; url: string; sortOrder: number; visibility: Visibility }[];
  devices: { id: string; category: string; name: string; spec: string; sortOrder: number; visibility: Visibility }[];
  publicCreditConsent: { granted: boolean; grantedAt: string | null; withdrawnAt: string | null };
  /** 制作実績（公開版が本人をクレジットしている作品）。 */
  works: Work[];
};
export type Work = { section: string; slug: string; title: string; roles: string[] };

export type Member = {
  id: string;
  avatarMediaId: string | null;
  displayName: string;
  bio: string | null;
  faculty: string | null;
  department: string | null;
  schoolYear: number | null;
  links?: { id: string; label: string; url: string }[];
  devices?: { id: string; category: string; name: string; spec: string }[];
  /** 制作実績。本人の公開クレジットの同意が続いているあいだだけ、他のメンバーに見える。 */
  works?: Work[];
};

export async function ok<T>(r: { status: number; json: unknown; retryAfter?: number }, ...good: number[]): Promise<T> {
  if (!good.includes(r.status)) throw toError(r);
  return r.json as T;
}

/** multipart（ファイルのアップロード）。Content-Typeはブラウザーが境界つきで付ける。 */
export async function callForm(path: string, body: FormData): Promise<{ status: number; json: unknown; retryAfter?: number }> {
  const res = await fetch(`/api/v1${path}`, { method: "POST", headers: csrfToken ? { "X-CSRF-Token": csrfToken } : {}, body, credentials: "same-origin", cache: "no-store" });
  const text = await res.text();
  let json: unknown = null;
  try { json = text ? JSON.parse(text) : null; } catch { json = null; }
  return { status: res.status, json };
}

export const getMyProfile = async () => ok<MyProfile>(await call("GET", "/me/profile"), 200);
export const patchMyProfile = async (body: Record<string, unknown>) => ok<MyProfile>(await call("PATCH", "/me/profile", body), 200);
export const putVisibility = async (body: Record<string, Visibility>) => ok<MyProfile>(await call("PUT", "/me/profile/visibility", body), 200);
export const putConsent = async (granted: boolean) => ok<MyProfile["publicCreditConsent"]>(await call("PUT", "/me/profile/public-credit-consent", { granted }), 200);
export const addLink = async (body: { label: string; url: string; visibility: Visibility }) => ok<unknown>(await call("POST", "/me/profile/links", body), 201);
export const patchLink = async (id: string, body: Record<string, unknown>) => ok<unknown>(await call("PATCH", `/me/profile/links/${id}`, body), 200);
export const deleteLink = async (id: string) => ok<unknown>(await call("DELETE", `/me/profile/links/${id}`), 204);
export const addDevice = async (body: { category: string; name: string; spec: string; visibility: Visibility }) => ok<unknown>(await call("POST", "/me/devices", body), 201);
export const patchDevice = async (id: string, body: Record<string, unknown>) => ok<unknown>(await call("PATCH", `/me/devices/${id}`, body), 200);
export const deleteDevice = async (id: string) => ok<unknown>(await call("DELETE", `/me/devices/${id}`), 204);

export async function listMembers(q: string, cursor?: string) {
  const p = new URLSearchParams({ limit: "50" });
  if (q) p.set("q", q);
  if (cursor) p.set("cursor", cursor);
  return ok<{ items: Member[]; nextCursor: string | null }>(await call("GET", `/members?${p.toString()}`), 200);
}
export const getMember = async (id: string) => ok<Member>(await call("GET", `/members/${id}`), 200);

export type PrivateProfile = { id: string; loginId: string; displayName: string; private: MyProfile["private"] };
export const getPrivateProfile = async (id: string) => ok<PrivateProfile>(await call("GET", `/admin/users/${id}/private-profile`), 200);
export const deletePrivateProfile = async (id: string, reason: string, anonymizeDisplayName: boolean) =>
  ok<{ consentWithdrawn: boolean; displayNameAnonymized: boolean; linksDeleted: number; devicesDeleted: number }>(
    await call("DELETE", `/admin/users/${id}/private-profile`, { reason, anonymizeDisplayName }), 200);

// ---- 物品 ----

export type Item = {
  id: string; name: string; description: string; category: string; categoryId: string | null; location: string; mode: "quantity" | "individual";
  totalQuantity: number; outstanding: number; unitCount: number; available: number; archived?: boolean; photoMediaId: string | null;
  /** 自分が借りている未返却の数（0なら借りていない） */
  borrowedByMe: number;
};
/** system: 「その他」。削除・名前変更できない（削除したカテゴリの物品の移し先） */
export type Category = { id: string; name: string; sortOrder: number; itemCount: number; system?: boolean };
export type ItemUnit = { id: string; assetTag: string; serialNumber: string | null; state: string; mine: boolean; loanId?: string; loaned: { borrowerDisplayName: string; since: string; elapsedDays: number } | null };
export type ItemLoan = { id: string; borrowerDisplayName: string; quantity: number; borrowedAt: string; elapsedDays: number; mine: boolean };
/** 購入者・管理担当者（購入申請から登録した物品のみ。アカウント未紐付けの購入者は linked=false）。requestId は管理者だけ */
export type ItemPerson = { userId: string; displayName: string; avatarMediaId: string; linked: boolean } | null;
export type ItemDetail = Item & { images: string[]; units: ItemUnit[]; loans: ItemLoan[]; buyer: ItemPerson; manager: ItemPerson; requestId: string };
export type OutstandingLoan = { id: string; itemId: string; itemName: string; assetTag: string; borrowerDisplayName: string; quantity: number; borrowedAt: string; elapsedDays: number; mine: boolean };
export type HistoryEvent = {
  id: string; kind: "loan" | "return" | "correction"; itemId: string; itemName: string; assetTag: string; borrowerDisplayName: string; actorDisplayName: string;
  quantity: number; at: string; correctionKind?: string; targetType?: string; reason?: string; location?: string;
};

export type ItemSort = "name" | "newest" | "available";
export async function listItems(p: { q?: string; category?: string; categoryId?: string; available?: boolean; loaned?: boolean; mine?: boolean; sort?: ItemSort; cursor?: string }) {
  const params = new URLSearchParams({ limit: "50" });
  if (p.q) params.set("q", p.q);
  if (p.category) params.set("category", p.category);
  if (p.categoryId) params.set("categoryId", p.categoryId);
  if (p.available) params.set("available", "true");
  if (p.loaned) params.set("loaned", "true");
  if (p.mine) params.set("mine", "true");
  if (p.sort && p.sort !== "name") params.set("sort", p.sort);
  if (p.cursor) params.set("cursor", p.cursor);
  return ok<{ items: Item[]; nextCursor: string | null; categories: string[]; categoryList: Category[] }>(await call("GET", `/inventory/items?${params.toString()}`), 200);
}
export const getItem = async (id: string) => ok<ItemDetail>(await call("GET", `/inventory/items/${id}`), 200);
export const createLoan = async (body: { itemId: string; quantity?: number; unitId?: string }) =>
  ok<{ id: string; quantity: number; remaining: number }>(await call("POST", "/inventory/loans", body), 201);
/** 返却する。location は返却した場所（任意。入力すると物品の保管場所にも反映される）。 */
export const returnLoan = async (loanId: string, quantity?: number, location?: string) =>
  ok<{ returned: number; outstanding: number }>(await call("POST", `/inventory/loans/${loanId}/returns`, quantity === undefined && !location ? undefined : { ...(quantity === undefined ? {} : { quantity }), ...(location ? { location } : {}) }), 200);
export async function listLoans(p: { mine?: boolean; q?: string; cursor?: string }) {
  const params = new URLSearchParams({ limit: "50" });
  if (p.mine) params.set("mine", "true");
  if (p.q) params.set("q", p.q);
  if (p.cursor) params.set("cursor", p.cursor);
  return ok<{ items: OutstandingLoan[]; nextCursor: string | null }>(await call("GET", `/inventory/loans?${params.toString()}`), 200);
}
export async function listHistory(cursor?: string) {
  const params = new URLSearchParams({ limit: "50" });
  if (cursor) params.set("cursor", cursor);
  return ok<{ items: HistoryEvent[]; nextCursor: string | null }>(await call("GET", `/inventory/history?${params.toString()}`), 200);
}

// --- 物品の管理（Admin/Owner。権限はAPIが強制する）---
export type ItemInput = { name: string; description: string; categoryId: string; location: string };
export async function createItem(b: ItemInput & { mode: "quantity"; totalQuantity?: number }) {
  return ok<Item>(await call("POST", "/inventory/items", b), 201);
}
export async function updateItem(id: string, b: Partial<ItemInput> & { totalQuantity?: number; reason?: string; archived?: boolean }) {
  return ok<Item>(await call("PATCH", `/inventory/items/${id}`, b), 200);
}
export const listCategories = async () => ok<{ items: Category[] }>(await call("GET", "/inventory/categories"), 200);
export const createCategory = async (name: string) => ok<Category>(await call("POST", "/inventory/categories", { name }), 201);
export const renameCategory = async (id: string, name: string) => ok<Category>(await call("PATCH", `/inventory/categories/${id}`, { name }), 200);
export const reorderCategories = async (ids: string[]) => ok<{ items: Category[] }>(await call("PUT", "/inventory/categories/order", { ids }), 200);
export async function deleteCategory(id: string, moveTo?: string): Promise<void> {
  const r = await call("DELETE", `/inventory/categories/${id}${moveTo ? `?moveTo=${encodeURIComponent(moveTo)}` : ""}`);
  if (r.status !== 204) throw toError(r);
}
/** 物品の画像を順序つきで置き換える（先頭がメイン。空で全部外す）。 */
export const setItemImages = async (itemId: string, mediaIds: string[]) => ok<{ images: string[] }>(await call("PUT", `/inventory/items/${itemId}/images`, { mediaIds }), 200);
/** 訂正。同じ`key`の再送は二重適用されない（フォームを開くたびに新しいキーを作る）。 */
export async function createCorrection(key: string, b: { targetType: "loan" | "return"; targetId: string; kind: "adjust" | "void"; deltaQuantity?: number; reason: string }) {
  const r = await call("POST", "/admin/inventory/corrections", b, { "Idempotency-Key": key });
  if (r.status !== 200 && r.status !== 201) throw toError(r);
  return r.json as { replayed: boolean; itemOutstanding: number; itemAvailable: number };
}

/** 貸出中の物品を、借りている人を指定してまとめて登録する（全件成功か全件失敗）。 */
export const createBulkLoans = async (loans: { itemId: string; borrowerUserId: string; quantity: number }[]) =>
  ok<{ created: number }>(await call("POST", "/admin/inventory/loans", { loans }), 201);

/** 貸出の借り手を変える（一部でも返却済みの貸出は不可）。 */
export const reassignLoan = async (loanId: string, borrowerUserId: string) =>
  ok<{ ok: boolean }>(await call("POST", `/admin/inventory/loans/${loanId}/reassign`, { borrowerUserId }), 200);

// --- 通知の設定（Admin/Owner。権限はAPIが強制する）---
export type NotificationSetting = { eventType: string; label: string; enabled: boolean; discordChannelId: string | null; updatedAt: string };
export type Delivery = { id: string; eventType: string; label: string; status: "pending" | "sent" | "dead"; attempts: number; nextAttemptAt: string; lastError: string | null; createdAt: string; sentAt: string | null };
export const listNotificationSettings = async () => ok<{ items: NotificationSetting[] }>(await call("GET", "/admin/notifications/settings"), 200);
export const putNotificationSetting = async (eventType: string, enabled: boolean, discordChannelId: string) =>
  ok<NotificationSetting>(await call("PUT", `/admin/notifications/settings/${encodeURIComponent(eventType)}`, { enabled, discordChannelId }), 200);
export const testNotification = async (discordChannelId: string) => ok<{ ok: boolean }>(await call("POST", "/admin/notifications/test", { discordChannelId }), 200);
export const listDeliveries = async (status?: string) =>
  ok<{ items: Delivery[] }>(await call("GET", `/admin/notifications/deliveries?limit=50${status ? `&status=${status}` : ""}`), 200);
export async function retryDelivery(id: string): Promise<void> {
  const r = await call("POST", `/admin/notifications/deliveries/${id}/retry`);
  if (r.status !== 204) throw toError(r);
}

// --- CMS（記事・作品）。権限・検査はAPIが強制する ---
export type ContentListItem = {
  id: string; type: "article" | "project"; section: "blog" | "news" | "project"; slug: string; title: string; summary: string;
  revisionNo: number; isPublished: boolean; canEdit: boolean; hasUnpublishedChanges: boolean; canDelete: boolean; updatedAt: string;
  /** 利用者が設定した日付の表示（空なら未設定）と、並び順の日付（YYYY-MM-DD） */
  dateLabel: string; sortDate: string | null;
  /** カバー画像の表示URL（編集できる人は作業版、できない人は公開版）。無ければnull */
  coverUrl: string | null;
  /** 関わるメンバー（作者・共同編集者・表示する版の制作メンバー） */
  members: { userId: string; displayName: string; avatarMediaId: string | null }[];
};
export type ContentDate = { label: string; kind: "day" | "month" | "range" | "unknown"; sortDate: string | null; sortDateIsEstimated: boolean };
export type MediaInfo = { id: string; publicUrl: string; url: string; publicId: string; width: number; height: number; mimeType: string; byteSize: number; purpose: string };
export type ContentRevision = {
  revisionNo: number; title: string; summary: string; markdown: string; metadata: Record<string, string>; date: ContentDate;
  editedBy: string; createdAt: string; coverMedia: MediaInfo | null; contributors?: { userId: string; displayName: string; roleLabel: string; avatarMediaId: string | null }[];
};
export type ContentDetail = {
  id: string; type: "article" | "project"; section: "blog" | "news" | "project"; slug: string;
  creator: { userId: string; displayName: string; avatarMediaId: string | null }; workingRevision: ContentRevision; publishedRevisionNo: number | null;
  collaborators: { userId: string; displayName: string; avatarMediaId: string | null }[]; revisions?: { revisionNo: number; title: string; editedBy: string; createdAt: string }[];
  canManageCollaborators: boolean; canPublish: boolean; /** 削除できるか（下書きは作者・Editor以上、公開中はEditor以上） */ canDelete: boolean; createdAt: string; updatedAt: string;
};
export type RevisionInput = {
  baseRevision: number; title: string; summary: string; markdown: string;
  metadata: Record<string, string | null>; date: { label: string; kind: string; sortDate: string | null };
  coverMediaId?: string | null;
};
/** type: 記事（article）か作品（project）。省略は混在。並びは利用者に見せる日付の新しい順。 */
export async function listContents(p: { type?: "article" | "project" | ""; section?: string; mine?: boolean; q?: string; status?: "published" | "draft" | ""; cursor?: string }) {
  const params = new URLSearchParams({ limit: "50" });
  if (p.type) params.set("type", p.type);
  if (p.section) params.set("section", p.section);
  if (p.q) params.set("q", p.q);
  if (p.status) params.set("status", p.status);
  if (p.mine) params.set("mine", "true");
  if (p.cursor) params.set("cursor", p.cursor);
  return ok<{ items: ContentListItem[]; nextCursor: string | null }>(await call("GET", `/contents?${params.toString()}`), 200);
}
export const createContent = async (b: { type: string; section: string; slug: string; title: string; markdown: string; date?: { label: string; kind: string; sortDate: string | null } }) =>
  ok<ContentDetail>(await call("POST", "/contents", b), 201);
export const getContent = async (id: string, revision?: number) =>
  ok<ContentDetail>(await call("GET", `/contents/${id}${revision ? `?revision=${revision}` : ""}`), 200);
/** 版を保存する。他の人が先に保存していたら、ApiError（code=REVISION_CONFLICT、body.current＝現在の作業版）を投げる。 */
export async function saveRevision(id: string, b: RevisionInput): Promise<{ content: ContentDetail; changed: boolean }> {
  const r = await call("POST", `/contents/${id}/revisions`, b);
  if (r.status !== 200 && r.status !== 201) throw toError(r);
  return { content: r.json as ContentDetail, changed: r.status === 201 };
}
export const publishContent = async (id: string, revisionNo: number) => ok<ContentDetail>(await call("POST", `/contents/${id}/publish`, { revisionNo }), 200);
export const unpublishContent = async (id: string) => ok<ContentDetail>(await call("POST", `/contents/${id}/unpublish`), 200);
export function conflictRevision(e: unknown): ContentRevision | null {
  const err = e as Partial<ApiError>;
  if (err?.code !== "REVISION_CONFLICT") return null;
  return ((err.body as { current?: ContentRevision } | undefined)?.current) ?? null;
}

/**
 * 画像をアップロードする（生のバイト列。形式・大きさ・寸法の検査と、WebPへの再エンコード・縮小・EXIF除去はAPIが行う）。
 * onProgress は送信の進み具合（0〜1）。進捗を取るためXMLHttpRequestで送る。
 */
export function uploadMedia(file: File, purpose: "cms" | "avatar" | "inventory" = "cms", onProgress?: (ratio: number) => void): Promise<MediaInfo> {
  const ct = file.type === "image/jpeg" || file.type === "image/png" || file.type === "image/webp" ? file.type : "application/octet-stream";
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `/api/v1/media?purpose=${purpose}`);
    xhr.setRequestHeader("Content-Type", ct);
    if (csrfToken) xhr.setRequestHeader("X-CSRF-Token", csrfToken);
    xhr.withCredentials = true;
    xhr.upload.onprogress = (e) => { if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total); };
    xhr.onerror = () => reject(toError({ status: 0, json: null }));
    xhr.onload = () => {
      let json: unknown = null;
      try { json = JSON.parse(xhr.responseText); } catch { json = null; }
      const ra = Number(xhr.getResponseHeader("Retry-After"));
      if (xhr.status !== 201) { reject(toError({ status: xhr.status, json, retryAfter: Number.isFinite(ra) && ra > 0 ? ra : undefined })); return; }
      onProgress?.(1);
      resolve(json as MediaInfo);
    };
    xhr.send(file);
  });
}

/** 公開中の記事・作品（匿名でも読める公開版。新しい順）。ホームのメインビジュアル・最近の公開に使う。 */
export const listPublicContents = async (limit = 24) => ok<{ items: PublicItem[] }>(await call("GET", `/public/contents?limit=${limit}`), 200);

/** 記事・作品を削除する（論理削除。公式サイト・一覧から消える。復旧は運用者）。 */
export async function deleteContent(id: string): Promise<void> {
  const r = await call("DELETE", `/contents/${id}`);
  if (r.status !== 204) throw toError(r);
}

export const putCollaborators = async (id: string, userIds: string[]) =>
  ok<{ collaborators: { userId: string; displayName: string; avatarMediaId: string | null }[] }>(await call("PUT", `/contents/${id}/collaborators`, { userIds }), 200);

/** 制作メンバーを置き換える（新しい版ができる）。baseRevisionは編集の元にした版の番号。 */
export async function putContributors(id: string, baseRevision: number, contributors: { userId: string; roleLabel: string }[]): Promise<ContentDetail> {
  const r = await call("PUT", `/contents/${id}/contributors`, { baseRevision, contributors });
  if (r.status !== 200 && r.status !== 201) throw toError(r);
  return r.json as ContentDetail;
}

// ---- 公開版に残る本人情報の確認（D08） ----

export type PublishedHit = { section: string; slug: string; title: string; found: ("title" | "summary" | "markdown" | "roleLabel")[]; snippet?: string };
export const searchPublished = async (q: string) =>
  ok<{ items: PublishedHit[]; truncated: boolean }>(await call("GET", `/admin/contents/published-search?q=${encodeURIComponent(q)}`), 200);

// ---- アバター・物品の写真（P3-02b） ----

/** アバター・物品の写真の表示URL（ログイン中のメンバーだけが取得できる）。 */
export const mediaUrl = (id: string) => `/api/v1/media/${encodeURIComponent(id)}`;
export const setAvatar = async (mediaId: string) => { await ok<unknown>(await call("PUT", "/me/profile/avatar", { mediaId }), 204); };
export const clearAvatar = async () => { await ok<unknown>(await call("DELETE", "/me/profile/avatar"), 204); };
export const setItemPhoto = async (itemId: string, mediaId: string) => { await ok<unknown>(await call("PUT", `/inventory/items/${itemId}/photo`, { mediaId }), 204); };
export const clearItemPhoto = async (itemId: string) => { await ok<unknown>(await call("DELETE", `/inventory/items/${itemId}/photo`), 204); };

// ---- 既存記事の投稿者（D14） ----

export type LegacyAuthor = {
  id: string; name: string; publicationState: "unconfirmed" | "permitted" | "withdrawn"; confirmedAt: string | null; withdrawnAt: string | null;
  erased: boolean; linkedUserId: string | null; linkedDisplayName: string | null; contentCount: number;
};
export const listLegacyAuthors = async () => ok<{ items: LegacyAuthor[] }>(await call("GET", "/admin/legacy-authors"), 200);
export const permitLegacyAuthor = async (id: string, note: string) => { await ok<unknown>(await call("POST", `/admin/legacy-authors/${id}/permit`, { note }), 204); };
export const withdrawLegacyAuthor = async (id: string) => { await ok<unknown>(await call("POST", `/admin/legacy-authors/${id}/withdraw`), 204); };
export const linkLegacyAuthor = async (id: string, userId: string) => { await ok<unknown>(await call("PUT", `/admin/legacy-authors/${id}/link`, { userId }), 204); };
export const unlinkLegacyAuthor = async (id: string) => { await ok<unknown>(await call("DELETE", `/admin/legacy-authors/${id}/link`), 204); };
