# 引き継ぎ: #260 ぬるの進化計画（第4フェーズ）

- 日付 / 担当: 2026-12-03〜04 / Claude Code（Sonnet 5.5）
- Issue / PR: 親 #260。子 #261〜#267。PR: #268（設計docs）・#269（P1+P2）・#271（P3）・#273（P4）・#274（P5最小）・#272（admin npm audit修正・別件 #270）
- ブランチ: docs/260-nul-evolution-plan → main。feat/262-context-builder → main。feat/263-search-site・feat/264-knowledge は feat/262 の上。feat/265-autonomy-context は feat/264 の上。fix/270-admin-audit → main
- 設計: [design/nul-evolution.md](../design/nul-evolution.md)・[DECISIONS NUL-16](../DECISIONS.md)
- 実行中の処理: なし（全て完了。CIの結果待ちの有無は各PRで確認）

## 完了内容
| 段階 | 内容 | 状態 |
|---|---|---|
| P0 | 現状分析・設計・ロードマップ・Issue化 | #268（CIはadmin audit以外成功） |
| P1 | 評価基盤の最小（架空ログ＋偽取得元。改善前0/5→5/5・非公開混入禁止） | #269 |
| P2 | Context Builder（応答前の想起をコードが決定的に注入。公開ログのみ・150ms・2,500文字） | #269（CI: admin audit以外すべて成功） |
| P3 | `search_site`（公開API・認証なし・URL案内） | #271 |
| P4 | `agent.knowledge`（migration 00039。有効期間・出典・失効・出典削除で復活・内省で抽出・会話に注入） | #273（統合テストはローカルで成功） |
| P5最小 | 自発投稿が知識を踏まえ、「（なし）」と判断できる | #274 |
| P7 | ぬる専用の読み取りAPI `/agent/v1`（#275。許可リスト・サービストークン・個人情報なしDTO・全119ルート拒否テスト）と、ぬる側の `search_inventory`（#276。#275/#271の上） | Draft |

## 実測
- `scripts/go-docker.sh services/agent` で `gofmt`・`go vet`（integrationタグ含む）・`go test ./...` 成功（各ブランチで実行）。
- `scripts/test-integration.sh -run "Knowledge|RecallSource|MessagesLifecycle"` 成功（store）。
- #269: admin以外のCI全成功。admin失敗は `npm audit`（cross-spawn。#270 → 修正PR #272）。

## 未実施・判断待ち
- **P7（#267）**: 2026-12-04に運用責任者が方針を決定（NUL-18）: Discordアカウント紐づけはしない・管理アプリの個人情報は取れない作り・書き込み(P8)は廃止。API側 #275・ぬる側 #276 を実装済み（Draft）。メンバーカード等の追加は、公開範囲を決めてから（未着手）。
- **運用責任者の作業（P7の反映時）**: トークンを作り（`openssl rand -hex 32`）、SHA-256を `AGENT_API_TOKEN_SHA256`（API）に、本体を `NUL_PORTAL_API_TOKEN`（ぬる）にVPSの.envへ。
- #271で、`search_site` が `/api/v1` 配下でなく `/public/contents` を直接呼んでいた不具合を、レビュー前に自分で見つけて修正済み（APIは`/api/v1`にStripPrefixで載っている）。
- P5の残り: Observer（約束の期限追跡・未回答の質問）・振り返り日誌。P6（`/nul memory`）。P1の拡張（ツール選択・インジェクションの評価シナリオ）。
- 実Claudeでの品質確認（想起・知識抽出・「なし」の頻度）は本番反映後に運用責任者が観察。
- 本番反映前: migration 00039（#273）のバックアップ確認。#271はagent→`api:8080`の疎通を反映後に確認（届かなくてもツールが「使えない」と返すだけ）。

## 積み重ねPRのマージ順と注意
#272 → #268 → #269 → #271 と #273 と #275 → #274 と #276。#271 と #273 は `cmd/agent/main.go` の `Brain{}` 行が衝突するので、後からマージするほうをrebaseする。

## 次に実行する最小の作業
1. 各PRのCI確認・レビュー待ち。2. P5残り（Observer）・P6。3. P7（読み取り専用トークン＋`/agent/v1`許可リスト＋DTO＋全ルート拒否テスト）に着手。
