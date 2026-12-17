# M365 Copilot2API

<p align="center">
  <img src="https://img.shields.io/github/license/HEXUXIU/M365-Copilot2API" alt="License">
  <img src="https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go" alt="Go Version">
  <img src="https://img.shields.io/badge/API-OpenAI%20Compatible-412991?logo=openai" alt="OpenAI Compatible">
  <img src="https://img.shields.io/badge/API-Anthropic%20Compatible-FF6B6B?logo=anthropic" alt="Anthropic Compatible">
</p>

<p align="center">
  <strong>Microsoft 365 Copilot → OpenAI / Anthropic 互換 API ゲートウェイ</strong>
</p>

<p align="center">
  <a href="README.md"><b>日本語</b></a>
  ·
  <a href="README.en.md"><b>English</b></a>
</p>

M365 Copilot2API は Go で書かれたセルフホスト型ゲートウェイであり、Microsoft 365 Copilot 法人サブスクリプションの背後にある **ChatHub 独自プロトコル**（WebSocket）を、標準的な **OpenAI / Anthropic 互換 API** へ変換します。Claude Code、OpenCode、Cursor や、あらゆる OpenAI クライアントから使い慣れた形式でそのまま M365 Copilot を呼び出せます。

動作原理の概要：**ChatHub 独自プロトコル ⇄ OpenAI / Anthropic 互換 API**。接続ハンドシェイク、ハートビート維持、イベントストリーム解析、ツール呼び出し変換はすべて `internal/chathub` 層にカプセル化されており、外部には `/v1/chat/completions` や `/v1/messages` などの標準エンドポイントのみを公開します。

アカウント認証（OAuth/PKCE）、API キー管理、プロキシプール、クラウド会話管理、使用量統計、モデルテストを網羅した完全な Web 管理コンソールを同梱しており、個人のセルフデプロイ・セルフホスト運用に適しています。

> ⚠️ **免責事項（必ずお読みください）**
>
> - 本プロジェクトは **Microsoft の公式製品ではなく**、Microsoft、OpenAI、Anthropic およびその関連会社とは**いかなる提携・協力関係もありません**。
> - サードパーティのアカウントプールやプロキシ転送などを用いて M365 サービスへ接続する行為は、**サービス提供元の利用規約（ToS）に違反する可能性があります**。これにより生じる一切の結果は利用者の自己責任となります。
> - 現地の法令および対象プラットフォームの利用規約（ToS）を遵守してください。
> - 本プロジェクトは**個人の学習および研究目的のみ**を対象としており、**商用転売や大規模運用への利用を禁止**します。
> - アカウントの凍結やデータ損失などのいかなる損害についても、本プロジェクトのメンテナーおよびコントリビューターは**一切の責任を負いません**。

## 画面プレビュー

<p align="center"><img src="docs/screenshots/02-dashboard.png" alt="ダッシュボード" style="max-width:860px;border-radius:12px;box-shadow:0 8px 32px rgba(0,0,0,.18)"></p>

<table>
  <tr>
    <td align="center" width="33%"><img src="docs/screenshots/01-login.png" alt="ログイン画面" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>ログイン</b></sub></td>
    <td align="center" width="33%"><img src="docs/screenshots/03-usage.png" alt="使用量統計" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>使用量統計</b></sub></td>
    <td align="center" width="33%"><img src="docs/screenshots/04-accounts.png" alt="アカウント管理" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>アカウント管理</b></sub></td>
  </tr>
  <tr>
    <td align="center" width="33%"><img src="docs/screenshots/05-apikeys.png" alt="API Keys" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>API Keys</b></sub></td>
    <td align="center" width="33%"><img src="docs/screenshots/06-conversations.png" alt="会話管理" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>会話管理</b></sub></td>
    <td align="center" width="33%"><img src="docs/screenshots/07-proxies.png" alt="プロキシプール" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>プロキシプール</b></sub></td>
  </tr>
  <tr>
    <td align="center" width="33%"><img src="docs/screenshots/08-settings.png" alt="設定" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>設定</b></sub></td>
    <td align="center" width="33%"><img src="docs/screenshots/02-dashboard.png" alt="ダッシュボード" style="border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.12)"><br><sub><b>ダッシュボード</b></sub></td>
  </tr>
</table>

## 主な機能

| 機能 | 説明 |
|------|------|
| OpenAI 互換 `/v1/chat/completions` | ストリーミング出力および function calling に対応 |
| OpenAI Responses `/v1/responses` | Responses プロトコル互換（Codex などのクライアント向け） |
| Anthropic 互換 `/v1/messages` | Claude Code / Cursor から直接接続可能 |
| SSE ストリーミング出力 | リアルタイムに逐次返却（`stream: true`） |
| ツール呼び出し変換 | OpenAI function calling ⇄ M365 ツールプロトコル（`router` プランニングモードで動作確認済み。詳細は [レポート 09](docs/har-mining/09-tool-planning-modes.md) を参照） |
| コンテンツキーによるセッション再利用 | 会話コンテキストをキーにクラウド会話を再利用し、ヒット時は差分メッセージのみ送信（DeepSeek のコンテキストキャッシュに相当） |
| 明示的なセッションバインド | `X-M365-Session-Id` ヘッダーで継続するセッションを明示的に指定 |
| 自動クリーンアップ | アイドル時間（デフォルト 2 時間）または保持件数上限に応じてクラウド会話を回収 |
| マルチアカウント管理 | PKCE 認証 + ラウンドロビン + 自動フェイルオーバー |
| API キー管理 | コンソールでの作成・無効化・再表示 |
| プロキシプール | HTTP / HTTPS / SOCKS5 プロキシのローテーション、ヘルスチェック、失敗時クールダウン |
| 使用量統計 | キー / アカウント / モデル / エンドポイント別に集計（`usage.jsonl`） |
| キャッシュヒット統計 | ヒット率・節約トークン数のダッシュボード |
| マルチモーダル入力 | 画像などの添付に対応（base64 data URL / https URL）。M365 へのアップロードとメッセージ注釈の注入を自動化 |
| 画像生成 | `/v1/images/generations` |
| Web コンソール | アカウント・API キー・プロキシプール・モデル・会話・ログを一画面で管理 |

## アーキテクチャ

```
┌──────────────┐    OpenAI / Anthropic    ┌────────────────────────┐    ChatHub    ┌──────────────┐
│ Claude Code  │ ───────────────────────► │     ゲートウェイ        │ ────────────► │ M365 Copilot │
│ OpenCode     │   /v1/chat/completions   │ (Go, m365-copilot2api) │  WebSocket    │ (クラウド会話) │
│ 任意の OpenAI │   /v1/messages           │     internal/web       │  internal/    │              │
│ クライアント  │   /v1/responses          │                        │  chathub      │              │
└──────────────┘                          └────────────────────────┘               └──────────────┘
```

- **プロトコル層（`internal/chathub`）**：M365 Copilot ChatHub の WebSocket 独自プロトコル（接続確立、ハートビート維持、ストリームイベント解析：ストリーミングトークン・ツール呼び出し・マルチモーダル入力）をカプセル化し、上位層には統一されたイベントインターフェースのみを公開します。
- **セッション解決（`internal/web/session_resolver.go`）**：マルチアカウント環境で各クライアントリクエストを固定のアカウントおよびクラウド会話へ安定して解決し、コンテンツキーによるセッション再利用を実現します（原理は後述）。
- **アカウントラウンドロビン＆フェイルオーバー**：複数アカウント間でトラフィックを分散し、認証切れや接続断などの障害発生時は自動的に次の利用可能なアカウントへ切り替えてリトライします。

## クイックスタート

### 動作要件

- Go 1.23+（`go.mod` で宣言されている最小バージョン）
- Windows / Linux 対応。Windows ではリポジトリ同梱の `manage.py` によるライフサイクル管理を推奨します。

### ビルド済みバイナリ（推奨）

[GitHub Releases](https://github.com/HEXUXIU/M365-Copilot2API/releases) から対象プラットフォームのバイナリをダウンロードします：

| プラットフォーム | アーキテクチャ | ファイル |
|------|------|------|
| Linux | x86_64 / arm64 / i386 | `m365-copilot2api-linux-{amd64,arm64,386}` |
| Windows | x86_64 / arm64 / i386 | `m365-copilot2api-windows-{amd64,arm64,386}.exe` |
| macOS | x86_64 / arm64 | `m365-copilot2api-darwin-{amd64,arm64}` |

```bash
# Linux / macOS の例
chmod +x m365-copilot2api-linux-amd64
./m365-copilot2api-linux-amd64
```

```powershell
# Windows の例
.\m365-copilot2api-windows-amd64.exe
```

### ソースからのビルド

```powershell
git clone https://github.com/HEXUXIU/M365-Copilot2API.git
cd M365-Copilot2API

# 管理者パスワードを設定（任意、デフォルト admin123）。本番環境では必ず強力なパスワードを設定してください
$env:M365_ADMIN_PASSWORD = "your_strong_password"

go build -o m365-copilot2api.exe ./cmd/server
```

```bash
# Linux / macOS
export M365_ADMIN_PASSWORD=your_strong_password
go build -o m365-copilot2api ./cmd/server
```

### 起動

Windows では `manage.py` で起動できます（デフォルトでバックグラウンド起動し、ログは `server.log` / `server-error.log` に出力されます）：

```powershell
python manage.py start    # バックグラウンド起動（デフォルト待受 0.0.0.0:4141）
python manage.py status   # 稼働状態を確認
python manage.py logs     # 直近のログを確認（引数 N で行数を指定可能）
python manage.py err      # エラーログを確認
python manage.py stop     # サービスを停止
```

> `manage.py` 内部にはリポジトリの絶対パス（`D:\M365-Copilot2API\m365-copilot2api.exe` 等）がハードコードされています。別のディレクトリへクローンした場合は、事前にスクリプト先頭のパス定数を修正し、ビルドを完了させてから実行してください。

バイナリを直接実行した場合、デフォルトではローカルの `http://127.0.0.1:4141` のみで待ち受けます。環境変数 `M365_LISTEN` で変更可能です。

### Docker デプロイ

> 公式では Dockerfile をサポートしていません。コンテナ化が必要な場合は、ビルド済みバイナリまたはソースから独自にイメージを構築するか、Discussions でコミュニティ事例を参照してください。

### 初期設定と初回呼び出し

ブラウザで管理コンソール（デフォルト `http://127.0.0.1:4141`）を開きます：

1. 管理者パスワードでログインします（初回ログイン時は**パスワード変更が必須**です。デフォルトパスワードは `admin123`）。
2. 「アカウント」ページで**認証を開始**をクリックします：
   - 新しいポップアップウィンドウが開き、Microsoft のサインインページへ遷移します。
   - ご自身の M365 アカウントでサインインを完了します。
   - サインイン完了後、ポップアップに空白ページまたはエラーページが表示されますが、**これは正常です**（コールバック URL は実際の Web サイトではないためであり、この時点では認証は**まだ完了していません**）。
   - ポップアップウィンドウの**アドレスバー**から完全な URL（`code=...&state=...` パラメータを含む）をコピーします。
   - コンソールに戻り、コピーした URL を「コールバック URL」欄に貼り付けて「確認して追加」をクリックします。
   - ブラウザがポップアップをブロックした場合は、このサイトのポップアップを許可して再試行してください。
3. 認証成功後、「API キー」ページで**最初の API キーを作成**します。
4. 下記の API 使用例で動作を確認します。

> 複数の M365 アカウントがある場合は認証を繰り返すことで追加できます。ゲートウェイはラウンドロビン＋フェイルオーバーで全アカウントを自動スケジューリングします。

## 設定リファレンス

設定はすべて環境変数で行えます（`.env.example` をテンプレートとして利用可能）。起動時は明示的に設定された環境変数が優先されます。

### コア設定

| 環境変数 | デフォルト値 | 説明 |
|------|--------|------|
| `M365_LISTEN` | `127.0.0.1:4141` | リッスンアドレス（`manage.py` と Docker では `0.0.0.0:4141`） |
| `M365_ADMIN_PASSWORD` | `admin123` | 管理者パスワード（初回ログイン時に変更必須） |
| `M365_DATA_DIR` | `~/.config/m365-copilot2api` | データディレクトリ（トークン・キー・使用量などを集約保存。`manage.py` では `data/`） |
| `M365_CONFIG` | `~/.config/m365-copilot2api/accounts.json` | アカウント設定ファイルのパス |
| `M365_SESSION_TTL_MINUTES` | `120` | セッションバインドの有効期限（分）。期限切れ後は `sessions.json` から削除 |
| `M365_CONTEXT_TTL_MINUTES` | `120` | コンテキスト指紋の再利用ウィンドウ（分） |
| `M365_CONTEXT_SIMILARITY` | `0.6` | コンテキスト類似度による再利用しきい値（0〜1、Jaccard 類似度） |
| `M365_LOG_LEVEL` | `info` | ログレベル |
| `M365_ACCOUNT_DEFAULT_CONCURRENCY` | `8` | 1 アカウントあたりの同時上流呼び出し上限（他のアカウントは継続してリクエスト処理可能） |
| `M365_PUBLIC_IDENTITY_POLICY` | `false` | 公開アイデンティティポリシーのマスタースイッチ。Microsoft リバースプロキシ経由で明示的に `true` にした場合のみ、アイデンティティプリセットおよび本文・推論・引用・ストリームのクレンジングを有効化 |

### 自動クリーンアップ

クラウド会話は「キャッシュエントリ」として扱われます。セッションがヒットするたびに有効期限が延長され、長期間アイドル状態または上限件数を超えた会話はバックグラウンドループによって回収されます。

| 環境変数 | デフォルト値 | 説明 |
|------|--------|------|
| `M365_AUTO_CLEANUP` | 有効 | クラウド会話の自動クリーンアップスイッチ（`0` / `false` / `no` / `off` で無効化） |
| `M365_AUTO_CLEANUP_INTERVAL_MINUTES` | `30` | スキャン間隔（分） |
| `M365_AUTO_CLEANUP_MAX_AGE_HOURS` | `2` | 回収対象となるアイドル時間（時間） |
| `M365_AUTO_CLEANUP_KEEP_N` | `100` | 保持するクラウド会話の最大件数 |

| 環境変数 | デフォルト値 | 説明 |
|------|--------|------|
| `M365_CLEANUP_MODE` | `after_response` | ローカル会話インデックスのクリーンアップモード（`after_response` / `keep_n` / `max_age`） |
| `M365_CLEANUP_KEEP_N` | `5` | `keep_n` モード時の保持件数 |
| `M365_CLEANUP_MAX_AGE_HOURS` | `24` | `max_age` モード時の保持期限（時間） |

### ツール・推論

| 環境変数 | デフォルト値 | 説明 |
|------|--------|------|
| `M365_TOOL_PLANNING_MODE` | `router` | ツールプランニングモード：`router`（ゲートウェイルーター計画）/ `native`（クラウドネイティブ計画） |
| `M365_MAX_TOOL_CALLS_PER_TURN` | `1` | 1 ターンあたりの最大並列ツール呼び出し数（副作用のある操作は自動的に直列化） |
| `M365_MAX_TOOL_ROUNDS` | `16` | 1 リクエストあたりの最大ツール実行ラウンド数 |
| `M365_CONTEXT_WINDOW` | `128000` | コンテキストウィンドウサイズ |
| `M365_MAX_OUTPUT_TOKENS` | `16384` | 最大出力トークン数 |
| `M365_CHAT_TIMEOUT_SECONDS` | `120` | チャットタイムアウト（秒） |
| `M365_IMAGE_TIMEOUT_SECONDS` | `150` | 画像処理タイムアウト（秒） |

### プロキシプール・認証

| 環境変数 | デフォルト値 | 説明 |
|------|--------|------|
| `M365_PROXY_POOL` | 空 | プロキシ一覧（カンマまたは改行区切り、http / https / socks5 対応） |
| `M365_PROXY_INSECURE_TLS` | — | 自己署名プロキシ証明書を信頼する（`1` / `true`） |
| `M365_PROXY_HEALTH_URL` | デフォルトプローブ先 | プロキシのヘルスチェック対象 URL |
| `M365_BROWSER_CLIENT_ID` / `M365_BROWSER_AUTHORITY` / `M365_BROWSER_REDIRECT_URI` / `M365_BROWSER_SCOPE` | 組み込み | ブラウザ PKCE 用の OAuth 設定 |
| `M365_DEVICE_CLIENT_ID` / `M365_DEVICE_AUTHORITY` / `M365_DEVICE_SCOPE` | 組み込み | Device Code 用の OAuth 設定 |
| `M365_CLIENT_ID` / `M365_AUTHORITY` / `M365_REDIRECT_URI` / `M365_SCOPE` | 組み込み | レガシー設定との互換用（フロー専用変数が未設定時のフォールバック） |

### データファイル

| 環境変数 | 説明 |
|------|------|
| `M365_TOKEN_CACHE` | トークンキャッシュファイル（未設定時はデータディレクトリ内に保存） |
| `M365_SESSION_CACHE` | セッションバインドキャッシュファイル（デフォルト `sessions.json`） |
| `M365_CONVERSATION_CACHE` | ローカル会話インデックス（デフォルト `conversations.json`） |
| `M365_API_KEYS` | API キー保存ファイル |
| `M365_USAGE_LOG` | 使用量統計ログ（デフォルト `{data_dir}/usage.jsonl`） |
| `M365_DEBUG_LOG` | デバッグログファイル（リクエスト / レスポンスのメタデータ） |

## 使用例

### 基本チャット（OpenAI 形式）

```bash
curl http://127.0.0.1:4141/v1/chat/completions \
  -H "Authorization: Bearer YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5.6-sol",
    "messages": [{"role": "user", "content": "こんにちは"}]
  }'
```

### ストリーミング出力

```bash
curl http://127.0.0.1:4141/v1/chat/completions \
  -H "Authorization: Bearer YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5.6-sol",
    "messages": [{"role": "user", "content": "1+1=?"}],
    "stream": true
  }'
```

### セッションの明示指定（コンテンツキー再利用 + 差分送信）

同じ `X-M365-Session-Id` を付与したリクエストは同一のクラウド会話にバインドされ、ヒット時はゲートウェイが追加された履歴のみを上流へ送信します：

```bash
curl http://127.0.0.1:4141/v1/chat/completions \
  -H "Authorization: Bearer YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -H "X-M365-Session-Id: my-project-session" \
  -d '{"model":"gpt-5.6-sol","messages":[{"role":"user","content":"先ほどの議論を続けてください"}]}'
```

### マルチモーダル画像入力（OpenAI 形式）

クライアントからは標準的な OpenAI の `image_url` 形式で画像を渡すだけです。ゲートウェイが自動的に M365 の `UploadFile` エンドポイントへ画像をアップロードし、ChatHub メッセージにファイル注釈を注入します（クライアント側で上流の詳細を意識する必要はありません）：

```bash
# base64 data URL 方式
curl http://127.0.0.1:4141/v1/chat/completions \
  -H "Authorization: Bearer YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5.6-sol",
    "messages": [{
      "role": "user",
      "content": [
        {"type": "text", "text": "この画像は何色ですか？"},
        {"type": "image_url", "image_url": {"url": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB..."}}
      ]
    }]
  }'
```

https の画像 URL を直接指定することも可能です（パブリックアドレス限定・SSRF 防御付き。ローカル画像は data URL を使用してください）。Responses プロトコルの `input_image` / `input_file` にも対応しています。

### Anthropic 形式（Claude Code / Cursor）

```bash
curl http://127.0.0.1:4141/v1/messages \
  -H "x-api-key: YOUR_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-5.6-sol","max_tokens":1024,"messages":[{"role":"user","content":"こんにちは"}]}'
```

上流から返却される推論内容（ChainOfThought）は Anthropic の `thinking` ブロックにマッピングされ、Claude Code 上でも正常に表示・利用できます。

## Claude Code との連携

`~/.claude/settings.json` の `env` でゲートウェイを指定します：

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "http://127.0.0.1:4141",
    "ANTHROPIC_MODEL": "gpt-5.6-sol",
    "ANTHROPIC_API_KEY": "m365_あなたのキー"
  }
}
```

OpenAI / Anthropic の `base_url` 設定に対応したその他のクライアント（OpenCode、Cursor、Codex など）も同様に、`BASE_URL` をゲートウェイへ向けるだけで利用できます。

> 作者はいかなるサードパーティ製 Agent フレームワークとの互換性対応やトラブルシューティングも行いません。必要に応じて各自で調整してください。

コンソールの「API キー」ページにある「API キーを使用」モーダルから、Claude Code 用の `settings.json` 設定やターミナル環境変数を直接生成・コピーできます。

> ⚠️ **認証競合の注意**：システム環境変数に `ANTHROPIC_API_KEY` が残っている場合や、`ANTHROPIC_AUTH_TOKEN` を併用している場合、Claude Code が「認証が機能しない可能性があります」と警告することがあります。`settings.json` の `env` で上書きするか、システム環境変数側の `ANTHROPIC_*` を削除してどちらか一方に統一してください。

## 利用可能なモデル

ゲートウェイにはデフォルトのモデルマッピングが組み込まれています（コンソールの「設定」ページで追加・削除およびデフォルト推論レベルの調整が可能）：

| モデル | デフォルト推論レベル | 説明 |
|------|-------------|------|
| `gpt-5.6-reasoning` | `medium` | 推論モデル |
| `gpt-5.5` / `gpt-5.4` / `gpt-5.3` / `gpt-5.2` | `medium` | 高速モデル（`reasoning_effort` で段階切替可能） |
| `flux-3` / `flux-4` | - | 画像生成モデル（`/v1/images` の画像生成パイプラインを使用） |

- モデルマッピングは公開モデル名を上流の tone へ変換します。コンソールからマッピングの追加・削除やデフォルト推論レベルの調整ができます。
- 推論強度は OpenAI 互換の `reasoning_effort` パラメータ（`none/minimal/low/medium/high/xhigh`）で調整します（架空のモデル名による段階分けは廃止）。
- M365 サブスクリプションに新規追加されるモデル名（`gpt-5.2`、`gpt-5.4`、`codex` 系など）は実際のカタログに準拠し、コンソールから設定・追加できます。

## コンテンツキーによるセッション再利用の仕組み

マルチアカウント環境では、ゲートウェイが「コンテンツキー（context key）」を用いてリクエストを既存のクラウド会話へ再利用します。DeepSeek のコンテキストキャッシュに相当する仕組みで、**同一の会話コンテキストに対して 1 本のクラウドセッションのみを維持し、ヒット時は増分の新規メッセージだけを送信**します。これによりコンテキスト再構築のオーバーヘッドを削減し、マルチターンのツール利用体験も向上します。コア実装は `internal/web/session_resolver.go` にあります。

クライアントリクエストを受信すると、`.Resolve()` は以下の優先順位で再利用するセッションを決定します：

1. **明示的セッション（`X-M365-Session-Id`）**：リクエストヘッダーで明示指定されたセッション ID が最優先となり、他の識別ロジックを通さず呼び出し側の指定通りにクラウド会話へ接続します。
2. **コンテンツキー前方一致ヒット**：リクエストのメッセージ列が、記録済みセッションの履歴と**完全一致**（直近 3 件のメッセージから算出するコンテンツ指紋）する場合、そのセッションとクラウド会話をそのまま再利用します。このとき返される `HistoryLen` は「クラウド会話に既に含まれるメッセージ件数」を表し、上位層は `messages[HistoryLen:]` の差分のみを送信します。
3. **類似度フォールバック**：厳密な前方一致でなくても、直近アクティブ（`M365_CONTEXT_TTL_MINUTES` ウィンドウ内）なセッションの末尾メッセージとの類似度がしきい値（`M365_CONTEXT_SIMILARITY`、デフォルト 0.6）を超えた場合はそのセッションを再利用します（この場合、差分境界が不明なため全量を送信します）。
4. **新規作成フォールバック**：いずれにも一致しない場合、`user` フィールド / IP+UA 指紋またはラウンドロビンにより適切なアカウントへ割り当て、新しいセッションを作成します。

この設計により以下の特性が得られます：

- **クロス IP / クロスアカウント再利用**：コンテンツ指紋がグローバルに一意な主キーとなるため、送信元を問いません。端末や M365 アカウントが変わっても、会話コンテキストが一致すれば同じクラウドセッションを引き継げます。
- **差分のみ送信**：厳密な前方一致ヒット時は新規メッセージのみを補完送信するため、クラウド会話をコンテキストキャッシュとして活用できます。
- **永続化とクリーンアップ連動**：セッションバインドは `sessions.json`（パーミッション `0600`）に永続化され、有効期限は `M365_SESSION_TTL_MINUTES` で制御されます。長期間ヒットしないセッションは自動クリーンアップにより同じウィンドウ（デフォルト 2 時間）で回収されます。

## コンテンツの自動クリーンアップ

クラウド会話は「キャッシュエントリ」として扱われます：**セッションヒット＝有効期限の更新、アイドル＝期限切れ**。バックグラウンドループはデフォルト 30 分ごとに以下を回収します：

- アイドル時間が `M365_AUTO_CLEANUP_MAX_AGE_HOURS`（デフォルト 2 時間）を超過したクラウド会話
- 保持件数上限 `M365_AUTO_CLEANUP_KEEP_N`（デフォルト 100 件）を超過した最も古い会話

**以下の会話は決して回収されません**：ホワイトリスト登録済みの会話、アクティブなセッションバインドから参照されている会話、直近で使用されたユーザーセッション。クラウド会話を削除する際はローカルインデックスとセッションバインドも連動してクリアし、削除済み会話の再利用によるセッション混線やエラー（ゴーストセッション）を防止します。詳細は `internal/web/auto_cleanup.go` を参照してください。

## API エンドポイントリファレンス

### 外部公開互換エンドポイント（`/v1/*`）

| エンドポイント | メソッド | 説明 |
|------|------|------|
| `/v1/models` | GET | モデル一覧 |
| `/v1/chat/completions` | POST | チャット補完（ストリーミング / ツール呼び出し対応） |
| `/v1/responses` | POST | OpenAI Responses プロトコル |
| `/v1/messages` | POST | Anthropic Messages（`x-api-key` + `anthropic-version` が必要） |
| `/v1/images/generations` | POST | 画像生成 |
| `/v1/sessions` | GET / POST | セッションバインドの照会 / `session_id` 指定での取得・作成 |
| `/v1/sessions/{id}` | DELETE | セッションバインドの解除 |

### 管理 API（`/api/*`、管理者ログイン必須）

| エンドポイント | 説明 |
|------|------|
| `/api/admin/login` · `/logout` · `/session` | 管理画面ログイン状態 |
| `/api/admin/change-password` | 管理者パスワード変更（初回ログイン時必須） |
| `/api/admin/keys` | API キー管理（作成 / 無効化 / 再表示） |
| `/api/admin/models` · `/models/test` | モデルカタログ / 単体モデル疎通テスト（平文キー不要） |
| `/api/admin/settings` | ランタイム設定の参照・変更 |
| `/api/admin/proxy-pool` | プロキシプール管理 |
| `/api/accounts` · `/refresh` · `/delete` | アカウント管理 |
| `/api/auth/start` · `status` · `callback` | PKCE 認証フロー |
| `/api/conversations` · `/api/m365/conversations` | ローカル / クラウド会話の一覧・削除・クリーンアップ・ホワイトリスト |
| `/api/stats` · `/stats/reset` | キャッシュヒット統計 |
| `/api/usage` · `/usage/logs` | 使用量統計ダッシュボード・明細 |
| `/api/chat` · `/chat/stream` | コンソール内での即時チャット |
| `/api/health` · `/api/version` | ヘルスチェック / バージョン情報 |

## テスト

リポジトリには包括的な単体テスト（セッション解決、自動クリーンアップ、ツールルーティング、プロトコル互換性、使用量統計など）が含まれています。以下で実行できます：

```bash
go test ./...
```

デフォルトの自動クリーンアップのアイドル時間が 2 時間であること（`internal/web/auto_cleanup_test.go`）、コンテンツキー前方一致時に差分のみ送信されること（`session_resolver_test.go`）、Responses / Anthropic プロトコルのイベント順序などが検証されます。

## ディレクトリ構成

```
M365-Copilot2API/
├── cmd/server/            # エントリポイント、HTTP サーバー起動
├── internal/
│   ├── web/               # HTTP ルーティング、セッション解決、自動クリーンアップ、管理 API、使用量統計
│   │   ├── session_resolver.go   # コンテンツキーによるセッション再利用（4 重指紋）
│   │   ├── auto_cleanup.go        # クラウド会話の自動クリーンアップ
│   │   ├── usage.go               # usage.jsonl 使用量統計
│   │   └── ...                    # ツール呼び出し、プロトコル変換、プロキシプール、キー管理など
│   ├── chathub/           # M365 Copilot ChatHub WebSocket クライアント
│   ├── auth/              # OAuth / PKCE
│   ├── mcp/               # MCP ツールゲートウェイ（SSE / JSON-RPC）
│   └── outbound/          # HTTP プロキシプール
├── web/                   # 管理コンソール（純粋な HTML / JS シングルページ）
├── scripts/               # 運用・検証スクリプト
│   ├── e2e_test.py        # E2E テスト
│   ├── chathub_probe.py   # ChatHub プロトコルプローブ
│   ├── genprobe.py        # 画像生成プロトコルプローブ（生フレームダンプ）
│   ├── multimodal_probe.py # マルチモーダル画像入力プローブ（アップロード＋注釈フロー）
│   ├── test-recorder.ps1  # Windows テスト録画
│   └── m365-upload-forensic-trace.user.js  # アップロード検証スクリプト
├── docs/screenshots/      # 画面スクリーンショット
├── manage.py              # start / stop / status / logs / err プロセス管理
├── docker-compose.yml · Dockerfile
└── data/                  # 実行データ（M365_DATA_DIR で指定）
```

## セキュリティ上の注意

- **デフォルトはローカル待受のみ**：バイナリ直接起動時はデフォルトで `M365_LISTEN=127.0.0.1:4141` です。外部公開する場合は必ず TLS 終端リバースプロキシ（Nginx / Caddy 等）を経由し、SSE および WebSocket 向けに長時間接続と `proxy_buffering off` を設定してください。
- **初回ログイン時のパスワード変更強制**：デフォルトパスワードまたは初期パスワードで初回ログインした直後に管理者パスワードの変更が必須です。
- **キー露出の最小化**：作成した API キーはコンソール上から再表示できるため、管理コンソールへのアクセス権を厳重に保護してください。
- **データファイルのパーミッション**：アカウント認証情報、トークンキャッシュ、セッションバインド、API キーなどのデータファイルは `0600` で書き込まれます。データディレクトリには `0700` を推奨します。定期的にバックアップを取得してください。

## よくある質問（FAQ）

**Q1：クラウド会話がどんどん増えるのはなぜですか？**

バックグラウンドで 30 分ごとに自動クリーンアップが実行され、アイドル状態が 2 時間（`M365_AUTO_CLEANUP_MAX_AGE_HOURS`、デフォルト 2）を超えた会話や、上限件数（`M365_AUTO_CLEANUP_KEEP_N`、デフォルト 100）を超えた古い会話が回収されます。アクティブなセッションから参照されている会話やホワイトリストの会話は回収されません。より積極的に削除したい場合はこれらの値を小さくしてください。完全無効化は `M365_AUTO_CLEANUP=0` で可能ですが、クラウド会話が無限に増加してリスク検知（風控）を招く恐れがあるため非推奨です。

**Q2：M365 アカウントを切り替えるにはどうすればよいですか？**

手動で切り替える必要はありません。複数アカウントを登録しておけば、ゲートウェイが利用可能な全アカウントへ自動ラウンドロビンし、障害発生時は次のアカウントへ自動フェイルオーバーします。アカウントを追加する場合は、コンソールから新しい PKCE 認証を行うだけです。

**Q3：Claude Code で「認証が機能しない可能性があります」と警告が出ます。**

システム環境変数に `ANTHROPIC_API_KEY` が残っているか、`ANTHROPIC_AUTH_TOKEN` を同時に設定しているため 2 種類の認証方式が競合しているのが主な原因です。`~/.claude/settings.json` の `ANTHROPIC_API_KEY` のみを残し（settings がシステム変数を上書きします）、システム環境変数側の残留設定や `AUTH_TOKEN` を削除してください。

**Q4：`X-M365-Session-Id` とは何ですか？**

ゲートウェイは通常、会話内容（コンテキスト前方一致 / 類似度）に基づいてセッションを自動再利用します。クライアント側からセッションとクラウド会話の対応付けを明示的に制御したい場合に `X-M365-Session-Id` ヘッダーを付与すると、コンテンツ指紋による優先判定を行わずその ID に直接バインドされます。

**Q5：会話が混線したりコンテキストがおかしくなったりした場合は？**

セッションバインドは期限切れ後に自動クリアされます。ローカルキャッシュとクラウドの状態がずれた場合は、コンソールの「会話管理」ページから該当のクラウド会話を手動削除してください。ゲートウェイがローカルのバインド情報も合わせて削除し、再構築します。

## コントリビューションガイド

PR を歓迎します！提出前に以下の点をご確認ください：

1. リポジトリをフォークして独立したブランチを作成し、1 つの PR で 1 つの課題に絞ってください。
2. 認証情報、Cookie、アカウントキャッシュ、ログ、ビルド成果物を絶対にコミットしないでください。
3. Go ファイルを変更した場合は事前に `gofmt -w` を実行し、提出前に `go test ./...`、`go vet ./...`、`go build ./...` をすべて通してください。
4. 挙動の変更点を明記し、新しいロジックには対応するテストを添付してください。

詳細は [CONTRIBUTING.md](CONTRIBUTING.md) を参照してください。

## ライセンス

[AGPL-3.0 with Non-Commercial API Relay Restriction](LICENSE)

**本プロジェクトを有料の API 中継サービスとして使用することを禁止します。** いかなる形態の商用 API 転売、有料プロキシ、従量課金サービスなどにも使用しないでください。大規模な本番利用のニーズがある場合は、正規の [Azure OpenAI](https://azure.microsoft.com/en-us/products/ai-services/openai-service) をご契約ください。

この制限は純粋にプロジェクトを存続させるためのものです。商用転売が行われると法的リスクによりプロジェクトが削除される恐れがあります。本プロジェクトを存続させるため、ご理解と遵守をお願いいたします。
