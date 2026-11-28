# 運用・引き継ぎ手引き（RUNBOOK）

この文書は、**本番環境（nu_digitalの公式サイト・内部ポータル）を運用・保守する人が、これだけを読めば作業できる**ことを目的にした、実際の環境の記録と手順書です。代表者・管理者が交代しても、後任がここから始められるようにします。

- 設計の方針・確定事項（D01〜D14）は [OPERATIONS](OPERATIONS.md)・[DECISIONS](DECISIONS.md)。この文書は「**今どう構成されていて、どう操作するか**」を書く。食い違いを見つけたら、実際の環境を確認してこの文書を直す。
- **パスワード・秘密鍵・トークン・WebhookのURL・証明書の秘密鍵は、この文書にも、Git・チャット・Issue・ログにも書かない。** 場所と更新手順だけを書く。
- 最終更新: 2026-11-28（本番稼働中。初回デプロイ・自動デプロイの有効化・初期Owner作成・既存記事の取り込み・**ぬるの有効化**は実施済み。§15に記録）。サーバーの新規構築・移行の手順は [SERVER_SETUP](SERVER_SETUP.md)、費用・契約は [COSTS_AND_CONTRACTS](COSTS_AND_CONTRACTS.md)、サービス構成・`.env`・イメージの**正本はこの文書**。
- 「（要記入）」は、運用責任者が把握して書き込む項目（契約者名など。コードからは分からない）。

---

## 1. 全体像

```
利用者 ──HTTPS──> Cloudflare(DNSのみ・プロキシなし) ──> VPS 133.125.46.174
                                                          │
                                   ┌───────── ホストのNginx（80/443。TLS終端・レート制限）
                                   │   nu-digital.jp      → 127.0.0.1:8081  web（公式サイト。公開APIから描画）
                                   │                         └ /api/v1/public/media/<22文字> だけ → 127.0.0.1:8080 api
                                   │   app.nu-digital.jp  → 127.0.0.1:3000  admin（内部ポータル。/api/v1 をapiへ中継）
                                   └──────────────────────────────────────────────────────────────
                       Docker Compose（/srv/nu_app/infrastructure/compose.prod.yaml）
                         db(PostgreSQL 18) ─ migrate(1回) ─ api(Go) ─ bot(骨組み) ─ web(Next) ─ admin(Next) ─ agent(ぬる。Go)
                       永続データ: DB=Dockerの名前付きvolume nu_app_db-data ／ 画像=/srv/nu_app/media ／ バックアップ=/srv/nu_app/backups
```

- 外から届くのは **Nginxの80/443だけ**（Dockerのポートは`127.0.0.1`にしかbindしない）。DB・API・Botを直接インターネットに出さない。
- **VPSではイメージをビルドしない**。GitHub Actionsがビルドして`ghcr.io`へ置いたもの（タグ＝コミットSHA）を、承認を経てデプロイする。
- 主なリポジトリ: `nu-digital/nu_app`（このリポジトリ。サーバーの`/srv/nu_app`に読み取り専用でclone）。

## 2. VPS

| 項目 | 内容 |
|---|---|
| 事業者・プラン | さくらのVPS v5・石狩第1ゾーン（2026-11-26に契約・無料お試し期間中。**本契約への移行・料金の支払い者: （要記入）**） |
| 仕様 | 仮想4コア・メモリ約3.9GB・SSD 200GB（使用は約6GB）。Ubuntu 24.04.5 LTS amd64。タイムゾーンJST |
| IPv4 | 133.125.46.174（IPv6は使っていない。DNSにAAAAレコードなし） |
| 管理ユーザー | `ubuntu`（sudo。**パスワードあり**に戻す方針。§15）／`deploy`（GitHub Actions専用。§5） |
| さくらの管理画面 | https://secure.sakura.ad.jp/vps/ （シリアルコンソール・パケットフィルター・電源。**契約者のアカウント: （要記入）**） |
| パケットフィルター（さくら側） | TCP 22・80・443を許可 |

### 2.1 サーバー内の設定（実機で確認済み）

- **SSH**（`/etc/ssh/sshd_config.d/10-nu-hardening.conf`）: `PasswordAuthentication no`・`KbdInteractiveAuthentication no`・`PermitRootLogin no`・`AllowUsers ubuntu deploy`・`MaxAuthTries 4`・`LoginGraceTime 30`。**鍵認証だけ**。設定を変えるときは、必ず別セッションを開いたまま`sudo sshd -t && sudo systemctl reload ssh`し、新しいセッションで入れることを確認してから元のセッションを閉じる。
- **ファイアウォール**（ufw）: 既定deny。22/tcp（`limit`＝回数制限）・80・443を許可。`sudo ufw status verbose`。
- **fail2ban**: sshd用（`sudo fail2ban-client status sshd`）。自分が弾かれたら`sudo fail2ban-client set sshd unbanip <IP>`。
- **自動更新**: `unattended-upgrades`（セキュリティ更新）。カーネル更新後は再起動が必要（`/var/run/reboot-required`）。再起動の手順は§11.4。
- **Docker**: Docker Engine（公式apt。`docker --version`で確認。記録時点29.10.1）・Compose plugin。`docker.service`は有効（再起動後に自動起動）。コンテナは`restart: unless-stopped`。ログは`json-file`（10MB×5世代）。
- **Nginx**: Ubuntuのパッケージ 1.24.0（**`http2 on;`は使えない**。`listen 443 ssl http2;`）。設定は`/etc/nginx/conf.d/nu_app.conf`（リポジトリの`infrastructure/nginx/nu_app.conf`のコピー。**リポジトリを直したらサーバーにコピーして`nginx -t && systemctl reload nginx`**）。アクセスログは`/var/log/nginx/nu_app.access.log`（クエリ文字列を残さない）。
- **ディレクトリ**:

| パス | 所有者・権限 | 内容 |
|---|---|---|
| `/srv/nu_app/` | root・755 | リポジトリ（デプロイが同じコミットに揃える。**直接編集しない**） |
| `/srv/nu_app/.env` | root・600 | 本番の設定（DBパスワード等の秘密を含む。Git外）。キー: `NU_REGISTRY`・`POSTGRES_USER`・`POSTGRES_DB`・`POSTGRES_PASSWORD`・`APP_BASE_URL`・`MEDIA_HOST_DIR`、ぬる用の`NUL_DISCORD_TOKEN`・`NUL_ANTHROPIC_API_KEY`・`NUL_DB_PASSWORD`・`NUL_GUILD_ID`・`NUL_TIMES_CHANNEL_ID`・`NUL_ADMIN_ROLE_ID`、任意のリソース上限`*_MEM_LIMIT`・`AGENT_GOMEMLIMIT`・`API_GOMEMLIMIT`（雛形: `.env.production.example`。`NU_TAG`はデプロイスクリプトが付ける） |
| `/srv/nu_app/media/` | 65532:65532・750 | アップロード画像（APIコンテナのnonroot）。**バックアップ対象** |
| `/srv/nu_app/backups/` | root・700 | バックアップの世代（§9） |
| `/srv/nu_app/state/` | root・755 | `current_tag`（動いている版）・`previous_tag`・デプロイのロック |
| `/etc/nu_app/backup.env` | root・600 | バックアップ・通知の設定（`BACKUP_NOTIFY_WEBHOOK_URL`等。秘密を含む） |
| `/etc/nu_app/repo_deploy_key`（`.pub`） | root・600 | サーバーがGitHubからリポジトリを読むための鍵（§5） |
| `/root/.docker/config.json` | root・600 | GHCRからpullするための認証（§6.4）。秘密 |
| `/etc/letsencrypt/` | root | TLS証明書と秘密鍵・certbotの設定（§4） |

- **systemd**: `certbot.timer`（Ubuntu標準。証明書の自動更新）、`nu-cert-check.timer`（毎日09:00 JST。証明書の期限確認）、`nu-backup.timer`（毎日03:00 JST。バックアップ。**初回デプロイ後に有効化**。§9）。ユニットはリポジトリの`infrastructure/{nginx,backup}/systemd/`のコピーを`/etc/systemd/system/`へ。

## 3. ドメイン・DNS（Cloudflare）

- ドメイン: `nu-digital.jp`（**レジストラ・契約者・更新期限: （要記入）**。更新を忘れるとサイトが止まる。更新の担当と時期を決めておく）。
- DNS管理: Cloudflare（アカウント: （要記入））。レコード:

| 種別 | 名前 | 値 | プロキシ |
|---|---|---|---|
| A | `nu-digital.jp`（`@`） | 133.125.46.174 | **DNS only（グレーの雲）** |
| A | `app` | 133.125.46.174 | **DNS only** |

- **プロキシ（オレンジの雲）にしない理由**: 現在の構成は、クライアントのIPをNginxの`$remote_addr`から取り、レート制限・ログ・APIの信頼ルールがそれに依存する。プロキシにすると全員がCloudflareのIPに見える。プロキシにするなら、(1) NginxにCloudflareのIP範囲を`set_real_ip_from`で設定、(2) SSLモードをFull (strict)、(3) HTMLと公開JSONをCloudflareでキャッシュしない設定（D08のため。Cache Rulesで`Bypass cache`）、をすべて行ってから切り替える。
- IPアドレスが変わる場合（VPSの作り直し等）: Cloudflareで2つのAレコードを更新 → 反映後に証明書は再取得不要（同じ名前）。ただしVPSを作り直したらサーバーの初期構築（§2・§5・§6）からやり直し、バックアップから復旧する（§9.4）。

## 4. Nginx・TLS証明書

- **構成**: 設定は`infrastructure/nginx/nu_app.conf`。公開ホストは`GET/HEAD`だけで、APIは画像の公開配信（`/api/v1/public/media/<22文字>`）だけ中継、それ以外の`/api/`は404。管理ホストはadminへ中継（本文12MiBまで）。**HTML・公開JSONはキャッシュしない**（`proxy_cache`を使わない）。X-Forwarded-Forは`$remote_addr`で上書き。HSTS付き。詳細は[OPERATIONS](OPERATIONS.md)「TLS・Nginx」。
- **証明書**: Let's Encrypt。certbot（Ubuntuのパッケージ 2.9.0）、webroot方式（`/var/www/certbot`）。`nu-digital.jp`と`app.nu-digital.jp`をそれぞれ別の証明書で取得（`/etc/letsencrypt/live/<ホスト名>/`）。**2026-11-26に取得、期限2027-02-23**（約90日。残り30日あたりでcertbotが自動更新）。certbotのアカウントは**メールなしで登録**（`--register-unsafely-without-email`）。期限切れの通知メールは来ないので、下の`cert-check`のDiscord通知を頼りにする。
- **自動更新**: `certbot.timer`（1日2回）が`certbot renew`を実行 → 更新できたら`/etc/letsencrypt/renewal-hooks/deploy/nu-nginx-reload.sh`が`nginx -t`のあと再読み込み。**確認**: `systemctl list-timers | grep certbot`・`sudo certbot renew --dry-run`・`sudo certbot certificates`。
- **期限の監視**: `nu-cert-check.timer`（毎日09:00 JST）が、証明書ファイルと**実際に配信されている証明書**の残日数を見て、14日以下・読めない・配信側が確認できないとき、DiscordへWebhookで通知する（`journalctl -u nu-cert-check`）。通知が来たら§11の「証明書」へ。
- **新しいホスト名を足す**: (1) DNSにAレコード、(2) `/etc/nginx/conf.d/nu_app.conf`の80番のserverの`server_name`に追加して反映、(3) `sudo certbot certonly --webroot -w /var/www/certbot -d <新ホスト>`、(4) 443のserverを追加（リポジトリの設定を直し、テスト`scripts/nginx-test.sh`を通してからサーバーへ）。

## 5. SSH鍵の一覧と管理

**鍵の一覧（秘密鍵そのものは書かない。場所だけ）**

| 鍵（コメント） | 用途 | 公開鍵の置き場所 | 秘密鍵の場所 | できること |
|---|---|---|---|---|
| `nu_app-vps-admin` | **管理者（運用担当）の個人の鍵**。サーバー管理 | VPSの`/home/ubuntu/.ssh/authorized_keys` | 運用担当のPC（パスフレーズ付きを推奨） | `ubuntu`でログイン・sudo |
| `claude-nu_app-ops`（**2026-11-26に削除済み**） | AI開発エージェントの作業用（構築・検証のため。削除済み） | （削除済み） | （削除済み） | AIにサーバー権限を与えたいときは、期間を決めて追加し、終わったら必ず削除する |
| `nu_app-actions-deploy` | GitHub Actionsのデプロイ専用 | VPSの`/home/deploy/.ssh/authorized_keys`（`restrict,command="/srv/nu_app/infrastructure/deploy/ssh-entry.sh"`付き） | GitHubの環境`production`のsecret `DEPLOY_SSH_KEY`（と、作成した開発環境の`~/.ssh/nu_app_actions`） | **`deploy.sh <40桁のコミットSHA>`だけ**（入口が他のコマンドを拒否。端末・ポート転送なし） |
| `nu_app-vps-repo-readonly` | VPSがGitHubからリポジトリを読む（deploy key） | GitHub: リポジトリ → Settings → Deploy keys（**読み取り専用**） | VPSの`/etc/nu_app/repo_deploy_key`（root・600） | リポジトリの読み取りのみ |

**運用ルール**
- 管理者が増える・交代するときは、**新しい人の公開鍵を`authorized_keys`に追加 → 新しい人が実際に入れることを確認 → 去る人の鍵を削除**の順（逆にしない）。`ssh-keygen -lf ~/.ssh/authorized_keys`で一覧と指紋を確認できる。
- **AIエージェントの鍵は、作業させる期間だけ**置く（今回の構築では2026-11-26に追加・同日削除）。作業が終わったら`authorized_keys`から削除する（運用責任者の判断）。
- 鍵を作り直す（漏えいの疑い・担当交代）: (a) 新しい鍵を作る → (b) サーバーに追加して接続を確認 → (c) 古い鍵を削除。Actionsの鍵は、(a)新しい鍵ペアを作る → (b)VPSの`/home/deploy/.ssh/authorized_keys`の鍵を差し替え（`restrict,command=...`のプレフィックスを必ず付ける） → (c)GitHubのsecret `DEPLOY_SSH_KEY`を更新 → (d)古い鍵を削除。repoのdeploy keyは、(a)`sudo ssh-keygen -t ed25519 -N "" -f /etc/nu_app/repo_deploy_key`で作り直し → (b)GitHubのDeploy keysを入れ替え。
- サーバーの**ホスト鍵**の指紋（接続時の確認用。公開してよい）: `SHA256:SVvijkywaLzF6U1+F42yixOUJ4Wsemb9ELA1EGsRcxw`（ED25519）。さくらのシリアルコンソールで`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`で照合できる。OSを再インストールすると変わる（GitHubの`DEPLOY_KNOWN_HOSTS`も更新する）。
- **締め出されたら**: さくらの管理画面の**シリアルコンソール**から（ネットワーク経由でないので、SSHの設定に関係なく入れる。`ubuntu`のパスワードが必要＝§12の引き継ぎ対象）。

## 6. GitHub（Actions・環境・Secrets・GHCR）

### 6.1 構成
- リポジトリ: `nu-digital/nu_app`（Organization配下）。ワークフローは`.github/workflows/`。デプロイは`deploy.yml`（**変数`DEPLOY_ENABLED`が`true`のときだけ動く**。既定は無効）。
- **Organizationの設定**: 「Deploy keys」の作成を許可する設定を有効にしてある（無効だとサーバーがリポジトリを読めない）。
- 環境（Settings → Environments）`production`: **必須レビュアー＝承認者**（現在: `yurarara23`）。デプロイ・切り戻しのジョブは、この承認を経ないと実行されない。**承認者を、卒業・交代のときに必ず更新する**（§12）。

### 6.2 環境のSecrets（`production`）— 4つ（値は書かない）
| 名前 | 内容 | 更新方法 |
|---|---|---|
| `DEPLOY_HOST` | `133.125.46.174` | VPSのIPが変わったとき |
| `DEPLOY_USER` | `deploy` | 変えない |
| `DEPLOY_SSH_KEY` | Actions専用の秘密鍵の全文（§5） | 鍵を作り直したとき（§5） |
| `DEPLOY_KNOWN_HOSTS` | `133.125.46.174 ssh-ed25519 AAAA…`（サーバーのホスト公開鍵1行） | `ssh-keyscan -t ed25519 <IP>`の結果を、**さくらのシリアルコンソールで指紋を照合してから**登録 |

### 6.3 変数・自動デプロイ
- リポジトリの変数`DEPLOY_ENABLED`（Settings → Secrets and variables → Actions → Variables）。**`true`にすると、mainへのpushごとに「CI全成功の確認 → GHCRへビルド → 承認待ち → デプロイ」が動く**。止めたいときは削除か`false`にする（実行中のジョブは止まらない。止めるときはActionsの画面でcancel）。
- **`docs/`と`*.md`だけの変更では、デプロイは動かない**（`paths-ignore`）。コード・設定・ワークフローを変えるPRのマージでは、承認待ちが発生する。
- 手動の切り戻し: Actions → deploy → Run workflow（入力: 戻したいコミットSHA）。

### 6.4 GHCR（コンテナイメージ）
- イメージ: `ghcr.io/nu-digital/nu_app-{api,bot,migrate,web,admin,agent}:<コミットSHA>`。ビルド・pushはActionsが`GITHUB_TOKEN`で行う（追加のsecret不要）。
- **サーバーがpullするための認証**: GitHubの**Personal access token (classic)**（スコープは`read:packages`のみ）を作り、サーバーで`sudo docker login ghcr.io -u <ユーザー名> --password-stdin`（トークンは標準入力に貼る。履歴・チャットに残さない）。認証は`/root/.docker/config.json`に保存される。**トークンの作成者: （要記入）**。作成者が卒業・退会したらトークンが失効するので、**後任が新しいトークンを作り直して同じコマンドで登録する**（有効期限を設定した場合は期限前に更新）。
- 古いイメージの整理: GHCRのパッケージ画面から削除。**切り戻し用に、直近数版は残す**。VPS上の古いイメージは`sudo docker image prune -a --filter "until=720h"`（動いているコンテナのイメージは消えない）。

## 7. Discord通知

- 用途: バックアップの失敗、デプロイの成功・失敗（前の版へ戻した結果を含む）、TLS証明書の期限警告を、運用チャンネルへ通知する。**通知にパスワード・token・個人情報は含めない**。
- 設定: チャンネルの「連携サービス → ウェブフック」で作ったURL（**秘密**）を、サーバーの`/etc/nu_app/backup.env`の`BACKUP_NOTIFY_WEBHOOK_URL=`に書く（root・600。Gitに入れない）。デプロイ・バックアップ・証明書確認のスクリプトが読む。**2026-11-26に設定し、接続テスト（204）を確認**。
- URLを作り直す（漏えいの疑い・担当交代）: Discordでウェブフックを削除して作り直し → `backup.env`の値を差し替え → 接続テスト:
  `sudo bash -c 'set -a; . /etc/nu_app/backup.env; set +a; curl -fsS -H "Content-Type: application/json" -d "{\"content\":\"[nu_app] テスト\"}" "$BACKUP_NOTIFY_WEBHOOK_URL"'`（204が返る）。
- アプリ内のDiscord通知（物品の貸出・返却。Botのtoken）は別系統: 管理画面「通知の設定」と、`.env`の`DISCORD_BOT_TOKEN`。Botのtokenはまだ設定していない（通知は送信待ちに溜まる）。設定するときは、Discord Developer PortalでBotを作り、tokenを`/srv/nu_app/.env`へ書いてデプロイし直す。

## 8. デプロイ・切り戻し

**通常のデプロイ**（`DEPLOY_ENABLED=true`のとき）: mainにマージ → 自動で (1) そのコミットのCIが全成功か確認 → (2) GHCRへビルド・push → (3) **承認待ち**（承認者にGitHubから通知。Actionsの画面で内容・SHAを確認して「Approve and deploy」） → (4) VPSで`deploy.sh <SHA>`: 直列化 → リポジトリを同じSHAへ → イメージpull → **更新前バックアップ**（失敗したら更新しない）→ `compose up -d` → ヘルスチェック（api `/readyz`・web `/healthz/`・admin `/healthz`・`/blog/`） → 成功を通知。**失敗したら動いていた版へ自動で戻して通知**（DBのmigrationは戻らない）。

**ヘルスチェックの範囲（意図）**: デプロイの合否は、api `/readyz`・web `/healthz/`・admin `/healthz`・公開サイト`/blog/`の4項目で判定する。**ぬる（agent）は含めない**: 秘密が未設定でも「無効モード」で起動してヘルスチェックに応答する設計で、ぬるの設定不備・障害でサイトのデプロイを巻き戻さないため。デプロイ後は、agentが起動しているか手動で確認する（`sudo docker logs nu_app-agent-1 2>&1 | tail -5`。「有効モードで起動します」「Discordに接続しました」）。

**切り戻し（手動）**: Actions → deploy → Run workflow → 戻したいSHAを入力 → 承認。状態は`/srv/nu_app/state/current_tag`・`previous_tag`で確認。DBのスキーマは前進のみなので、**前の版が新しいスキーマで動く**ことがルール（[OPERATIONS](OPERATIONS.md)「デプロイ・切り戻し」の「DBの互換性のルール」）。DBまで巻き戻す必要がある場合は§9.4の復旧。

**サーバーで直接確認**: `ssh ubuntu@<IP>` → `sudo docker compose -f /srv/nu_app/infrastructure/compose.prod.yaml --env-file /srv/nu_app/.env ps`（※`NU_TAG`が必要: `sudo env NU_TAG=$(sudo cat /srv/nu_app/state/current_tag) docker compose ...`）。**手でイメージを入れ替えない**（通常はActions経由）。

## 9. バックアップ・復元

### 9.1 仕様（D04）
毎日03:00 JST・成功した7世代・DBとメディアを同じ世代として保存・失敗はDiscord通知・失敗しても既存の世代は消さない・新しい世代の確定後にだけ古いものを消す。場所は`/srv/nu_app/backups/<UTC時刻の世代ID>/`（`db.dump`・`media.tar.gz`・`manifest.txt`・`SHA256SUMS`・`COMPLETE`。権限700）。`LATEST`が最新を指す。**VPS外へのバックアップはしていない**（初期スコープ外。VPS自体・ディスクを失うと復旧できない。最大約24時間分の更新を失い得る）。

### 9.2 有効化（初回デプロイ後に実施）
`sudo systemctl enable --now nu-backup.timer`。`systemctl list-timers | grep nu-backup`で次回実行を確認。手動実行は`sudo systemctl start nu-backup.service`、結果は`journalctl -u nu-backup -n 30`。**初回デプロイ前は有効にしない**（DBが無く失敗して通知が出るため）。

### 9.3 復元検証（公開前・四半期に1回・方式変更時）
```
sudo env POSTGRES_IMAGE='postgres:18.7@sha256:eb63372c1e05c755f55fa30cbd07aecc443676fc6c0fa90b9002d01537841e1a' \
         NUCTL_IMAGE="ghcr.io/nu-digital/nu_app-api:$(sudo cat /srv/nu_app/state/current_tag)" \
         /srv/nu_app/infrastructure/backup/restore-verify.sh
```
隔離した一時コンテナ・一時ディレクトリに復元して、チェックサム・スキーマ・行数・メディアのファイル数・DBの行とファイルの整合（`nuctl media-verify`）を確認する。本番には触れない。`OK:`と出れば成功。

### 9.4 実際の復旧（障害時・手動）
1. 影響を考え、`web`・`admin`・`api`・`bot`・**`agent`**（ぬる。DBの`agent`スキーマに書き込み続けるため、復元中は止める）を止める（`compose stop web admin api bot agent`）。2. 復旧する世代を決める（`ls /srv/nu_app/backups`）。3. DB: 空のDBを用意し、**先にロールを作る**（`infrastructure/backup/roles.sql`を`psql`で実行。ダンプにはロールが含まれず、無いと`pg_restore`のGRANTが失敗する）→ `pg_restore --no-owner --clean --if-exists -d <db> db.dump`（`compose exec -T db pg_restore ...`）。復旧後、`nu_agent`のパスワードは§16.2で再設定する。4. メディア: `tar -xzf media.tar.gz -C /srv/nu_app/media`（所有者を`65532:65532`に）。5. `nuctl media-verify`で整合確認。6. 起動して`/healthz`・`/readyz`・サイトを確認。7. 事後: 失った期間の更新を関係者に伝える。**VPSごと失った場合**: 新しいVPSを§2・§5・§6の手順で構築し、(VPS外にバックアップが無いため)復旧できない。この場合に備えるなら、運用責任者がVPS外のバックアップ（別の場所へ`backups/`を定期コピー）を追加で決める（現在は未対応）。

## 10. 定期・随時の更新作業

| 対象 | 頻度の目安 | 手順 |
|---|---|---|
| OSのセキュリティ更新 | 自動（unattended-upgrades）。月1回は`apt list --upgradable`と`/var/run/reboot-required`を確認 | 再起動が必要なら§11.4 |
| Docker Engine | 数か月に1回 | `sudo apt update && sudo apt install --only-upgrade docker-ce docker-ce-cli containerd.io docker-compose-plugin`。コンテナは再起動される（直前にバックアップを取る） |
| アプリ・依存（Go・Next・イメージのベース） | 随時（Dependabot・脆弱性の通知） | PR → CI → マージ → デプロイ（承認）。ツールの版は[TOOLCHAIN](TOOLCHAIN.md) |
| TLS証明書 | 自動（残り約30日で更新） | 通知（`nu-cert-check`）が来たら§11.2 |
| GHCR読み取りトークン | 作成時の有効期限・作成者の卒業前 | §6.4。新しいトークンで`docker login` |
| Actionsのデプロイ鍵・VPSの管理鍵 | 担当交代・漏えいの疑い・年1回の見直し | §5 |
| Discord Webhook | 担当交代・漏えいの疑い | §7 |
| ドメイン | 毎年（期限は§3の記入欄） | レジストラの更新 |
| バックアップの復元検証 | 四半期に1回 | §9.3 |
| ディスク使用量 | 月1回 | `df -h /`・`du -sh /srv/nu_app/{media,backups}`・`sudo docker system df`。不足しそうなら古いイメージ・世代を整理（**バックアップの世代数は黙って減らさず、運用責任者が判断**） |

### 10.1 削除した記事・作品を元に戻す

記事・作品の削除は論理削除（`contents.archived_at`）。版・画像・公開の履歴は残っている。誰がいつ消したかは`audit_logs`（`content.deleted`）で分かる。戻すときは、運用者がVPSでDBに入り、**対象を確認してから**1件ずつ戻す（`UPDATE contents SET archived_at = NULL WHERE id = '…'`）。公開中だった記事は、戻すと公式サイトにもそのまま再び表示される（公開ポインタを残しているため）。slugは削除後も予約されたまま。

## 11. 障害対応

まず、**何が壊れているか**を切り分ける。サーバーに入る: `ssh ubuntu@133.125.46.174`。状態確認: `sudo docker ps`、`curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/readyz`（api）・`:8081/healthz/`（web）・`:3000/healthz`（admin）、`sudo systemctl status nginx`、`df -h /`、`free -m`。

### 11.1 サイトが開かない・502
- Nginxが動いているか（`systemctl is-active nginx`）。動いていて502 → 上流（web/admin/api）が落ちている: `sudo docker ps -a`。落ちているコンテナのログ: `sudo docker logs --tail 100 nu_app-<service>-1`。`compose up -d`で再起動（`NU_TAG`を付けて。§8）。
- **APIだけ落ちている場合**: 公式サイトのコンテンツのページ（トップ含む）は5xxになる（静的ではなく、描画時にAPIから取るため）。`/healthz/`は応答する。APIを直す。
- 直前のデプロイが原因なら、切り戻し（§8）。

### 11.2 証明書（通知が来た・ブラウザーの警告）
`sudo certbot certificates`で期限を確認 → `sudo certbot renew`（失敗したら理由が出る。80番が閉じている・DNSが違う・Nginxのwebroot設定が壊れた、が多い）→ `sudo nginx -t && sudo systemctl reload nginx` → ブラウザーで確認。**更新済みなのに古い証明書が配られている**場合は再読み込み忘れ。

### 11.3 ディスクが満杯
`df -h /`・`du -sh /srv/nu_app/* /var/lib/docker /var/log`。多い順に: Docker（`sudo docker system df`・`image prune`）、ログ（`journalctl --vacuum-size=200M`）、バックアップ（世代・サイズを確認し、運用責任者が判断。**黙って世代を減らさない**）、メディア（孤立した画像は`nuctl media-gc`（§11.7の形式で実行））。DBが書き込めなくなる前に対応する。

### 11.4 サーバーの再起動
バックアップを取ってから（`sudo systemctl start nu-backup.service`）、`sudo reboot`。再起動後に`docker ps`で全コンテナが`healthy`・`systemctl list-timers`でタイマーが有効・サイトが開くことを確認。Nginx・Dockerは自動で起動する。

### 11.5 通知が来た（バックアップ・デプロイ）
- **バックアップ失敗**: `journalctl -u nu-backup -n 50`。空き容量不足・DBが止まっている・権限、が多い。既存の世代は消えていない（`ls /srv/nu_app/backups`）。直して`sudo systemctl start nu-backup.service`。
- **デプロイ失敗（前の版へ戻した）**: ActionsのログとDiscordの通知で原因を確認。アプリの不具合ならPRで直す。**「復帰も確認できません」の通知が来たら至急**: §11.1でコンテナの状態を見て、必要なら§9.4。
- **Discordに通知が来ない**: Webhookが失効・削除された可能性。§7で作り直す。

### 11.6 SSHで入れない
鍵・IP・ufw・fail2ban（自分のIPが弾かれた）・sshdの設定を疑う。**さくらの管理画面のシリアルコンソール**から入って確認（§5）。

### 11.7 個人情報・不具合の対応（アプリ）
- 退会・個人情報の削除の依頼、公開版に残る名前の確認、画像の緊急削除（`nuctl media-redact`）、投稿者名の公開許可の撤回: [OPERATIONS](OPERATIONS.md)の該当節。
- 運用CLI（`nuctl`）は**サーバー上で運用者が手動で**実行する（Actionsからは禁止）。形式: `sudo env NU_TAG=$TAG docker compose -f /srv/nu_app/infrastructure/compose.prod.yaml --env-file /srv/nu_app/.env run --rm --no-deps --entrypoint /nuctl api <サブコマンド>`。
- Owner不在・ロックアウト: `nuctl recover-owner`（[OPERATIONS](OPERATIONS.md)「Owner緊急復旧」）。

## 12. 代表者・管理者が交代するときの引き継ぎ

**引き継ぎ前の準備（現任）**: 1) この文書の「（要記入）」を埋める。2) 後任に、下の「アカウントと権限」を渡す／招待する。3) 後任と一緒に§9.3（復元検証）と§8（承認の操作）を1回やってみる。

**アカウントと権限の一覧（交代のたびに見直す）**

| 対象 | 何の権限か | 交代の手順 |
|---|---|---|
| GitHub Organization `nu-digital` | リポジトリ・Actions・Secrets・Deploy keys・GHCR | 後任を**Owner**に追加 → 現任をOwnerから外す（Ownerが最低2人いる状態を保つ） |
| GitHub 環境`production`の必須レビュアー | デプロイの承認 | 後任を追加（現任を外す前に）。承認者が0人だとデプロイが止まる |
| GitHub PAT（GHCR読み取り） | サーバーがイメージをpull | 後任が新しいPATを作り、サーバーで`docker login ghcr.io`（§6.4）。現任のPATを削除 |
| さくらのVPS（契約者のアカウント） | サーバーの電源・シリアルコンソール・パケットフィルター・**料金** | 契約者の変更（さくらの手続き）か、アカウント情報の安全な引き継ぎ。**支払い方法を後任のものに切り替える** |
| Cloudflare | DNS | 後任をメンバーに追加（権限はDNS編集）。現任を外す |
| ドメインのレジストラ | `nu-digital.jp`の所有・更新 | 登録者情報・請求先の変更（レジストラの手続き）。**ここが最も重要（ドメインを失うと全て止まる）** |
| サーバーのSSH | `ubuntu`での管理 | §5（後任の鍵を追加→確認→現任の鍵を削除）。`ubuntu`のパスワード（シリアルコンソール用）は、後任が変更（`sudo passwd ubuntu`）。パスワード管理は組織で決めた方法（パスワードマネージャー等）で |
| Discord（運用チャンネルのWebhook・Bot） | 通知 | Webhookを後任の管理するチャンネル設定で作り直す（§7）。Botのtokenを使う場合は、Developer Portalの所有者を移す |
| アプリのOwner | 内部ポータルの最高権限 | 管理画面の二段階移譲（現Ownerが申請→24時間→後任が承諾）。緊急時は`nuctl recover-owner` |
| Claude Code等のAI | 構築・開発の補助 | `claude-nu_app-ops`鍵の削除（§5）。AIにサーバー権限を与え続けない |

**引き継ぎ後の確認**: 後任が (1) SSHで入れる、(2) Actionsの承認画面を開ける、(3) Discordの通知を受け取れる、(4) 管理画面にOwnerでログインできる、(5) この文書を読んで§8・§9・§11の手順を実行できる。去る人のアクセス（鍵・PAT・Webhook・各アカウントの権限）が**すべて削除・失効**していること。

## 13. 実機検証の結果（2026-11-26・本番ではない試験環境）

試験は本番の永続領域とは別のDockerプロジェクト（`nu_trial`・`/srv/nu_trial`）で行い、終了後にコンテナ・volume・ネットワーク・イメージ・ディレクトリを**すべて削除**した（本番のデータ・設定には触れていない）。イメージはVPS上で試験用にビルドした（本番はCIがビルドしGHCRから取得する）。

| 項目 | 結果 |
|---|---|
| ビルド（api・bot・migrate・web・admin。※ぬる（agent）の追加前の試験） | 全て成功（4コアで数分） |
| 起動（`compose.prod.yaml`） | db→migrate→api→bot→web→adminの順に起動し全て healthy |
| アイドル時のメモリ | api 7MiB・web 37MiB・admin 35MiB・bot 4MiB・db 31〜35MiB（合計約120MiB）。ホスト全体の使用は約0.9GB（ページキャッシュ含む） |
| 公開サイトへ並列400リクエスト（`/blog/`・20並列） | 全て200・約6秒。web最大130MiB（上限384MiB）・api 13MiB・db 39MiB |
| 約9MBの乱数PNG（1000×3000）のアップロード・再エンコード | 201・約1.5秒。api最大約236MiB（観測。上限1GiB・GOMEMLIMIT 768MiB） |
| 既存記事の取り込み（`import-legacy --apply`、試験DB） | 新規67件・公開サイト全ルート200（トップ0.12秒・一覧0.04秒） |
| `down`→`up`（`-v`なし） | DB（記事67・画像1）・メディアのファイルが残り、公開サイトも200（永続化OK） |
| バックアップ→隔離復元検証 | バックアップ約0.6秒・復元検証約2.2秒（スキーマ12・行数・メディア整合OK）。一時コンテナは残らない |
| デプロイの予行演習（`deploy.sh`・ローカルビルドのイメージ） | 初回成功／**壊れた版（APIが起動しない）→更新前バックアップ→失敗を検知→動いていた版へ自動で戻り、公開サイト200** |
| 安全装置 | `APP_BASE_URL`がhttpで`API_INSECURE_COOKIES`が無いとAPIは起動を拒否する。Dockerのポートは127.0.0.1のみ |
| TLS・Nginx（本番） | 証明書取得（両ホスト）・自動更新の予行（dry-run）成功。HTTP→HTTPS 301・HSTS等のヘッダー・公開ホストの`/api/`が404・HTTP/2を実機で確認。**Nginx 1.24では`http2 on;`が使えない**ことを実機で発見し修正（CIのNginxも1.24.0に変更） |
| 通知 | Discord Webhookの接続テスト 204（2026-11-26） |

**初回の本番デプロイ後の検証（2026-11-26）**: PR #127のマージ→`verify`→`build`（GHCRへpush）→承認→`deploy`が成功（コミット`20692e523c2f`）。GHCRからのpull成功。公式サイト（`/`・`/blog/`・`/project/`・`/terms/`）・管理アプリ（`/`・`/login`・`/healthz`）がHTTPS・HTTP/2・証明書検証OKで200、`http://`は301、公開ホストの`/api/v1/auth/me`は404、管理ホストでは未認証の401（JSON）。外部から`5432`・`8080`・`8081`・`3000`・`53`は閉じている（開いているのは22・80・443のみ）。メモリ（デプロイ直後）: web 46MiB・admin 37MiB・api 6MiB・bot 1MiB・db 33MiB、ホスト使用約0.9GB、ディスク5.3GB/197GB。**バックアップ（systemd経由）→隔離復元検証OK**（スキーマ12）、`nu-backup.timer`有効（毎日03:00 JST）。**VPS再起動後**、5つのコンテナ・Nginx・Docker・fail2ban・ufw・全タイマーが自動で復帰し、サイトは200（約1分）。**2回目のデプロイと手動の切り戻し（2026-11-26）**: PR #129のデプロイ（更新前バックアップを自動で取得→更新→ヘルスチェック成功）、続けて`deploy`ワークフローの手動実行（`workflow_dispatch`・入力＝1回目のSHA・承認）で**1回目の版へ切り戻し成功**（`current_tag`/`previous_tag`が入れ替わり、全コンテナが旧イメージで起動・サイト200）、さらに最新版へ戻して成功。1回の切り戻しは承認から約1分。未検証: 本番での**失敗時の自動切り戻し**（壊れたイメージをGHCRへ置かない方針のため、試験環境でのみ確認済み）。

（この試験の時点で未確認だった項目は、その後の本番稼働で確認済み: 再起動後の自動起動・GHCRからのpull・`nu-backup.timer`の実行・実際のデプロイ。本番サイズ（数百〜数千記事・画像数GB）での所要時間・容量は、データが増えたら再確認する。）

## 14. 初回公開の手順（チェックリスト。2026-11-26に1〜6・10まで実施済み。今後サーバーを作り直すときの手順として残す。**各項目の実行前に運用責任者の確認を取る**）

1. [ ] 本RUNBOOKの「（要記入）」を埋めた。`production`環境の承認者・secret（4つ）・GHCRトークン・Webhookを確認した。
2. [ ] リポジトリ変数`DEPLOY_ENABLED=true`にする（**自動デプロイの有効化。確認が必要**）。mainに何かマージ（または空コミット）→ `verify`・`build`が通る → `deploy`の承認待ちになる。
3. [ ] 承認してデプロイ（**初回の本番デプロイ。確認が必要**）。ヘルスチェック成功・Discordに成功通知。
4. [ ] `sudo systemctl enable --now nu-backup.timer`。手動で1回バックアップを取り、§9.3の復元検証を実行。
5. [ ] 初期Ownerの作成（`nuctl bootstrap-owner`。表示されたtokenを本人にだけ渡す）。Owner本人がパスワードを設定してログイン。
6. [ ] 既存記事の取り込み（**本番データの移行。確認が必要**）: `nuctl import-legacy`をまずdry-run（`--apply`なし）で確認 → 問題なければ`--apply`。公式サイトで全記事・画像・日付・ギャラリー・YouTubeを目視確認。
7. [ ] 管理画面の「既存記事の投稿者」で、本人の許可を確認できた投稿者だけ公開許可を記録（それまでは「nu_digital」と表示）。
8. [ ] ブラウザー・スマホで`https://nu-digital.jp`・`https://app.nu-digital.jp`を確認。証明書・リダイレクト・ログイン。
9. [ ] 公開前のセキュリティ確認: `ufw status`・`sshd -T | grep -i passwordauth`・`ss -ltnp`（80/443/22以外が外に開いていない）・Dockerのポートが127.0.0.1のみ・`/api/v1/auth/me`が公開ホストから404。
10. [ ] §15の一時設定を解除する。

## 15. 作業の履歴・一時設定

| 日付 | 内容 |
|---|---|
| 2026-11-26 | VPS構築（SSH強化・ufw・fail2ban・自動更新・Docker・ディレクトリ・deployユーザー・deploy key）、試験環境での実機検証（§13）、DNS（Cloudflare）・さくらのパケットフィルター設定、TLS証明書取得・Nginx起動、GitHub環境`production`・Secrets・GHCRログイン・Discord Webhook設定（運用責任者）。実施: 運用責任者とClaude Code（AI開発エージェント。SSHは作業用の鍵） |
| 2026-11-26 | `DEPLOY_ENABLED=true`に設定（運用責任者の許可）。初回デプロイを開始（PR #127。結果は下に追記） |
| 2026-11-26 | **初回デプロイ成功**（承認者が承認）。バックアップタイマーを有効化。再起動後の自動起動を確認。2回目のデプロイ（PR #129）と、手動の切り戻し・再前進を実機で確認 |
| 2026-11-26 | **初期Ownerを作成**（ログインID・表示名は運用記録（Git外）に。招待tokenはサーバーのroot専用ファイルに一時保存し、本人が受け取った後に`shred`で削除。Ownerがパスワードを設定しログイン確認済み） |
| 2026-11-26 | **既存記事の取り込み（`import-legacy`）**: 運用責任者の確認のもと、取り込み直前に手動バックアップ→dry-run（新規67件）→`--apply`（新規67件）→再実行（新規0・スキップ67＝冪等）。投稿者（移行元）3件はすべて公開許可「未確認」（公開サイトでは「nu_digital」表示）。本番の`/`・`/blog/`・`/project/`等の全72ルート・記事67・画像532が基準と一致（`web-verify`）、指紋の比較は意図した差を除き一致（`/`のヒーロースライダーの表示中スライドが、実ネットワークの遅延で稀にずれて失敗する＝既知のフレーク。再実行で一致）。 |
| 2026-11-26 | **一時設定の解除・鍵の整理**: `ubuntu`の`NOPASSWD:ALL`（`/etc/sudoers.d/90-nu-setup`）を削除（`sudo`はパスワード必須。`/etc/sudoers.d/20-nu-deploy`の`deploy`用の1行は残す）。AI開発エージェントの作業用SSH鍵`claude-nu_app-ops`を`ubuntu`の`authorized_keys`から削除し、エージェントの環境の鍵ファイル（作業用・Actionsデプロイ用の秘密鍵のコピー）も削除（Actionsの鍵はGitHubのsecretにのみ存在）。以後、サーバーの管理者は`nu_app-vps-admin`鍵の運用担当のみ。 |
| 2026-11-27〜28 | **ぬるを本番に追加・有効化**: migration 00013〜00020・agentコンテナのデプロイ（運用責任者が承認）→ `.env`にぬるの設定を追記（運用責任者）→ DBロール`nu_agent`の有効化 → 全停止で起動・過去ログの取り込み（124チャンネル）→ 静かモードで会話テスト・人格の調整 → 通常モード（2026-11-28）。経緯: [NUL_LAUNCH](NUL_LAUNCH.md) |
| （未実施） | 投稿者名の公開許可の確認と記録、nu_appの通知用Botのtoken設定（ぬるのBotとは別）、無料お試し期間の終了前の本契約への移行。VPS外バックアップは**当面なし**（運用責任者の判断。2026-11-28） |

**一時設定**: なし（構築中に付けた`ubuntu`のNOPASSWD:ALLは2026-11-26に解除済み。確認: `sudo -l`でパスワードを求められる）。

## 16. ぬる（AIメンバー。Discord）の運用

仕様: [nul-agent.md](design/nul-agent.md)・決定: [DECISIONS D15](DECISIONS.md)・計画: [nul-agent-p1.md](design/nul-agent-p1.md)。`services/agent`（コンテナ`nu_app-agent-1`）。**設定（秘密・ID）が揃うまでは「無効モード」**（Discordに接続せず、Claude APIも呼ばない。healthzだけ応答）。secretを置く前にデプロイしても、他のサービスには影響しない。

**本番での有効化の手順・実機テストのチェックリスト・運用開始後の確認は [NUL_LAUNCH](NUL_LAUNCH.md)。** 以下は日常の運用の手順。

### 16.1 必要な設定（`/srv/nu_app/.env`。root・600。**運用責任者が自分で書く。チャット・Gitに出さない**）
| キー | 内容 | 秘密 |
|---|---|---|
| `NUL_DISCORD_TOKEN` | Discord Developer Portalで発行したBotのtoken（Reset Tokenで一度だけ表示。パスワードマネージャーに保存） | **秘密** |
| `NUL_ANTHROPIC_API_KEY` | Claude APIキー（ワークスペース限定・有効期限は長め。Consoleで使用上限$60・支払い方法は登録しない・auto-reloadを使わない） | **秘密** |
| `NUL_DB_PASSWORD` | DBロール`nu_agent`のパスワード（英数字のみ・32文字以上のランダム値。下の手順で同じ値をDBにも設定） | **秘密** |
| `NUL_GUILD_ID`・`NUL_TIMES_CHANNEL_ID`・`NUL_ADMIN_ROLE_ID` | DiscordのサーバーID・ぬるのtimesのチャンネルID・`/nul`を使えるAdminロールのID（Discordの開発者モードでIDをコピー） | 秘密ではない |

### 16.2 DBロール`nu_agent`の有効化（初回の1回。パスワードを画面・履歴に出さない）
migration（00013）は、`agent`スキーマと専用ロール`nu_agent`（**NOLOGIN**。`agent`スキーマだけを使え、nu_app本体のテーブルは読めない）を作る。パスワードを設定してログインを許可する:
```
sudo bash -c 'set -a; . /srv/nu_app/.env; set +a
  T=$(cat /srv/nu_app/state/current_tag)
  printf "ALTER ROLE nu_agent LOGIN PASSWORD :'"'"'pw'"'"';\n" | env NU_TAG=$T docker compose -p nu_app -f /srv/nu_app/infrastructure/compose.prod.yaml --env-file /srv/nu_app/.env exec -T db psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -v pw="$NUL_DB_PASSWORD"'
```
（`NUL_DB_PASSWORD`を`.env`へ先に書いてから実行。パスワードを変えるときも同じ手順。）設定後、`docker compose ... up -d agent`で再起動すると、設定が揃っていれば有効モードになる。

### 16.3 止め方（緊急時）
1. Discordで`/nul stop`（Adminロール。全停止）／`/nul quiet`（timesだけ黙る）／`/nul resume`。
2. 効かない・Discordに入れないとき: `sudo docker stop nu_app-agent-1`（他のサービスに影響しない。再開は`sudo env NU_TAG=$(sudo cat /srv/nu_app/state/current_tag) docker compose -p nu_app -f /srv/nu_app/infrastructure/compose.prod.yaml --env-file /srv/nu_app/.env up -d agent`）。ずっと止めるなら`.env`から`NUL_DISCORD_TOKEN`を消して`up -d agent`（無効モードになる）。
3. **tokenの漏えいの疑い**: すぐにDiscord Developer PortalでReset Token → `.env`を更新 → 再起動。APIキーはConsoleで失効 → 作り直し → `.env`を更新。

### 16.4 運用上の注意
- 費用: ぬるの実行時のClaude API（Teamプラン付属のAPIクレジット$60/月）だけ。**Consoleに支払い方法を登録しない・auto-reloadを使わない**（クレジットが尽きたら止まるだけにする）。上限はコードで守る（70%/90%/100%の段階。計画書§6）。APIキーの有効期限（ぬるが14日前から催促）。
- ログ: アプリのログにメッセージ本文を出さない。DB（`agent.messages`）にはメッセージを保存する（バックアップに含まれる）。`agent`スキーマの増え方（`agent.messages`の件数・サイズ）は月次確認に含める: `docker compose ... exec db psql ... -c "select pg_size_pretty(sum(pg_total_relation_size(c.oid))) from pg_class c join pg_namespace n on n.oid=c.relnamespace where n.nspname='agent'"`。
- 無効モードの確認: `sudo docker logs nu_app-agent-1 | head`に「無効モードで起動します」と、足りない設定の**名前**（値は出ない）が出る。

### 16.5 実機での確認手順（初回の有効化のあと。上から順に。1つでも期待と違えば`/nul stop`して報告）
前提: 16.1・16.2の設定が済み、`up -d agent`した。`docker logs nu_app-agent-1`に「Discordに接続しました」が出る（本文・tokenは出ない）。
1. **/nul status**（Adminロール）: 状態が`running`、取り込み済みのチャンネル数・件数が増えていく（過去ログは1ページごとに1秒待つのでゆっくり）。Adminでない人が実行すると断られる。
2. **メンション**: Admin以外のテスト用チャンネルで`@ぬる こんにちは`。返信が付く（誰にも通知は飛ばない）。メンションなしの発言には**応えない**。
3. **times**: ぬるのtimesで普通に話しかけると応える。スレッド内はメンションが要る。
4. **DM**: ぬるにDMすると応える。ほかの場所で話した内容をDMで出さない。
5. **画像**: 画像つきでメンション → 内容に触れる。
6. **本気出して**: `@ぬる 本気出して〇〇`（Opus。1日3回まで）。`/nul status`でなくConsole（Usage）で、sonnetとopusの使用が増えたことを確認。
7. **停止**: `/nul quiet` → timesへの自発投稿・リアクションが止まる（呼べば応える）。`/nul stop` → メンションにも応えない（リアクションも付かない）。`/nul resume`で戻る。
8. **自発投稿**: runningのとき、1日に最大3回（深夜が多め。1.5時間以上あける）、timesに独り言。Consoleの使用量で`spontaneous`相当の増加が1日数円以内。
9. **予算**: Consoleの使用上限が$60で、支払い方法が未登録・auto-reloadが無効であることを再確認。
10. 異常（応答しない・暴走・想定外の操作）: 16.3の手順で止める。

設定（`agent.settings`。通常は触らない）: `reactions.enabled`（`false`でリアクション全オフ）・`reactions.daily_cap`（既定10）・`budget.limit`相当は既定$60（付与日は1日。変更はP2で設定化）。リアクションは言葉の規則だけで付く（Claude APIは呼ばない）。予算が尽きて寝るときは、その期間に1回だけtimesに固定の文言を書く。

### 16.6 記憶（P2-1）
- ノートは`agent.notes`。確認: `... psql -c "select id, subject_user_id is not null as about_person, private, left(content,40) from agent.notes order by id desc limit 20"`（本文は個人的な内容を含み得る。画面共有に注意）。
- 「私のことを忘れて」と言われたら自動で消える。手動で消すとき: `delete from agent.notes where id = …`。特定の人を全部消すなら`delete from agent.notes where subject_user_id = <DiscordのユーザーID>`。
- Discordでメッセージが消されると、そのメッセージを元にしたノートも消える。
- DMで作ったノートはprivate（その人とのDMでだけ使う）。ログ検索にDMは含まれない。

### 16.7 日次要約（P2-2）
- 有効化すると、15分ごとにBatch API（Haiku・半額）へ要約を依頼する。初回は過去ログ全体を見積もり、**$3を超える見込みなら直近1年から**。進み具合: `... psql -c "select count(*), min(day), max(day) from agent.summaries"`。進行中のバッチ: `select value from agent.settings where key = 'summary.pending'`。
- 予算が70%を超えると、新しいバッチは送らない（進行中のものは完了を待って保存する）。Consoleの使用量では用途がBatchとして出る。
- 要約を作り直したいとき: `delete from agent.summaries where day = '2026-11-20'`（次の15分で候補に戻る）。範囲を変えるとき: `delete from agent.settings where key = 'summary.since'`（再見積もり）。
- バッチが止まったように見えるとき: `settings.summary.pending`のidをConsoleのBatchesで確認。48時間たっても終わらないものは自動で破棄して次へ進む。

### 16.8 週報・月報（P2-3）
- 週報: 毎週金曜21:00(JST)以降に、前の7日間（金〜木）の日次要約から。月報: 毎月1日12:00以降に、先月の要約と前の予算期間の使用額から。どちらもtimesに1回だけ。`/nul quiet`・`/nul stop`・予算停止中は書かない。
- 材料の日次要約が無い期間は書かずに見送る（要約の取り込みが終わるまで、初期の週報は出ないことがある）。再生成したいとき: `delete from agent.settings where key in ('report.weekly','report.monthly')`（金曜21時以降・月初12時以降なら、次の1分で書き直す）。

### 16.9 Web検索（P3-1）
- ぬるは`web_research`ツールで調べる（別の呼び出し・最大3回/依頼・一人1日5回・予算90%以上は使わない）。1回の検索は$0.01+読んだトークン。使用量は用途`web_research`で記録（`agent.api_usage`）。
- **Anthropic側の準備（運用責任者）**: ConsoleのPrivacy（またはOrganization settings）で、組織の**Web検索を有効化**する。無効だとAPIがエラーを返し、ぬるは「調べられなかった」と答える（他の機能は動く）。支払い方法・auto-reloadは引き続き設定しない。
- 止めたいとき: `/nul stop`（全部止まる）。Web検索だけ止めたいときは、Consoleで組織のWeb検索を無効にする（コード変更なしで止まる）。

### 16.10 研究日誌（P3-2）
- 毎日2件まで書く（発掘＝古い要約から・Web検索なし／調べもの＝Web検索あり。予算70%未満のときだけ）。確認: `... psql -c "select day, kind, topic, left(content,60) from agent.diary order by id desc limit 10"`。投稿はされず、気まぐれ投稿のネタになる。
- 変な内容が混じったとき: `delete from agent.diary where id = …`。ハマりを変えるとき: `update agent.state set hobby = '…'`。
- 調べもの日誌の費用の目安: 1日あたり検索最大3回（$0.03）＋トークン（数セント）。月$2〜3。止めたいときはConsoleで組織のWeb検索を無効にする（発掘日誌は動く）。

### 16.11 新メンバーへの反応・APIキー期限の催促（P3-3）
- 新しいメンバーが入ると、timesに固定の文言で一言（APIは呼ばない）。1時間に5件まで。止めたいときは`/nul quiet`。
- **APIキーの期限を設定する**（キーを発行したら必ず）: `... psql -c "insert into agent.settings (key, value) values ('apikey.expires', '\"YYYY-MM-DD\"') on conflict (key) do update set value = excluded.value"`（日付はConsoleで確認した期限）。14日前から毎日夜、timesで催促する。更新したら新しい日付に書き換える。
- 必要な権限: Bot側でGuild Members Intent（特権）が有効であること（P0で設定済みの前提。無効だと参加イベントが来ない）。

### 16.12 リマインダー（P5-1）
- 使い方: 「明日の10時に会議のリマインドして」とぬるに頼む（メンション・DM・times）。依頼した場所に、依頼した本人へメンションして通知する。「リマインダー見せて」「さっきのやめて」で確認・取り消し。1人10件まで、繰り返しは未対応。
- 全停止（`/nul stop`）中は届かず保留され、再開後に届く（遅れた旨が付く）。`/nul quiet`中は届く。
- 確認・手動の削除: `... psql -c "select id, user_id, channel_id, remind_at, status, attempts from agent.reminders order by remind_at"`、`delete from agent.reminders where id = …`。`failed`は送れなかったもの（チャンネルの削除・権限の変更など）で、3回失敗すると残る。

### 16.13 内省（P2-4）
- 毎晩、前日の要約から気分・一般のノート・明日の話題を更新する（Batch API・1日数円未満）。確認: `... psql -c "select day, kind, topic from agent.diary where kind='intro' order by id desc limit 7"`。進行中: `select value from agent.settings where key = 'introspect.pending'`。
- 検証に通らない出力は捨てて、ログに「読めませんでした」と出る。変なノートが入ったとき: `delete from agent.notes where id = …`。

### 16.14 公開・非公開チャンネルの扱い（運用前の見直しで追加）
- ぬるはBotの管理者権限で全チャンネルを読み・記録するが、**@everyoneが見られないチャンネル**（運営だけのチャンネルなど）の内容は、ログ検索・要約・日誌・週報・内省に使わない。判定は「サーバー全体の@everyoneの閲覧権限＋チャンネルの上書き」（スレッドは親、非公開スレッドは非公開）。5分ごとに再計算する。
- 確認: `... psql -c "select channel_id, bool_or(is_public) as public, count(*) from agent.messages where kind='guild' group by 1 order by 3 desc limit 20"`。意図と違うチャンネルがあれば、Discordのチャンネル権限（@everyoneの「チャンネルを見る」）を確認する。
- チャンネルを公開→非公開に変えると、**新しいメッセージ**から非公開になる。すでに作られた要約・日誌・ノートに残った内容は自動では消えない（必要なら`delete from agent.summaries where channel_id = …`）。

### 16.15 最初の挨拶（通常モードへの移行時）
- `/nul resume`で通常モードにすると、1分以内に、ぬるがtimesへ自分で考えた最初の挨拶を1回だけ書く（団体について、公開チャンネルの記録から分かる範囲で触れる）。確認: `... psql -c "select key, value from agent.settings where key = 'intro.posted'"`（`"done": true`なら投稿済み）。
- 書かせたくないとき: 通常モードにする前に`insert into agent.settings (key, value) values ('intro.posted', '{"done": true}') on conflict (key) do update set value = excluded.value`。もう一度書かせたいとき: `delete from agent.settings where key = 'intro.posted'`（通常モードのまま次の1分で書く）。
- 挨拶の内容に問題があるときは、`/nul stop`で止めて、timesの該当メッセージをDiscordで削除する（ぬるは自分の発言を削除できないので、人が消す）。

## 17. 会計機能（予算・支出・領収書・台帳）の運用

手順・障害対応・引き継ぎは [ACCOUNTING](ACCOUNTING.md)。VPSの`.env`に置く値（Google連携。値はGit・ログ・チャットに出さない）: `GOOGLE_OAUTH_CLIENT_ID`・`GOOGLE_OAUTH_CLIENT_SECRET`・`GOOGLE_OAUTH_REFRESH_TOKEN`・`DRIVE_RECEIPTS_ROOT_FOLDER_ID`・`SHEETS_LEDGER_ID`・`SHEETS_LEDGER_TAB`・`SHEETS_SYNC_MODE`（既定off）。ぬるのDM由来データの削除（起動時の`PurgeDMData`・件数は`agent.settings`の`dm_purge.last`）とBotの権限の判断は [design/phase3-nul-safety.md](design/phase3-nul-safety.md)。
