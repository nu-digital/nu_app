# 実装用の小さい作業単位

[TASKS](TASKS.md) のPhaseは維持する。以下のIDは分割案でありGitHub Issue番号ではない。Issue作成後は実番号を併記し、完了は実PRと検証結果に基づいて更新する。

**進捗サマリー（2026-11-28。実PR・CI・本番の実態で照合）:** **P0〜P4は完了し、公式サイト・内部ポータルは2026-11-26から本番稼働中**（VPS構築・DNS・TLS・自動デプロイ・初期Owner・既存記事67件の取り込みまで。記録は[RUNBOOK](RUNBOOK.md)・[HISTORY](HISTORY.md)）。**ぬる（AIメンバー）は P1〜P3・リマインダー・内省まで実装し、2026-11-28に本番で有効化**（運用前の独立レビューの指摘を修正済み。[NUL_OVERVIEW](NUL_OVERVIEW.md)・[NUL_LAUNCH](NUL_LAUNCH.md)）。以下の表の「依存」列は、当初の分割案の依存関係（履歴）。完了の根拠は各行のPR番号とGitHub。開いているPRはDependabot #3・#4のみ。

## 今後の予定と課題（2026-11-28）

- **UI/UX大改善（2026-11-28〜。[計画と進捗](design/ui-overhaul.md)）**: A #186（計画・共通部品）→ B #187・C #188（物品・記事/作品）→ D #189（アカウント設定）→ E #190（全体・最終確認）。マージは運用責任者のレビュー待ち。
- フロントエンド単体開発の環境・権限別モック・UI部品整備を調査した。[段階別のIssue・PR案](FRONTEND.md) は計画レビュー待ち。起票・実装は未着手。

| 区分 | 項目 | 状態・次の一手 |
|---|---|---|
| 第3フェーズ | **P0 ぬるの安全性（#199）**: DM廃止・人格・プロンプト簡略化・リマインダー/ツール上限（実装済み）。残り: ツール実行の監査ログ・異常検知通知・文脈トークン上限・Botの最小権限化（運用責任者の承認）・既存DMデータの扱い（承認） | [design/phase3-nul-safety.md](design/phase3-nul-safety.md) |
| 第3フェーズ | **会計機能 P1〜P7**（予算・支出・AI購入申請・Sheets/Drive連携）。設計済み。**P1〜P5のバックエンドはマージ済み**（#202・#206・#208・#212）。残り: 管理画面（#211）・ぬるとの対話による下書き補助・P6（物品化・アセット・ライセンス・交通費）・P7（整合性チェック・通し検証）。入口は [ACCOUNTING](ACCOUNTING.md) | [design/phase3-accounting.md](design/phase3-accounting.md)（要確認事項と運用責任者の作業あり） |
| ぬる | **進化計画（第4フェーズ。親#260）**: **実装済み・main反映済み**: P1評価基盤・P2 Context Builder（#269）・P3 `search_site`（#271）・P4 Knowledge（#273。migration 00039）・P5 自発投稿の知識利用/「なし」の判断（#280）・止まった約束の気づかい＋週1の振り返り（#283。migration 00040）・P6 `/nul memory`等（#282）・P7 ぬる専用の読み取りAPI（#275）と`search_inventory`（#281）。**未回答の質問の検知は実装済み**。**残り**: メンバーカード（公開範囲を決めてから）・言い換えの想起（NUL-17）・評価シナリオの拡充。P8（書き込み）は廃止 | 現在の仕様は[NUL_OVERVIEW](NUL_OVERVIEW.md)。設計は[design/nul-evolution.md](design/nul-evolution.md)・[NUL-16・NUL-18](DECISIONS.md)。**本番反映は未（運用責任者の承認待ち。migration 00039・00040・トークン設定が要る）** |
| ぬる | **管理画面**（稼働状況・API使用額・エラー・記憶量をnu_appで確認・停止） | 設計済み（[design/nul-admin-dashboard.md](design/nul-admin-dashboard.md)）。**運用責任者の確認事項5点（§9）**のあと N-1（agent: 心拍・イベント・モードの定期読み直し・集計ビュー）→N-2（API）→N-3（UI）→N-4（通知） |
| ぬる | GitHubの読み取り（NUL-P3の残り） | **GitHub Appの作成が必要**（運用責任者）。読み取り専用・ポーリング |
| ぬる | nu_app連携（NUL-P4） | [DECISIONS NUL-18](DECISIONS.md)（紐づけは行わない・読み取り専用サービストークン・許可リスト・個人情報は取れない作り・書き込みなし。NUL-1を改訂）が先 |
| ぬる | 思い出アルバム（NUL-P5） | 保存容量の判断が先（VPSの空き・バックアップ容量。[NUL_LAUNCH §1](NUL_LAUNCH.md)） |
| ぬる | 人格・関係性の調整 | 運用しながら（プロンプトの方針は[NUL-14](DECISIONS.md)）。気まぐれ投稿の頻度・予算の付与日（`AnchorDay`）も実運用で確認 |
| UI | 第2フェーズ（#194）の残り: ヒーロー画像の管理者設定／本文へのドロップ位置での挿入（現在はカーソル位置）／個体ごとの保管場所／削除した記事の取り消しUI／パスワード・メールの変更API／大量データでの性能確認 | 運用で必要になったら（未着手） |
| ポータル | ダッシュボードの自動フィード（`GET /dashboard/feed`・テーブル`dashboard_events`） | 未実装（要件にはあるが、手動のお知らせは不要とされた範囲。実装するか判断） |
| 技術的負債 | 認可表の通知系アクションIDの重複（`notifications.*`と`admin.notifications.*`） | `authz.go`とテストを同時に直す小さなPR |
| 技術的負債 | ブランチ保護の必須チェックに`go / services/agent`・`ops / *`が入っていない | 運用責任者が決めて、GitHubの保護ルールに追加（[DEVELOPMENT](DEVELOPMENT.md)） |
| 技術的負債 | `services/bot`（骨組みのみ。通知workerはAPI内） | 廃止するか、実際のBotとして使うか判断 |
| 技術的負債 | Dependabot #3（checkout v7）・#4（setup-node v7） | メジャー更新。全workflowのpinと合わせて別PRで確認 |
| 技術的負債 | `govulncheck`・`npm audit`の定期確認 | 四半期ごと（[TOOLCHAIN](TOOLCHAIN.md)） |
| 運用 | VPS外バックアップ | **当面なし**（運用責任者の判断。VPSを失うとデータを失う既知の制約） |
| 運用 | 契約・費用・更新日の記入、無料お試し期間終了前の本契約 | [COSTS_AND_CONTRACTS](COSTS_AND_CONTRACTS.md)の「（要記入）」を運用責任者が埋める |
| 運用 | 既存記事の投稿者名の公開許可の確認 | 管理画面「既存記事の投稿者」で、本人の許可を確認できた分だけ記録（それまでは「nu_digital」表示） |
| 運用 | 引き継ぎ（卒業・交代） | [RUNBOOK §12](RUNBOOK.md)・[COSTS_AND_CONTRACTS §5](COSTS_AND_CONTRACTS.md)。現任のうちに、後任と復元検証と承認操作を一度やる |

## 作業単位の一覧（履歴。P0〜P5）

| ID | 作業と完了条件 | 依存 |
|---|---|---|
| P0-01 | 既存サイトを再現し、67記事・ルート・画像・日付・ギャラリーの基準を採取。実コマンドと画像を記録 | 準備PR |
| P0-02 | `git subtree add`（squashなし）で履歴/ライセンスを保ってapps/webへ移設。P0-01と同じlockfile。workspace、lint/typecheck/build、URLと表示smokeをCIへ追加（D13） | P0-01 |
| P0-02b | 移設直後の独立PRで依存更新: audit/公式アドバイザリーを再確認しサポート中の固定版を選定、next/eslint-config-next整合、Playwright等固定。`audit fix --force`・無条件の最新メジャーは不可。lint/型/build/主要操作/表示回帰（D11） | P0-02 |
| P0-03 | apps/admin・Go API/Bot・DB境界、固定toolchain、開発Compose、架空.env.example、起動手順。機能本体なし | P0-02 |
| P0-04 | Linuxで新規clone起動と全build、CI必須化、UI基準確認。P0受け入れを証拠付きで完了 | P0-03 |
| P1-01 | 認証schema、認可表、CLI bootstrap。実DBと競合テスト | P0 |
| P1-02 | 招待・再設定・セッション・CSRF・レート制限・停止と失効。正常/拒否系 | P1-01 |
| P1-03 | Admin/Editor管理、最後のOwner保護、Owner二段階移譲、緊急復旧CLI。権限と競合テスト | P1-02 |
| P1-04 | 内部アプリUI調査・共通トークン・ログイン・写真ランチャー。PC/スマホE2E | P1-02 |
| P2-01 | プロフィール/メンバー内・インターネット公開の別同意/個人情報削除。API漏えいテスト | P1 |
| P2-02 | 物品登録と数量/個体貸出・代理/部分返却。DB同時実行テスト | P1 |
| P2-03 | 物品検索とスマホ操作、訂正イベント/履歴。画面・権限・競合・冪等検証（a: 訂正API #63、b: 会員向け画面 #65 完了、c: 管理者画面（物品登録・個体・総数調整・廃止・訂正）#67 完了） | P2-02 |
| P2-04 | 共通outboxとDiscord worker・設定。429/障害/再送でも業務確定（a: outbox・設定/一覧/再送API #69 完了、b: Discord送信worker・接続テストAPI #71 完了、c: 設定画面 #73 完了） | P2-02 |
| P3-01 | CMS版管理・共同編集・公開API。権限/競合/draft漏えい検証（設計: `docs/design/p3-cms.md`・Opusレビュー反映済み。a: 作成・版保存・共同編集 #77 完了、b: 公開・公開API・匿名化 #79 完了、c: 公開版に残る本人情報の確認 #109 完了。完了） | P1 |
| P3-02 | メディア永続化・認可・公開と非公開の分離。D06の上限・縮小・再エンコード。画像攻撃/参照整合性/メモリ実測（設計: `docs/design/p3-media.md`・Opusレビュー反映済み。a: 基盤とCMS連携 #83 完了、b: アバター・物品写真の連携 #107 完了。**WebP出力 #103 完了**。完了） | P3-01 |
| P3-03 | CMS UI・制作クレジット・公開同意/撤回の匿名化・YouTubeのみ埋め込みとサニタイズ（a: 一覧・編集・プレビュー・保存と競合・公開 #85 完了、b: 画像・共同編集者・制作メンバー・プロフィールの制作実績 #87 完了。完了） | P3-02 |
| P3-04 | 再実行可能な記事/画像移行、公開サイトAPI接続、全URL/表示比較（設計: `docs/design/p3-web.md`・Opusレビュー反映済み。段階: P3-04-0 基準の固定 #91 完了→a 移行CLI #95（a-2 投稿者の管理API #97・a-3 確認画面 #99）→b 公式サイトの動的配信 #101/#105→c 基準との比較の常時実行（compose smoke）#105。完了。**残り: 本番へのimport-legacy実行（契約後・確認の上で）**） | P3-03 |
| P4-01 | Actions経由のUbuntuデプロイ、Nginx/TLS自動更新と失敗検知/secret/healthcheck/失敗通知/切り戻し（a: 本番Compose・Nginx・TLS確認 #113 完了、b: デプロイ・切り戻し（既定で無効） #115 完了。**残り（VPS契約後）: セットアップ・実ドメインのTLS・secret・承認者の設定・`DEPLOY_ENABLED`・初回デプロイ**） — **完了（2026-11-26に本番稼働。初回デプロイ・自動デプロイの有効化・TLS・承認者の設定まで済み。[RUNBOOK](RUNBOOK.md)）** | P1基盤、VPS契約後の実情報 |
| P4-02 | DB+画像のVPS内バックアップ(毎日03:00 JST・7世代)/復元検証、4GB実測、運用手順、公開前総合検証（バックアップ・復元検証・自動テスト・手順 #111 完了。**残り（VPS契約後）: 4GB実測・実環境での復元検証・公開前総合検証**） — **完了（実機での4GB実測・復元検証・公開前の総合確認は[RUNBOOK §13](RUNBOOK.md)）** | 対象Phase完成 |
| NUL-P1 | **ぬる誕生**（仕様[nul-agent.md](design/nul-agent.md) §14。計画: [nul-agent-p1.md](design/nul-agent-p1.md)）: `services/agent`（Go・discordgo・anthropic-sdk-go）の新設、timesでの自由発言、メンション・DMへの応答、キャラと気分、Sonnet/Opusの切り替え、画像の読み取り、予算管理、緊急停止、ログの記録（過去ログの取り込みを含む）。Compose・デプロイ・切り戻しに乗せる。`agent`スキーマ（migration） — **完了（#136〜#144。2026-11-28本番稼働）** | D15、運用責任者の計画確認、Claude APIキー（デプロイ直前に運用責任者が発行） |
| NUL-P2 | **記憶**: ログ検索（pg_bigm/pg_trgm）、日次要約（Haiku・Batch API）、ノート（remember/recall/forget）、関係、「忘れて」、週報・月報、削除の連動（D08・Discordの削除） — **完了**（ノート・ログ検索 #146・日次要約 #148・週報月報 #150・内省 #160） | NUL-P1 |
| NUL-P3 | **調べもの**: Web検索、GitHubの読み取り（GitHub App・ポーリング）、研究日誌、気まぐれ投稿のネタ — **一部完了**（Web検索 #152・研究日誌 #154・新メンバーへの反応/キー期限の催促 #156）。**GitHub読み取りは未**（GitHub App待ち） | NUL-P2 |
| NUL-P4 | **nu_appとの連携**: Bot用認証（DECISIONS NUL-1: サービストークン・アカウント紐づけ・本人の権限での代理実行・確認の強制）、読み取り→確認付きの書き込み、写真の保存、nu_appの通知の受信 — **未着手**（NUL-1の設計の確認待ち） | NUL-P1、NUL-1の設計の確認 |
| NUL-P5 | **遊び**: リマインダー、思い出アルバム（容量の上限を決めてから）、nu_appのイベントへの反応 — **一部完了**（リマインダー #158）。思い出アルバム・nu_appイベントへの反応は未 | NUL-P4、アルバム容量（VPSのdf・バックアップ容量） |

P4は最後まで放置せず各Phaseで逐次実装する。本番公開は運用準備と公開対象機能の受け入れが揃ってから。大きすぎるIssueはさらに分割し、機能途中でもmainを壊さない単位にする。

最初に作るIssueはP0-01。本文には [Issueテンプレート](../.github/ISSUE_TEMPLATE/task.yml) の6項目、対象要件、非対象、テスト、判断待ちを埋める。先のPhaseの未確定仕様を確定済みとして一括起票しない。
