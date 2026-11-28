# 会計機能（予算・支出・領収書・台帳）— 運用と引き継ぎの入口

2026-11-29（第3フェーズ）。**この文書は、会計担当者・後任が運用するための入口**。仕様の詳細・経緯は [design/phase3-accounting.md](design/phase3-accounting.md)、判断は [DECISIONS](DECISIONS.md) の ACC-1〜4、API は [API.md §6](API.md)、認可は [AUTHZ](AUTHZ.md)、データは [DATABASE](DATABASE.md)。

## 1. 何ができるか（現在の状態）

| 機能 | 状態 | 場所 |
|---|---|---|
| 支出申請（購入・交通費・その他）、承認・差し戻し・却下、購入報告、精算 | **API実装済み・テスト済み** | `services/api/internal/api/expense*.go`・`internal/expense`（金額・状態遷移・集計の規則） |
| 予算（年度・使用可能額・カテゴリ別予算枠）と集計（二重計上なし） | API実装済み | `GET /expense/summary` |
| 作品・イベントの紐付け（`projects`）、大学・団体の規則（`expense_rules`） | API実装済み | `POST/PATCH /expense/projects・rules` |
| 領収書のGoogle Drive保存・確認・差し替え（原本はDrive。削除不可） | API実装済み（**実Driveは未接続のまま。偽物でテスト**） | `internal/gdrive`・`expense_receipts` |
| 商品URLの読み取り（SSRF対策つき） | API実装済み | `internal/safefetch`・`POST /expense/product-info` |
| Discord通知（申請・承認・差し戻し/却下・購入報告・精算・領収書・予算超過・同期の競合） | 実装済み（**通知先チャンネルは管理者が設定**） | 管理画面の「通知」 |
| Google Sheets（既存の会計台帳）への同期 | 実装済み・**既定オフ**（off/dry-run/on） | `internal/sheetsync`・`GET /expense/sync` |
| 既存の支出管理シートの取り込み | 実装済み（dry-run既定。**本番への適用は未実施**） | `nuctl import-expense-sheet` |
| 管理画面（申請フォーム・一覧・詳細・領収書・承認・予算ダッシュボード・設定） | **実装済み（#211）**。台帳の同期の状態画面とAI対話の画面は未実装 | `apps/admin/app/expense/**` |
| ぬるとの対話による申請の下書き補助（AI） | **API実装済み・既定は無効**（下書きを更新する限定ツールだけ。実Claude APIはテストで呼ばない。**`EXPENSE_AI_API_KEY`と`EXPENSE_AI_MONTHLY_LIMIT_USD`の登録で有効化**＝運用責任者。対話の画面は未実装） | design §7・§20 |
| 物品・アセット・ライセンス・交通費の管理（物品化の重複防止を含む） | **未実装**（設計済み） | design §8・§15.4 |
| ダッシュボードの作品・イベント別の詳細、年度の切り替え画面 | UI（#211）で一部 | – |

## 2. 流れ（利用者から見える形）

申請者: 下書きを作る → **目的の区分と作品・イベントを選ぶ**（作品制作・イベントは必須）→ 商品URLを読み取る（任意）→ 購入理由を書く → **領収書が発行されることを確認**（必須。発行されない支出は大学の規則で認められない）→ 申請する。
管理者: 申請を確認（残り予算・理由・紐付け先・規則の注意喚起）→ 承認／差し戻し／却下（理由必須）。**自分の申請は承認できない**。
申請者: 購入したら購入報告（実額・購入日。**予定額を大きく超える（+max(10%,3,000円)）と再承認**）→ 領収書をアップロード（**Driveに保存できて初めて「提出済み」**）。
管理者: 領収書を確認（不備は理由つきで差し戻し）→ 精算。**確認・精算も自分の申請はできない**。

内部の状態名（draft・submitted…）は利用者に見せない。「次にやること」だけを見せる（`nextAction`）。

## 3. 方針（変えないこと）

- **nu_digitalは、作品・イベントを起点に予算を使う**。「予算があるから」「念のため」「年度末までの消化」を理由にしない。UI・AIの補助も、消化を促す表現を入れない（消化率は参考値）。技術書・専門書は必要になったときに申請する。
- **会計記録は削除・改変できない**（申請・履歴・領収書・同期履歴はDBのトリガーで拒否）。訂正は履歴を残して行う。領収書の保存期間・恒久削除は、**大学の規則を確認するまで決めない**。
- **領収書の原本はVPSに恒久保存しない**（Google Driveが原本）。Driveは公式アカウント（リンク共有は使わない。閲覧はAPIが中継し、申請者本人と管理者だけ）。
- 認証情報は**VPSの`.env`にだけ**（GitHub・ログ・チャットに出さない）。AIの判断だけで承認・申請の確定・精算はしない。
- 大学の規則（確認済み）: 領収書が発行されない支出／通常個人で備えるべきもの／通信費／飲食は不可。保存期間・30万円超の詳細見積書の要件・提出期限は**未確認**（`expense_rules`に後から追加できる。推測の既定値は持たない）。

## 4. 運用の手順

### 4.1 年度の更新（毎年4月）
1. 管理画面「設定」（またはAPI `POST /expense/years`）で新しい年度（例: `2027年度` 2027-04-01〜2028-03-31）と使用可能額を作る。2. カテゴリ別予算枠を設定（`PUT /expense/years/{id}/budget`）。3. 新年度の最初の申請から、今日を含む年度が自動で選ばれる。過去年度のデータはそのまま残り、年度を切り替えて見られる。4. Driveのフォルダ（`年度/月/カテゴリ`）は、領収書が提出されたときに自動で作られる。**手作業は不要**。

### 4.2 通知先の設定
管理画面「通知」で、会計の各イベント（申請・承認・差し戻し/却下・購入報告・精算・領収書・予算超過・同期の競合）の送信先Discordチャンネルを設定する。未設定の間は送られず待機する（設定後に送られる）。

### 4.3 Google連携（Drive・Sheets）
- 初回の認可: [design/phase3-accounting.md §13](design/phase3-accounting.md)（`scripts/google-auth.sh`。秘密は画面に出ず0600のファイルに保存→VPSの`.env`へ）。環境変数: `GOOGLE_OAUTH_CLIENT_ID`・`GOOGLE_OAUTH_CLIENT_SECRET`・`GOOGLE_OAUTH_REFRESH_TOKEN`・`DRIVE_RECEIPTS_ROOT_FOLDER_ID`・`SHEETS_LEDGER_ID`・`SHEETS_LEDGER_TAB`・`SHEETS_SYNC_MODE`（`.env.production.example`）。
- **失効したとき**（領収書の提出が「Googleとの連携が失効しています」で止まる）: Googleアカウントの「サードパーティによるアクセス」でアプリを削除→`scripts/google-auth.sh`をやり直す→`.env`の`GOOGLE_OAUTH_REFRESH_TOKEN`を更新→APIを再起動。OAuth同意画面が「本番」であること（「テスト」だと7日で失効）。
- 公式アカウントは**2段階認証**を有効にし、回復用の連絡先を後任に引き継げる形にしておく（アカウントが単一障害点）。

### 4.4 台帳（Google Sheets）への同期
[design §19](design/phase3-accounting.md)。既定は`off`。`dry-run`で履歴だけ確認→`on`。**本番のシートで有効にする前に**: テスト用コピーで確認／集計範囲（2〜99行→十分な範囲）の修正と、N列「申請ID」の追加を運用責任者が承認。止まった同期は管理画面（または`GET /expense/sync`）で確認し、競合はシート側を直して再試行（`POST /expense/sync/{申請ID}/retry`）。

### 4.5 既存シートの取り込み
[design §15](design/phase3-accounting.md)。`nuctl import-expense-sheet --csv … --as <Admin> --year <年度> [--buyers …] [--skip-blank-status]`でdry-run→合計をシートの正しい合計と突き合わせ→バックアップ確認→`--apply`。**元のシートは変更しない**。取り込み後、未確認フラグ（承認・領収書の確認・目的・購入日など）を管理者が補う。

### 4.6 バックアップ・復旧
会計のテーブルは既存のDBバックアップ（毎日03:00・7世代・[RUNBOOK §9](RUNBOOK.md)）に含まれる。**領収書の原本はGoogle Drive**（DBのバックアップには含まれない。Driveのファイルを削除しない。DBの`expense_receipts`に`drive_file_id`がある）。復元後は、領収書の`drive_file_id`がDriveに存在するかを確認する（整合性チェックの自動化は未実装。`gdrive.Exists`は実装済み）。VPS外バックアップは当面なし（既知の制約）。

### 4.7 障害対応
| 症状 | 原因の候補 | 対応 |
|---|---|---|
| 領収書のアップロードが502 | Drive障害・認可の失効 | 時間をおいて再試行。失効なら4.3 |
| 領収書のアップロードが503 | Googleの環境変数が未設定 | `.env`を確認 |
| 通知が来ない | 通知先チャンネル未設定・`DISCORD_BOT_TOKEN`未設定 | 管理画面「通知」・[RUNBOOK §7](RUNBOOK.md) |
| 台帳の同期が止まる（conflict/dead） | 手編集・シート側の変更・API制限 | 4.4 |
| 申請が「今日を含む年度がありません」 | 年度が未作成 | 4.1 |

## 5. 会計担当者の引き継ぎ
1. この文書・[design/phase3-accounting.md](design/phase3-accounting.md)・[RUNBOOK §12](RUNBOOK.md)を読む。2. 管理者（Admin）ロールを付与（[AUTHZ](AUTHZ.md)）。3. 公式Googleアカウントの権限（2段階認証・回復用連絡先）を引き継ぐ。4. 未確認の大学規則（保存期間・30万円超の見積書・提出期限）を確認し、`expense_rules`に追加。5. Drive・台帳・DBの対応（領収書のファイルID・申請番号）を一度突き合わせる。6. 年度更新（4.1）の手順を実際にやってみる（テスト用の年度で）。
