# nu_app REST API契約

状態: **実装済みの契約**（2026-11-28に更新。実際のルートは`services/api/internal/api/`）。各節は、概要の表（Method・Path・権限）と「実装済みの契約」の表（要求・応答・エラー）が補い合う。**食い違ったら、コードと「実装済みの契約」の表が正**（未実装のものは明記: `/dashboard/feed`）。

Base: `https://app.nu-digital.jp/api/v1`。公開サイトは内部ネットワーク経由で公開コンテンツAPIを呼び出す。リクエスト/レスポンスは原則JSON。DBやAPIモデルを直接返さず、用途別にレスポンスを整形。

認可の正本は[AUTHZ](AUTHZ.md)（`services/api/internal/authz`。全エンドポイントとの対応をテストで検査）。認可表記: `Public`=匿名, `Member`=認証済み有効ユーザー, `Editor`, `Admin`, `Owner` は各ロールを有するユーザー。権限はサーバーで毎回検証。OwnerはAdminの機能を実行可能。

## 1. 認証・アカウント

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| POST | `/auth/login` | Public | loginId/passwordでセッション開始 |
| POST | `/auth/logout` | Member | 現在のセッション失効 |
| GET | `/auth/me` | Member | 自分のID/ロール/状態 |
| POST | `/auth/accept-invite` | Public + token | 招待URL tokenを検証して初期パスワード設定 |
| POST | `/auth/reset-password` | Public + token | 再設定tokenの検証とパスワード更新、既存セッション失効 |
| GET | `/admin/users` | Admin | アカウント一覧（検索・ページング。個人情報・秘密値は返さない） |
| POST | `/admin/users` | Admin | loginIdと最小項目を指定してアカウント作成 |
| POST | `/admin/users/{id}/invite-link` | Admin | 一度だけ表示する招待URLを発行 |
| POST | `/admin/users/{id}/reset-link` | Admin | 本人確認後に再設定URLを発行 |
| PATCH | `/admin/users/{id}/status` | Admin | 停止・再有効化 |
| PUT | `/admin/users/{id}/editor-role` | Admin | Editorの付与/解除 |
| PUT | `/owner/users/{id}/admin-role` | Owner | Adminの付与/解除。最後のOwnerを消せない |
| POST | `/owner/transfers` | Owner | Owner移譲を申請（移譲先は有効ユーザー。有効期限24時間。pendingは申請者につき1件） |
| POST | `/owner/transfers/{id}/cancel` | 申請したOwner | 承諾前の取消 |
| GET | `/owner/transfers/incoming` | Member | 自分宛のpending申請の確認 |
| POST | `/owner/transfers/{id}/accept` | 移譲先ユーザー本人 | 承諾。単一トランザクションでOwner付与・旧OwnerをAdminへ。期限切れ/取消済みは409 |

**P1-02で実装済みの契約（暫定仕様を含む。[認証設計](design/p1-02-auth.md)）**

| エンドポイント | 要求 | 成功応答 | 主なエラー |
|---|---|---|---|
| `POST /auth/login` | `{loginId,password}` | 200 `{user:{id,loginId,displayName,roles},csrfToken,sessionExpiresAt}` + Cookie | 401 `INVALID_CREDENTIALS`（理由を区別しない）、429 `RATE_LIMITED`（`Retry-After`）、503 `SERVICE_BUSY` |
| `POST /auth/logout` | – | 204（Cookie削除） | 401、403 `CSRF_FAILED` |
| `GET /auth/me` | – | 200（loginと同形式） | 401 |
| `POST /auth/accept-invite` | `{token,password}` | 204（自動ログインしない） | 400 `INVALID_LINK`（無効/期限切れ/使用済み/失効を区別しない）、422 `WEAK_PASSWORD` |
| `POST /auth/reset-password` | `{token,password}` | 204（全セッション失効） | 同上 |
| `GET /admin/users` | クエリ `q`（ログインID・表示名の部分一致）, `limit`（1〜100、既定50）, `cursor` | 200 `{items:[{id,loginId,displayName,status,roles,createdAt,activatedAt}],nextCursor}`（Admin/Owner。個人情報・秘密値は含まない） | 401、403、400 |
| `GET /me/profile` | – | 200 自分の全項目（表示名・自己紹介・学部・学科・学年・メンバー内公開の設定・**個人情報4項目（本人のみ）**・外部リンク・個人機材・公開クレジット同意） | 401 |
| `PATCH /me/profile` | 任意項目の部分更新（`displayName`・`bio`・`faculty`・`department`・`schoolYear`・`legalName`・`studentNumber`・`universityEmail`・`nearestStation`。`null`か空で任意項目を消去、表示名は消せない） | 200（GET /me/profileと同形式） | 422 |
| `PUT /me/profile/visibility` | `{bio\|faculty\|department\|schoolYear: "private"\|"members"}`（既定はprivate。個人情報4項目は指定不可） | 200 | 422 |
| `GET/PUT /me/profile/public-credit-consent` | PUT `{granted:bool}`（**メンバー内公開とは別の、インターネット公開の同意**） | 200 `{granted,grantedAt,withdrawnAt}` | 422 |
| `POST/PATCH/DELETE /me/profile/links` | `{label,url(http/https),sortOrder?,visibility?}`（最大10件） | 201/200/204 | 409 `LIMIT_REACHED`、422、404（他人の項目） |
| `POST/PATCH/DELETE /me/devices` | `{category,name,spec?,sortOrder?,visibility?}`（最大20件） | 201/200/204 | 同上 |
| `GET /members` | `q`（表示名の部分一致）, `limit`, `cursor` | 200 `{items:[{id,displayName,bio,faculty,department,schoolYear}],nextCursor}`（**有効なメンバーだけ**。本人が「メンバー内公開」にした項目だけ値が入り、他はnull。ログインID・個人情報・同意状態は返さない） | 401、400 |
| `GET /members/{id}` | – | 200 上記＋`links`・`devices`（メンバー内公開のみ） | 404（無効・招待中・存在しない・不正なID） |
| `GET /admin/users/{id}/private-profile` | – | 200 `{id,loginId,displayName,private:{legalName,studentNumber,universityEmail,nearestStation}}`（Admin/Owner。**閲覧を監査に記録**、値は記録しない） | 403、404 |
| `DELETE /admin/users/{id}/private-profile` | `{reason(必須・200字以内),anonymizeDisplayName?}` | 200 `{consentWithdrawn,displayNameAnonymized,linksDeleted,devicesDeleted}`（個人情報・プロフィール項目・リンク・機材・公開設定を削除、公開クレジット同意を撤回） | 409 `NOT_DISABLED`（**停止中のユーザーだけ**）、422、404 |
| `PUT /me/profile/avatar` | `{mediaId}`（自分が`purpose=avatar`でアップロードした画像） | 204（アバターを設定。古い画像は参照が外れ、`media-gc`で消える） | 404/422 |
| `DELETE /me/profile/avatar` | – | 204 | – |
| `PUT /inventory/items/{id}/photo` | `{mediaId}`（Adminが`purpose=inventory`でアップロードした画像） | 204 | 403、404、422 |
| `DELETE /inventory/items/{id}/photo` | – | 204 | 403、404 |
| `PUT /inventory/items/{id}/images`（Admin） | `{mediaIds:[…]}`（順序つきの置き換え。先頭がメイン。最大8枚。空で全部外す。指定できるのは自分が`purpose=inventory`でアップロードした画像と、その物品に既に付いている画像） | 200 `{images:[…]}` | 403、404、422 |
| `GET /admin/contents/published-search?q=` | クエリ`q`（2〜50文字） | 200 `{items:[{section,slug,title,found:["title"|"summary"|"markdown"|"roleLabel"],snippet?}],truncated}`（公開中の版だけを大文字小文字を区別せず部分一致で探す。D08の依頼で、公開版に残る名前を確認する。検索語は監査に残さない） | 403、422 |
| `GET /admin/legacy-authors` | – | 200 `{items:[{id,name,publicationState,confirmedAt,withdrawnAt,erased,linkedUserId,linkedDisplayName,contentCount}]}`（未確認が先頭。名前は管理者にだけ返す） | 403 |
| `POST /admin/legacy-authors/{id}/permit` | `{note(必須・200字以内)}` | 204（本人の公開許可を確認して記録。確認者・日時を保存。紐付けは変えない） | 403、404、409 `ERASED`、422 |
| `POST /admin/legacy-authors/{id}/withdraw` | – | 204（公開を止める。冪等） | 403、404 |
| `PUT /admin/legacy-authors/{id}/link` | `{userId}` | 204（ユーザーIDを明示して紐付ける。表示名では紐付けない。公開可否は変えない） | 403、404、409 `ERASED`、422 |
| `DELETE /admin/legacy-authors/{id}/link` | – | 204（紐付けを外す。公開可否は変えない） | 403、404 |
| `GET /inventory/items` | `q`（名前・カテゴリ・保管場所・説明）, `category`（名前）, `categoryId`, `available=true`（借りられる数が1以上。一部貸出中を含む）, `loaned=true`（貸出中の数が1以上。一部を含む）, `mine=true`（自分が借りている物だけ）, `sort`（`name`既定・`newest`・`available`＝借りられる数の多い順）, `limit`, `cursor`（件数のoffset。不透明な値として扱う） | 200 `{items:[{id,name,description,category,categoryId,location,mode,totalQuantity,outstanding,unitCount,available,photoMediaId,borrowedByMe}],nextCursor,categories,categoryList:[{id,name,sortOrder,itemCount,system}]}`（廃止した物品は含まない。`available`=数量管理は残数、個体管理は利用可能な個体数。`borrowedByMe`=自分の未返却数） | 400 |
| `GET /inventory/items/{id}` | – | 200 物品＋`images`（メディアID。先頭がメイン）＋`borrowedByMe`＋`units`（管理番号・状態・`mine`・貸出中なら借りた人の表示名と経過日数）＋`loans`（数量管理の貸出中。未返却数・経過日数） | 404 |
| `POST /inventory/items`（Admin） | `{name,description?,categoryId?（優先）,category?（名前。旧クライアント向け。無い名前は作成される。どちらも無ければ「その他」）,location?,mode:"quantity"\|"individual",totalQuantity?}` | 201 | 422 |
| `PATCH /inventory/items/{id}`（Admin） | `{name?,description?,categoryId?,category?,location?,mode?,totalQuantity?,reason?,archived?}`。総数の変更は`reason`必須・履歴に記録 | 200 | 409 `BELOW_OUTSTANDING`（貸出中の数量を下回る総数）・`HAS_OUTSTANDING`（貸出中の廃止）・`MODE_LOCKED`（貸出履歴/個体がある物品の方式変更） |
| `GET /inventory/categories` | – | 200 `{items:[{id,name,sortOrder,itemCount,system}]}`（並び順。初期は機材・書籍・その他。`system`=「その他」） | – |
| `POST /inventory/categories`（Admin） | `{name}`（30文字以内。末尾に追加。最大50件） | 201 | 409 `NAME_TAKEN`・`TOO_MANY`、422 |
| `PATCH /inventory/categories/{id}`（Admin） | `{name}`（物品のカテゴリ名も同期） | 200 | 404、409 `NAME_TAKEN`・`SYSTEM_CATEGORY`（「その他」は名前を変えられない）、422 |
| `PUT /inventory/categories/order`（Admin） | `{ids:[…]}`（全カテゴリを並べたい順に。過不足・重複は422） | 200 `{items}` | 422 |
| `DELETE /inventory/categories/{id}?moveTo=<ID>`（Admin） | 使われていなければそのまま削除。**使用中でも移し先の指定は不要**で、物品（廃止した物品を含む）は自動で「その他」（システムカテゴリ）へ移ってから削除される（`moveTo`は任意）。「その他」は削除できない | 204 | 404、409 `SYSTEM_CATEGORY`、422 |
| `POST /inventory/items/{id}/units`（Admin） | **廃止**（個体管理の廃止。UX-3） | 410 `UNITS_RETIRED` | 403 |
| `POST /inventory/loans` | `{itemId,quantity}`（個体指定は廃止）（借りた本人はセッションのユーザー。指定項目なし） | 201 `{id,itemId,unitId,quantity,borrowedAt,remaining}` | 409 `INSUFFICIENT_STOCK`・`UNIT_UNAVAILABLE`・`ARCHIVED`、422 |
| `POST /inventory/loans/{id}/returns` | `{quantity?, location?}`（省略=残りをすべて。**誰でも他人の貸出を返却できる**＝代理返却。部分返却可。`location`=返却場所・任意・50文字以内・改行不可。入力して現在の保管場所と違えば、物品の保管場所を更新する。記録・履歴・Discordの返却通知に含める） | 200 `{loanId,returned,outstanding}` | 409 `EXCEEDS_OUTSTANDING`（未返却数を超える）・`ALREADY_RETURNED`（二重返却）、404、422（返却場所が不正） |
| `GET /inventory/loans` | `q`（物品名・借りた人の表示名）, `mine=true`, `itemId`, `limit`, `cursor` | 200 `{items:[{id,itemId,itemName,assetTag,borrowerDisplayName,quantity(未返却),borrowedAt,elapsedDays,mine}],nextCursor}`（古い順） | 400 |
| `GET /inventory/history` | `itemId?`, `limit`, `cursor` | 200 `{items:[{id,kind:"loan"\|"return",itemId,itemName,assetTag,borrowerDisplayName,actorDisplayName,quantity,at}],nextCursor}`（新しい順。返却では**借りた人と返却した人が別に分かる**） | 400 |
| `POST /admin/inventory/corrections`（Admin/Owner） | ヘッダー`Idempotency-Key`（必須）、`{targetType:"loan"\|"return",targetId,kind:"adjust"\|"void",deltaQuantity?,reason}`。元記録は変更せず訂正イベントを追加し、有効数量へ反映（個体管理の貸出は`void`のみ） | 201 `{id,...,replayed:false,itemOutstanding,itemAvailable}`／同じキー・同じ内容の再送は200（`replayed:true`・二重適用なし） | 409 `CORRECTION_INVALID`（在庫が負・返却数が貸出数超過・数量が1未満）・`ALREADY_VOIDED`・`UNIT_UNAVAILABLE`、422 `IDEMPOTENCY_KEY_REUSED`（同じキーで内容が違う）・入力不正、400（キー不備）、403 |
| `POST /admin/users` | `{loginId,displayName}` | 201 `{user,url,expiresAt}`（`url`=`<APP_BASE_URL>/invite#token=…`、一度だけ） | 409 `LOGIN_ID_TAKEN`、422 |
| `POST /admin/users/{id}/invite-link` | – | 200 `{url,expiresAt}`（invitedのみ） | 409 `INVALID_STATE`・`CONFLICT` |
| `POST /admin/users/{id}/reset-link` | – | 200 `{url,expiresAt}`（activeのみ。管理者対象はOwnerのみ） | 403、409 |
| `PATCH /admin/users/{id}/status` | `{status:"disabled"\|"active"}` | 200 `{id,loginId,status}` | 409 `CANNOT_DISABLE_SELF`・`LAST_OWNER`、403 |
| `PUT /admin/users/{id}/editor-role` | `{enabled:bool}` | 200 `{id,loginId,roles}`（冪等。Admin/Owner） | 403、404、422 |
| `PUT /owner/users/{id}/admin-role` | `{enabled:bool}` | 200 `{id,loginId,roles}`（冪等。Ownerのみ。Owner権限は付与できない） | 403、404、422 |
| `POST /owner/transfers` | `{toUserId}` | 201 `{id,toUserId,status:"pending",expiresAt}`（有効期限24時間） | 403、409 `TRANSFER_PENDING`、422 `INVALID_TARGET`（自分・非active・既にOwner・存在しない） |
| `POST /owner/transfers/{id}/cancel` | – | 200（申請者のみ。承諾前） | 404（申請者以外）、409 `TRANSFER_NOT_PENDING`（処理済み/期限切れ） |
| `GET /owner/transfers/incoming` | – | 200 `{items:[{id,fromLoginId,fromDisplayName,expiresAt}]}`（自分宛の未処理・未失効） | 401 |
| `POST /owner/transfers/{id}/accept` | – | 200 `{roles}`（移譲先本人のみ。1トランザクションで入替、旧Ownerはadmin） | 404（移譲先以外）、409 `TRANSFER_NOT_PENDING`・`TRANSFER_INVALID` |

状態変更は`Origin`（または`Referer`）が許可オリジンと一致し、認証済みの場合は`X-CSRF-Token`（`/auth/me`・ログイン応答の`csrfToken`）が必要。Cookieは`HttpOnly; Secure; SameSite=Lax`（Secure時は`__Host-nu_session`）。

**注意:** リセット申請そのものを匿名APIで受け付ける必要はない。本人は運営者へ連絡し、AdminがURLを発行する。初期Ownerの作成と**緊急復旧（D05）は公開APIに設けず管理CLIのみ**。CLIは運用責任者の本人確認と明示承認の下でVPS上で実行し、GitHub Actionsのデプロイ手順から呼べない。実行時に対象のセッションを全失効し監査に残す。最後のOwnerを失う操作は、API・CLIとも拒否する。

## 2. メンバー・プロフィール

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| GET | `/members` | Member | 公開設定済み項目のみ返すメンバー一覧 |
| GET | `/members/{id}` | Member | 公開設定済みプロフィール、作品参加実績 |
| GET | `/me/profile` | Member | 自分の全登録プロフィール |
| PATCH | `/me/profile` | Member | 表示名（必須。空にできない）、自己紹介、学部等（任意）の編集 |
| PUT | `/me/profile/visibility` | Member | 項目ごとのメンバー内公開(private/members)を変更。初期値private。個人情報4項目は対象外 |
| GET/PUT | `/me/profile/public-credit-consent` | Member | インターネット向け公開クレジットの同意の確認・付与・撤回（メンバー内公開とは別）。撤回で公開表示を匿名化 |
| POST | `/me/profile/links` | Member | 任意URL追加 |
| PATCH | `/me/profile/links/{id}` | Member | URL・名称・表示順・公開設定変更 |
| DELETE | `/me/profile/links/{id}` | Member | リンク削除 |
| POST | `/me/devices` | Member | 個人所有機材を追加 |
| PATCH | `/me/devices/{id}` | Member | 機材情報を編集 |
| DELETE | `/me/devices/{id}` | Member | 個人所有機材を削除 |
| GET | `/admin/users/{id}/private-profile` | Admin | 個人情報を閲覧（監査対象） |
| DELETE | `/admin/users/{id}/private-profile` | Admin | 必要な個人情報を手動削除（確認・監査） |
| GET | `/admin/legacy-authors` | Admin | 既存記事の投稿者の確認一覧 |
| GET | `/admin/contents/published-search` | Admin | 公開中の版に語が含まれるコンテンツを探す（D08の確認用） |
| PUT | `/me/profile/avatar` | Member | アバターを設定 |
| DELETE | `/me/profile/avatar` | Member | アバターを外す |
| PUT | `/inventory/items/{id}/images` | Admin | 物品の画像を順序つきで置き換え（複数枚） |
| PUT | `/inventory/items/{id}/photo` | Admin | 物品の写真を設定 |
| DELETE | `/inventory/items/{id}/photo` | Admin | 物品の写真を外す |
| POST | `/admin/legacy-authors/{id}/permit` | Admin | 投稿者名の公開許可を確認して記録 |
| POST | `/admin/legacy-authors/{id}/withdraw` | Admin | 投稿者名の公開を止める |
| PUT | `/admin/legacy-authors/{id}/link` | Admin | 投稿者をユーザーIDで紐付ける |
| DELETE | `/admin/legacy-authors/{id}/link` | Admin | 紐付けを外す |

公開一覧ではDBの非公開列は返さない。公開許可のない機材スペック・外部リンクも除外する。本人も他人のprivate項目を取得できない。

## 3. 物品管理

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| GET | `/inventory/items` | Member | 一覧・検索・カテゴリ・利用可否 |
| GET | `/inventory/items/{id}` | Member | 詳細、個体状況、残数、現在の貸出状況 |
| GET | `/inventory/categories` | Member | カテゴリの一覧（並び順・使用中の物品数） |
| POST | `/inventory/categories` | Admin | カテゴリの追加 |
| PATCH | `/inventory/categories/{id}` | Admin | カテゴリの名称変更 |
| PUT | `/inventory/categories/order` | Admin | カテゴリの並び替え |
| DELETE | `/inventory/categories/{id}` | Admin | カテゴリの削除（使用中の物品は自動で「その他」へ移る。「その他」は不可） |
| POST | `/inventory/items` | Admin | 物品追加（mode/総数/写真/保管場所等） |
| PATCH | `/inventory/items/{id}` | Admin | 物品編集・数量調整（履歴保存） |
| POST | `/inventory/items/{id}/units` | Admin | 廃止（410） |
| POST | `/inventory/loans` | Member | 物品を借りる。数量または個体IDを指定 |
| POST | `/inventory/loans/{id}/returns` | Member | 貸出レコードに返却数量を記録。代理返却可 |
| GET | `/inventory/loans` | Member | 貸出中の一覧・経過日数、検索 |
| GET | `/inventory/history` | Member | 物品の貸出・返却履歴 |
| POST | `/admin/inventory/loans` | Admin / Owner | 貸出中の物品を借り手を指定して一括登録（`{loans:[{itemId,borrowerUserId,quantity}]}`、1〜100件）。全件を1トランザクションで検証し、1件でも不正・在庫不足なら全体を巻き戻す（422/409）。借り手は有効なメンバーのみ。Discord通知は送らず、監査ログ`inventory.loan_registered_by_admin`に残す。201 `{created}` |
| POST | `/admin/inventory/loans/{id}/reassign` | Admin / Owner | 貸出の借り手を変える（`{borrowerUserId,reason?}`）。追記専用のため元の貸出を取消し、同数量・同日時の新しい貸出を追加（1トランザクション）。一部でも返却済み・取消済みの貸出は409。通知なし |
| POST | `/admin/inventory/corrections` | Admin / Owner | 貸出・返却数量の訂正、誤登録の取消。`reason`必須、`Idempotency-Key`ヘッダー必須。訂正イベントを追加（元記録は不変）。在庫が負・返却数>貸出数になる訂正は409。同じキーの再送は同じ結果を返し二重適用しない |

`POST /inventory/loans` (数量管理の例):

```json
{
  "itemId": "uuid-of-item",
  "quantity": 2
}
```

`POST /inventory/loans/{id}/returns` (代理返却の例):

```json
{
  "quantity": 1
}
```

actor/borrower はクライアント入力を信用せず、セッションのユーザーIDから設定。代理返却時も`actor_user_id`だけが現在の操作者になる。貸出数不足・二重返却は `409 Conflict`。貸出経過日数は借用日時から表示時点で計算し、返却期限は持たない。

## 4. CMS（記事・作品）

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| GET | `/contents` | Member | 下書き・公開済み一覧（閲覧できるもののみ） |
| POST | `/contents` | Member | 記事/作品の下書き作成 |
| GET | `/contents/{id}` | 作者 / 共同編集者 / Editor/Admin/Owner | 下書き・編集履歴取得 |
| POST | `/contents/{id}/revisions` | 作者 / 共同編集者 / Editor/Admin/Owner | baseRevision指定で新しい版を保存 |
| PUT | `/contents/{id}/collaborators` | 作者 / Editor/Admin/Owner | 共同編集者を更新 |
| PUT | `/contents/{id}/contributors` | 作者 / 共同編集者 / Editor/Admin/Owner | 作品の制作メンバーと担当役割の登録（公開クレジット同意は変更不可・別API） |
| POST | `/contents/{id}/publish` | Editor/Admin/Owner | working revisionを公開版にする |
| POST | `/contents/{id}/unpublish` | Editor/Admin/Owner | 公開停止 |
| DELETE | `/contents/{id}` | 作者/Editor/Admin/Owner（公開中はEditor以上） | 記事・作品の削除（論理削除）。一覧・取得・公開API・画像の公開配信から消える。データ・版・画像は残り、slugは予約されたまま |
| GET | `/public/contents` | Public | 公開記事・作品一覧（下書きは除外） |
| GET | `/public/contents/{section}/{slug}` | Public | 公開済みの版だけ返す |

**P3-01aで実装した契約（暫定採用 DECISIONS P3-01-1/2）**

- `POST /contents`: `{type, section, slug, title, summary?, markdown, metadata?, date?}` → 201（版1）。slug重複は409 `SLUG_TAKEN`。入力不正・Markdown検査の違反は422（本文の内容は応答に含めない）。`metadata`は`category`・`excerpt`（誰でも）と`author`・`image`・`sourceId`・`sourceUrl`（Editor以上のみ。Memberは403）。
- `GET /contents`: `limit`（≤100）・`cursor`・`section`・`mine=true`。編集できる人（作者・共同編集者・Editor以上）には作業版の値、**それ以外には公開中のものの公開版の値だけ**。
- `GET /contents/{id}`（`?revision=N`で過去の版）: 作者・共同編集者・Editor以上。**関係が無い人は、存在しないIDと同じ404**。
- 画像（P3-02a）: 版の保存・作成に`coverMediaId`（アップロード済みの画像のid。省略は維持、`null`で消す）。本文のMarkdownの画像のURLは`/api/v1/public/media/`に22文字の`publicId`を続けた形（それだけ。クエリ・%エンコード・外部URLは422）。参照できるのは、存在し、無効化されておらず、(a)自分がアップロードした (b)そのコンテンツの過去の版が参照している (c)Editor以上、のどれか。違えば存在を区別しない同じ422。1つの版で100枚まで。版を作る全経路（制作メンバーの変更を含む）で画像参照は引き継がれる。公開の直前に、本文の画像と保存済みの参照の一致・無効化されていないことを再確認する（422）。版の表示に`coverMedia`。公開APIの項目に`coverUrl`。
- `POST /contents/{id}/revisions`: `baseRevision`必須。古ければ409 `REVISION_CONFLICT`（`current`に現在の作業版）。内容が同じなら200（版は増えない）。公開版は変わらない。
- `PUT /contents/{id}/collaborators`: `{userIds}`の全件置き換え（作者・Editor以上。共同編集者は403）。新しく加えられるのは有効なユーザーだけ。上限20。
- `PUT /contents/{id}/contributors`: `{baseRevision, contributors:[{userId, roleLabel}]}`。作品だけ。制作メンバーは**版ごと**で、変更は新しい版になる。停止・退会済みのユーザーも登録できる。公開クレジットの同意は変えない。
- 保存系（作成・版の保存・共同編集者・制作メンバー）は利用者ごとに1分60回まで（429）。

**P3-01bで実装した契約（暫定採用 DECISIONS P3-01-3）**

- `POST /contents/{id}/publish`: `{revisionNo}`必須（Editor以上。**存在確認の前に403**）。作業版と違えば409 `REVISION_CONFLICT`。公開の直前にMarkdownを再検査（422）。同じ版の再公開は200で何もしない。通知`content.published`をoutboxへ。
- `DELETE /contents/{id}`: 204。論理削除（`contents.archived_at`）。下書きだけなら作者・Editor以上、公開中ならEditor以上（403）。共同編集者は不可。削除済みは取得・保存・公開・公開APIとも404。復旧は運用者がDBで`archived_at`をNULLに戻す（[RUNBOOK](RUNBOOK.md)）。
- `GET /contents`: `type`（`article`|`project`。省略=混在）・`section`・`status`・`mine`・`q`、並びは**利用者に見せる日付の新しい順**（日付が無ければ更新日）、`cursor`は件数のoffset。
- `POST /contents/{id}/unpublish`: Editor以上。公開中でなければ200で何もしない。作業版・履歴は残る。
- `GET /public/contents`（`section`・`limit`≤100・`cursor`）: 匿名。**公開版だけ**。日付の新しい順（日付不明は最後）。`{items:[{type,section,slug,title,summary,author,metadata{category,excerpt,image},date{label,kind,sortDate,sortDateIsEstimated},coverUrl?}],nextCursor}`。投稿者名 `author` は配信時に公開許可から解決する（D14）。
- `GET /public/contents/{section}/{slug}`: 匿名。上記＋`markdown`と`contributors:[{displayName,roleLabel}]`。未公開・存在しないものは同じ404。制作メンバーの`displayName`は、公開クレジットに同意中のメンバーだけ表示名、それ以外は「匿名のメンバー」（ID・氏名は出さない。名前は版に保存せず配信ごとに解決）。強いETagと`Cache-Control: no-cache`（If-None-Matchで304）。認証情報で応答は変わらない。
- `GET /me/profile`・`GET /members/{id}`に`works`（制作実績: `{section,slug,title,roles[]}`）。本人には常に、他のメンバーには公開クレジットの同意が続いている間だけ。

編集保存例:

```json
{
  "baseRevision": 4,
  "title": "展示会に参加しました",
  "summary": "活動の紹介",
  "markdown": "## 展示内容\n...",
  "metadata": { "category": "Blog" },
  "date": { "label": "2026年11月", "kind": "month", "sortDate": "2026-11-01" }
}
```

保存時点で公開サイトの内容は変わらない。公開操作はDBの公開版ポインタを切り替える。公式サイトは次のリクエストで公開版を取得し、公開画像も公開中の版からの参照を条件に配信する。競合時は `409 Conflict` と現在のrevisionを返す。公開権限を持たないMemberがAPIを直接呼んでも `403 Forbidden`。

作品の下書き・公開権限は記事と同一（D01確定）。`date.kind`はday/month/range/unknown。`sortDate`は並び替え用で、`kind`がday以外のときは実際の日付として表示しない（`label`の原文を表示する）。

Markdownは許可リスト方式でサニタイズする。生のiframe/script/video HTMLは保存時に拒否または除去。埋め込みはYouTube URL（許可ホストと11桁動画ID）だけをアプリ側が動画IDからiframeを生成して表示し、他の動画サービスは通常の外部リンクとする（D10）。公開APIは公開クレジットを配信時に同意状態と結合し、撤回後は匿名表示にする（D08）。

## 5. メディア・通知・ダッシュボード

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| POST | `/media` | Member | 画像のアップロード（クエリ`purpose`が必須。**生のバイト列**。`Content-Type: image/jpeg|png|webp|application/octet-stream`）。`purpose`は`cms`・`avatar`・`inventory`（`inventory`はAdminのみ。P3-02b）。形式は**中身で判定**（JPEG・PNG・WebPのみ。SVG・GIF等は415）。上限10MiB（超過は読み切らず413）・各辺10,000px・2,000万画素（**デコード前に**拒否）・アニメーション不可。**検査→縮小（長辺2,560px。拡大しない）→向き補正→再エンコード**で、EXIF・GPS・ICC・末尾の付加データは残らない（出力はJPEG/PNG）。利用者ごとに1分20回・同時1件・1日200枚/200MiB（429）、空き容量不足は507、混雑は503＋`Retry-After`。201 `{id, publicId, publicUrl:"/api/v1/public/media/<publicId>", url:"/api/v1/media/<id>", width, height, mimeType, byteSize, purpose}`（保存先のパスは返さない。`publicUrl`は公開中の版が参照するまで匿名には配信されない） |
| GET | `/media/{id}` | アップロード者・参照するコンテンツの作者/共同編集者・Editor以上 | 認可つき配信。`Cache-Control: private, no-store`・`nosniff`・`CSP: sandbox`。権限が無い・存在しない・無効化済みは同じ404 |
| GET | `/media/by-public/{publicId}` | 同上 | 本文のURL（`publicId`）からの下書きプレビュー用の認可つき配信 |
| GET | `/public/media/{publicId}` | Public | **公開中の版が参照している画像だけ**（導出。公開停止で即座に404）。匿名・認証情報を見ない。強いETag・`Cache-Control: no-cache`・`CORP: cross-origin`。参照が無い・未公開・redacted・存在しないは同じ404 |
| GET | `/dashboard/feed` | Member | **未実装**（契約だけ。CMS公開・アプリ更新等のイベント。認可表にはアクションが定義済み。実装するときにテーブル`dashboard_events`のmigrationとあわせて作る） |
| GET | `/admin/notifications/settings` | Admin | イベント種別と通知先チャンネル一覧 |
| PUT | `/admin/notifications/settings/{eventType}` | Admin | `{enabled, discordChannelId?}`。ON/OFFと送信チャンネル変更（数字5〜25桁。空/nullで未設定＝送信せず待機）。未知の種別は404、入力不正は422。監査ログに変更の事実だけ残す |
| POST | `/admin/notifications/test` | Admin | `{discordChannelId}`のチャンネルへ接続テストを1通送る。200 `{ok:true}`／Bot未設定は503 `BOT_NOT_CONFIGURED`、Discordの拒否は502 `DISCORD_REJECTED`、上限は429 `DISCORD_RATE_LIMITED`、通信失敗は502 `DISCORD_UNAVAILABLE`、入力不正は422。応答にDiscordの本文・tokenを含めない |
| GET | `/admin/notifications/deliveries` | Admin | 通知の送信状況一覧（`status`=pending/sent/dead、`limit`≤100、新しい順。**本文は返さない**。種別・状態・試行回数・次回試行・失敗の要約） |
| POST | `/admin/notifications/deliveries/{id}/retry` | Admin | 送信に失敗して止まった(dead)通知だけを再送待ちに戻す。204／dead以外は409 `NOT_RETRYABLE` |
| GET | `/healthz` | Infra | 単純なLiveness |
| GET | `/readyz` | Infra | DB依存を含めたReadiness、公開範囲制限 |

## 6. API共通契約

- ページング: `limit`, `cursor`。検索: `q`, `category`, `status`など必要最低限。
- JSONエラー例:

```json
{
  "error": {
    "code": "INVENTORY_UNAVAILABLE",
    "message": "貸出可能な数量が不足しています",
    "requestId": "opaque-request-id"
  }
}
```

- HTTP: 400不正入力、401未認証、403権限なし、404存在しない/存在を秘匿、409競合・在庫不足、422妥当性エラー、429レート制限、500内部エラー。
- DB更新APIには監査ログを書き、外部イベント通知は同一トランザクションでoutboxへ記録。
- 書き込みはCSRF対策、Origin検証、入力検証、長さ制限、適切なレート制限。
- メディア/認証token/機微プロフィールのレスポンスに`Cache-Control: no-store`を適用。
- APIスキーマの実装にはOpenAPIを推奨。エージェントはAPI契約の変更とテストを同じPRで行う。

## 6. 会計（支出申請・予算。第3フェーズ）

設計は [design/phase3-accounting.md](design/phase3-accounting.md)、金額・状態遷移・集計の規則は `services/api/internal/expense`。金額はすべて整数円。

| Method | Path | 権限 | 動作 |
|---|---|---|---|
| GET | `/expense/meta` | Member | 年度・カテゴリ・規則・作品/イベントの一覧（申請フォーム用） |
| POST | `/expense/years` | Admin | 年度の作成（期間・使用可能額） |
| PUT | `/expense/years/{id}/budget` | Admin | 年度の使用可能額とカテゴリ別予算枠の設定 |
| POST | `/expense/projects` | Member | 作品・イベントの登録（支出の紐付け先） |
| PATCH | `/expense/projects/{id}` | Admin | 作品・イベントの編集・状態変更 |
| GET | `/expense/projects/{id}` | Member | 作品・イベントの詳細: 紐付いた記事・作品（下書きを含む。内部の情報）・制作メンバー・使っているアセット・購入した物品。**`spending`・`requests`（金額・購入申請）は管理者と関係者（登録者・記事/作品の作成者/共同編集者/制作メンバー・アセットの利用者）だけ**（`canSeeSpending`）。公開サイトには一切出ない |
| POST | `/expense/rules` | Admin | 会計規則の追加 |
| PATCH | `/expense/rules/{id}` | Admin | 会計規則の編集・無効化 |
| GET | `/expense/requests` | Member（自分の申請）／Admin（`scope=all`で全件） | 支出申請の一覧 |
| POST | `/expense/requests` | Member | 支出申請（下書き）の作成 |
| GET | `/expense/requests/{id}` | 申請者本人／Admin | 申請の詳細と履歴 |
| PATCH | `/expense/requests/{id}` | 申請者本人（下書き・差し戻し中のみ） | 申請内容の編集（金額はサーバーが再計算） |
| POST | `/expense/requests/{id}/transition` | Member（遷移ごとに申請者本人／Admin。自分の申請の承認・確認・精算は不可） | 申請・承認・差し戻し・却下・購入報告・取り消し・精算 |
| GET | `/expense/summary` | Admin | 年度の予算集計（予算ダッシュボード） |
| GET | `/expense/legacy-buyers` | Admin | 台帳の購入者名ごとの件数・金額・未精算・紐付けの状態と、メンバーの候補 |
| POST | `/expense/legacy-buyers/link` | Admin | 購入者名のすべての購入履歴を、メンバーに一括で紐付ける（別名を記録） |
| POST | `/expense/legacy-buyers/unlink` | Admin | 購入者名の紐付けを解除する（取り違えの訂正） |
| GET | `/expense/unsettled` | Admin | 購入者別の未精算（紐付け済み・未紐付け・停止中のアカウントを含む） |
| POST | `/expense/imports` | Admin | 取り込みジョブの開始（台帳のCSV・商品情報・画像の補完（kind=item_images）。dry_run／apply／auto） |
| GET | `/expense/imports` | Admin | 取り込みジョブの一覧 |
| GET | `/expense/imports/{id}` | Admin | 取り込みジョブの状態と結果 |
| GET | `/expense/integrity` | Admin | 整合性のチェックの結果（開いている問題・最後の実行） |
| POST | `/expense/integrity/run` | Admin | 整合性のチェックを今すぐ実行（読み取りだけ） |
| PATCH | `/expense/years/{id}/transfer-policy` | Admin | 予算振替の上限（％）と基準の変更（大学の解釈が確定したときに変える。監査ログに残る） |
| PUT | `/expense/requests/{id}/image` | 申請者本人／Admin | 商品画像の保存（`sourceUrl`をサーバーがSSRF対策つきで取得し、既存の画像処理を通したコピーを保存。出典`pageUrl`と利用条件の扱い`note`を記録） |
| DELETE | `/expense/requests/{id}/image` | 申請者本人／Admin | 商品画像の紐付けを外す |
| POST | `/expense/requests/{id}/classify` | Admin | 購入品の分類（inventory／digital_asset／expense_only）と、登録の準備（`plan`）を決める。承認時の「物品管理に追加しますか？」 |
| POST | `/expense/requests/{id}/register-inventory` | Admin | 受領を確認して物品管理に登録（新規作成／既存の物品へ数量を追加。二重登録なし） |
| POST | `/expense/requests/{id}/register-asset` | Admin | 購入申請からデジタルアセットとして登録（二重登録なし） |
| GET | `/assets` | Member | デジタルアセット・ソフトウェア・ライセンスの一覧（秘密は保存・表示しない）。カード用に`usageScope`・`seatsRemaining`・`buyer`・`manager`（アイコン・名前）・`members`（先頭6人）・`projects`を含む |
| POST | `/assets` | Admin | デジタルアセットの登録（申請と関係なく）。`usageScope`（`unconfirmed`既定／`org_shared`／`seat_limited`（seats必須）／`named_members`／`project_only`（`scopeProjectId`必須））を指定できる |
| GET | `/assets/{id}` | Member | デジタルアセットの詳細（利用者・使っている制作） |
| PATCH | `/assets/{id}` | Admin | デジタルアセットの編集 |
| PUT | `/assets/{id}/users` | Admin | 利用者と使っている制作（作品・イベント）の設定。利用可能人数を超えると422 |
| POST | `/assets/{id}/assign-members` | Admin | `{all:true}`（有効なメンバー全員）または`{userIds:[…]}`を**追加で**一括割り当て（外さない・二度目は追加なし）。利用形態が`unconfirmed`なら409 `LICENSE_UNCONFIRMED`、席数を超えるなら422 `SEATS_EXCEEDED`（何も変えない）。作品限定は対象の作品に紐付く |
| PATCH | `/assets/{id}/buyer` | Admin | `{buyerUserId?,buyerName?,managerUserId?,note}`。購入者・管理担当者の変更（指定した項目だけ。`""`で解除。**理由`note`必須**・変更なしは409）。申請に紐付くアセットは申請と同じ変更を行う。履歴は`asset_change_history`（追記のみ）。`buyerUserId:""`（アカウントを外し台帳の表記にする）は、申請に紐付かないアセットと既存台帳から取り込んだ申請だけ |
| PATCH | `/expense/requests/{id}/buyer` | Admin | 同上（実際の購入者`requester_id`と現在の管理担当者`manager_id`。`expense_history`に`change_buyer`、紐付くアセットにも反映、承認以降は台帳へ再同期） |
| POST | `/expense/years/{id}/transfers` | Admin | 予算振替（カテゴリ間で予算を移す。上限は当初予算の30%を暫定。超える場合は確認つき。履歴に残る） |
| GET | `/expense/years/{id}/transfers` | Admin | 予算振替の履歴 |
| POST | `/expense/requests/{id}/paper-receipt` | 申請者本人 | 紙の領収書を管理者に直接渡す、と申告する（購入報告後） |
| POST | `/expense/requests/{id}/paper-receipt/received` | Admin（自分の申請は不可） | 紙の領収書の原本を受領したと記録する（確認待ちになる） |
| POST | `/expense/requests/{id}/assist` | 申請者本人（下書き・差し戻し中のみ） | ぬるとの対話で申請の下書きを整える（AIが使えるのは下書きの更新だけ） |
| GET | `/expense/sync` | Admin | 台帳（Google Sheets）への同期の状態（モード・件数・止まっているもの・直近の履歴） |
| POST | `/expense/sync/{id}/retry` | Admin | 競合・失敗で止まった同期の再試行（{id}は申請ID） |
| POST | `/expense/product-info` | Member | 商品URLから、商品名・価格・画像などを読み取る（SSRF対策つき。読めない項目は空） |
| GET | `/expense/product-image` | Member | 商品画像の取得（`?url=`。サーバーが同じ制限で取得して中継） |
| POST | `/expense/requests/{id}/receipts` | 申請者本人 | 領収書のアップロード（multipart `file`、差し替えは`replaces`）。Google Driveへ原本のまま保存し、成功したときだけ「提出済み」にする |
| GET | `/expense/requests/{id}/receipts` | 申請者本人／Admin | 領収書の一覧（状態・提出日時・確認のメモ） |
| POST | `/expense/requests/{id}/receipts/decision` | Admin（自分の申請は不可） | 領収書の確認（`verified`）・不備による差し戻し（`rejected`。理由必須） |
| GET | `/expense/receipts/{id}/file` | 申請者本人／Admin | 領収書の原本の取得（APIがDriveから中継。Driveのリンクは渡さない） |

- `POST /expense/requests` `{fiscalYearId?, kind, purposeKind, categoryId?, projectId?, title, vendor, url, quantity, unitPriceYen, shippingYen, discountYen, reason, receiptConfirmed}` → 201 申請（状態`draft`）。合計（`plannedTotalYen`）は**サーバーが数量×単価＋送料−割引で計算**し、リクエストの合計値は受け取らない。`quantity`は必須（1〜10000）。`fiscalYearId`を省略すると今日を含む年度。422: 金額・URL・項目の不正。
- `POST /expense/requests/{id}/transition` `{to, note?, actualYen?, purchasedOn?}`: `to`は`submitted`（申請・再申請）・`approved`・`returned`・`rejected`（`note`必須）・`purchased`（購入報告。`actualYen`と`purchasedOn`必須。実額が予定額＋max(10%,3,000円)を超えると`submitted`へ戻り`reapprovalNeeded`）・`cancelled`・`settled`。**自分の申請は、管理者でも承認・確認・精算できない**（403）。申請時は、件名・理由・カテゴリ・領収書が発行されることの確認が必須（作品制作・イベントは作品/イベントの紐付けも必須）で、満たさないと422。`receipt_submitted`・`receipt_verified`への遷移は領収書のアップロード（P5）が必要で、現在は409 `RECEIPT_REQUIRED`。409 `INVALID_TRANSITION`・`VERSION`。
- `GET /expense/summary?fiscalYearId=` → 使用可能額・購入済額・購入予定額・未承認申請額・残額・予定反映後残額・未精算額・未配分予算・領収書未提出/確認待ち/精算待ちの件数・カテゴリ別・作品/イベント別（二重計上なし。定義は設計書§5）。
- 通知: 申請の状態遷移は、同じトランザクションで通知（`expense.requested|approved|declined|purchased|settled`）をoutboxへ積む。承認で予算を超えると`expense.budget_warning`。本文に購入理由・URL・支払先は入れない。通知先は管理者が通知設定で決める（`GET/PUT /admin/notifications/settings`）。
- 領収書: `POST /expense/requests/{id}/receipts`は申請者本人が、購入報告後（`purchased`・`receipt_submitted`・`receipt_verified`）に使う。**10MiBまで。PDF・JPEG・PNG・WebP・HEICだけ**（先頭のバイト列で判定し、送られたContent-Typeは信用しない）。同じ内容（SHA-256）の二重提出は409 `DUPLICATE`。原本はGoogle Driveの`年度/月/カテゴリ`フォルダに、`購入日_申請番号_連番.拡張子`の名前で保存する（氏名・商品名を含めない）。**Driveへの保存に失敗したら502 `DRIVE_FAILED`で何も変えない**（再試行できる）。認証情報が未設定なら503 `GOOGLE_NOT_CONFIGURED`、認可が失効していれば502で再認可を促す。領収書は削除できず、差し替えは旧ファイルを`superseded`で残す（再確認が必要）。確認（`decision`）は管理者が行い、**自分の申請は確認できない**（403）。通知`expense.receipt_submitted`・`expense.receipt_decided`をoutboxへ。
- 商品情報: `POST /expense/product-info` `{url}` → 200 `{product:{title,siteName,brand,imageUrl,description,priceYen,priceRaw,currency,sku,sources},hints:[{ruleId,name,description}],finalUrl}`。**読めた項目だけ**を返し、価格が取れない・外貨のときは`priceYen`をnullにする（推測しない）。`hints`は有効な規則（AIの注意喚起）のキーワードに当たった場合の**注意喚起**で、可否の判断ではない。SSRF対策: http/httpsのみ・80/443のみ・接続時にIPを検査（内部・メタデータ・リダイレクト先も）・2MiB・8秒・Cookie/認証なし。422 `FORBIDDEN_URL`・`BAD_URL`、502 `FETCH_FAILED`（読めなかった。手動で入力）、429（1分5回・1日30回）。ログインや403/429を返すサイトは回避しない。
- `GET /expense/product-image?url=`: 同じ制限で画像（JPEG・PNG・WebP・GIF。マジックバイトで確認・2MiB）を取得して返す（`nosniff`・CSP sandbox）。取得した画像のDBへの保存は物品化（P6）のときに既存の画像処理を通す。
- 台帳の同期: `GET /expense/sync` → `{mode, counts:{pending,done,conflict,dead}, stuck:[{number,status,attempts,lastError,updatedAt}], log:[{at,number,mode,action,detail}]}`（`mode`は`SHEETS_SYNC_MODE`）。`POST /expense/sync/{id}/retry`は`conflict`・`dead`を`pending`に戻す（手編集との競合は、シート側を直す・または元に戻してから再試行する）。同期は承認以降の申請だけを、申請ID（N列）で行を探して反映する。競合・失敗は通知`expense.sync_failed`。設計は design/phase3-accounting.md §19。
- AI補助: `POST /expense/requests/{id}/assist` `{messages:[{role:"user"|"assistant",text}], product?:{title,siteName,brand,description,priceRaw,currency,url}}` → 200 `{reply, changed:[項目名], notes:[…], hints:[{ruleId,name,description}], draft:<申請>}`。`messages`は最大12件・各2000文字・合計8000文字で、最後は`user`。`product`は商品情報の読み取り結果（**信頼できないデータ**として扱う）。**AIが使えるのは`update_draft`だけ**（件名・購入先・URL・数量・単価・送料・割引・理由・目的の区分・カテゴリ名・作品/イベント名。申請の確定・承認・領収書の確認・金額の合計の指定はできない）。値は申請の入力と同じ検査（不正なら更新せず`notes`で知らせる）。会話の内容はサーバーに保存しない（使用量だけ`expense_ai_usage`）。**キー未設定・合算の予算が90%以上・ぬるがクレジット切れ・会計のAI補助だけの月額（既定$10）超過は503**、利用者ごとに1日30回・1分6回（429）、実Claude APIはテストで呼ばない。
- 分類と登録: `GET /expense/requests/{id}`は管理者にだけ`classification:{classification,suggestion:{kind,confidence,rule},registerPlan,linkedItemId,assetId,duplicates:[{itemId,name}]}`を返す。**`suggestion`はキーワードの規則による提案で確定ではない**（判断できないときは`kind`が空）。`duplicates`は既存の物品との名前の類似（自動では結び付けない）。`POST .../classify` `{kind,plan?:{name,categoryId,quantity,location,description}}`で分類と**登録の準備**（承認時に決める）を保存。`POST .../register-inventory` `{received:true,existingItemId?,name?,categoryId?,quantity?,location?,description?}`は、**購入報告の後・`received:true`（実物の受領を確認）**のときだけ登録できる（準備の内容が既定。`existingItemId`があれば既存の物品（数量管理）へ数量を追加し、無ければ新しい物品（数量管理）を作る）。**1つの申請から二重に登録しない**（409 `ALREADY_REGISTERED`）。個体管理の物品への追加は409 `NOT_QUANTITY_MODE`。`POST .../register-asset` `{received:true,kind?,licenseType?,seats?,expiresOn?,...}`も同様（ライセンス形態を確認できなければ`unknown`のまま）。
- デジタルアセット（`/assets`）: 名前・種類（asset/software/subscription/other）・購入元・URL・ライセンス形態（perpetual/subscription/personal/team/seat/unknown）・利用可能人数・購入日・金額・契約期限・自動更新・購入者・関連する申請・備考。**ライセンスキー・パスワードは保存しない**。一覧はメンバーに見えるが、アセットのファイル自体の配布ではない。
- 予算振替: `POST /expense/years/{id}/transfers` `{fromCategoryId,toCategoryId,amountYen,reason,confirmOverLimit?}` → 201 `{id,amountYen,overLimit,limitYen,transferredOutYen,fromBudgetYen,toBudgetYen}`。**上限（暫定）: 振替元がその年度に渡した合計が、振替元の当初予算の`transferLimitPct`％（既定30）以内**。超える場合は422 `TRANSFER_LIMIT`（計算の内訳つき）。制度上問題ないと確認した管理者が`confirmOverLimit:true`を付けたときだけ実施し、履歴に`overLimitConfirmed`で残る。振替元の予算枠を超える金額は422 `INSUFFICIENT_BUDGET`。予算枠の合計は変わらない。振替は削除できない（追記のみ）。年度の予算枠を`PUT .../budget`で再設定すると、当初予算が更新され、現在の予算枠は「当初予算＋振替の受け取り−渡し」で再計算される。
- `GET /expense/summary`の追加項目: `byStatus{submittedYen,approvedYen,purchasedYen,settledYen}`（申請中・承認済み・購入済み（未精算）・精算済み。二重計上なし）、`categories[{id,name,initialYen,budgetYen,purchasedYen,scheduledYen,unapprovedYen,remainingYen,afterScheduledYen,usedRate}]`（予算枠のないカテゴリの支出も「予算外」として出る）、`monthly[{month,amountYen,count}]`（購入済み以降の実額。購入日のJST月）、`transfers`（予算振替の履歴）、`recent`（最近の申請10件）、`transferLimitPct`。
- 紙の領収書: 申請者は購入報告後に`POST .../paper-receipt`で「紙で提出する」と申告できる（画面の案内:「紙の領収書は管理者に直接お渡しください。」）。管理者が原本を受領したら`POST .../paper-receipt/received`（自分の申請は403）。受領すると申請は確認待ち（`receipt_submitted`）になり、`receipts/decision`で確認（`verified`）・不備の差し戻し（`rejected`＝紙は再提出待ちに戻る）。申請の`paperReceipt`は`""`/`promised`/`received`。**領収書が未提出（電子のDrive保存も紙の受領もない）のまま精算にはできない**（精算は確認済みからだけ）。
- 整合性のチェック: `GET /expense/integrity` → `{issues:[{id,kind,refId,detail,firstSeen}],lastRunAt,receiptsChecked,driveChecked,driveConfigured}`。種類: `receipt_missing_in_drive`（提出済み・確認済みの領収書のファイルがDriveに無い・ゴミ箱）／`verified_without_receipt`（確認済み・精算済みなのに有効な領収書も紙の受領も無い）／`sync_stuck`（台帳の同期が止まっている）／`receipt_pending_long`（購入報告から領収書が未提出のまま長い。`EXPENSE_RECEIPT_PENDING_DAYS`が1以上のときだけ）。`POST /expense/integrity/run`で今すぐ実行。定期（6時間ごと）にも実行し、**新しい問題は管理者へ通知**（`expense.integrity`）、解消した問題は自動で閉じる。**読み取りだけで、勝手に直さない**。Driveへの問い合わせが失敗した回は「存在しない」と判断しない（誤検知しない）。デジタルアセットの契約期限は、30日・14日・7日以内になったときと期限を過ぎたときに、管理者へ通知（`asset.expiring`。段階ごとに1回）。
- 商品画像: 申請の`imageMediaId`（保存したコピー。`/media/{id}`で表示）・`imageSourceUrl`（出典のページ）・`imageNote`（利用条件の扱い）。**元のサイトに直接つながず、サーバーが取得して保存する**（画像のURLが内部アドレスなら422）。申請者・管理者が後から差し替え・削除できる。画像の保存先（`MEDIA_DIR`）が未設定なら503。デジタルアセットにも`image*`・`enrichment_status`（identified=確認済み／provisional=暫定）がある。
- 予算振替の上限の設定: `PATCH /expense/years/{id}/transfer-policy` `{pct, basis}`。`basis`は`initial_outflow`（既定。渡した合計 ≤ 当初予算の○％）・`current_outflow`（渡した合計 ≤ 現在の予算枠の○％）・`per_transfer`（1回 ≤ 当初予算の○％）。`GET /expense/summary`の`transferLimitPct`・`transferLimitBasis`で確認。
- 購入者の紐付け: `GET /expense/legacy-buyers` → `{buyers:[{name,linked,linkedUserId,count,purchasedYen,unsettledYen,candidates:[メンバー]}],members:[{id,loginId,displayName,status}]}`。`POST /expense/legacy-buyers/link {name,userId}`は、その購入者名の**未紐付けの購入履歴をすべて一括で**メンバーに紐付け、別名（`buyer_aliases`）を記録する（次の取り込みでも自動で使う）。`.../unlink {name}`で解除（購入履歴は購入者名のまま残る）。**未紐付けの購入履歴も、予算・支出・未精算の集計に含まれる**。履歴（`link_buyer`・`unlink_buyer`）と監査ログに残る。`GET /expense/unsettled`は購入者別の未精算（未紐付け・停止中のアカウント（卒業・退団）を含む）。
- 取り込みジョブ: `POST /expense/imports {kind:"ledger"|"enrichment", mode:"dry_run"|"apply"|"auto", csv?, year?, skipBlankStatus?, expectPurchasedYen?}` → 202 `{id}`（バックグラウンドで実行。同時に1つ。409 `BUSY`）。`ledger`は支出管理シートのCSV（**元のシートには書き込まない**）、`enrichment`は同梱の商品情報の調査結果（画像の取得に外向き通信と`MEDIA_DIR`が必要）。`apply`は**同じ入力のdry-runが24時間以内に問題なく完了**しているときだけ（409 `DRY_RUN_REQUIRED`）。`auto`はdry-runして、**重大な問題（金額の不整合・年度/カテゴリが無い・期待する購入済額と違う等）が無ければそのまま反映**し、あれば反映せず`held`（保留）にする。`GET /expense/imports/{id}`で`status`（running・done・held・failed）と`report`（件数・金額・問題・未確認フラグ別の件数）を確認する。再実行しても重複しない。
