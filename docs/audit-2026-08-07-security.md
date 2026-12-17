# M365-Copilot2API セキュリティ監査レポート

> 監査範囲：`internal/web`、`internal/auth`、`internal/chathub`、`internal/outbound`、`internal/mcp`、`cmd/server`、`docker-compose.yml`、`Dockerfile`、フロントエンド `web/index.html`、およびディスク永続化データファイル。読み取り専用解析であり、コードは一切変更していない。
> デプロイ前提：デフォルト待受は `127.0.0.1:4141`（`cmd/server/main.go:23-26`）。`docker-compose` もループバックポートのみマッピング。以下のリスクは「インターネット公開／マルチテナントへの API キー配布」シナリオで最も顕在化しやすい。

---

## 1. 重大（Critical）

### S-1 デフォルト管理者パスワード `admin123`（未設定時に即座に乗っ取り可能）

- **リスク箇所**：`internal/web/admin_security.go:15` に定数 `const defaultAdminPassword = "admin123"` が定義されており、`loadAdminPassword`（:35-51）は `M365_ADMIN_PASSWORD` / bootstrap ファイル / 環境変数が未設定の場合に静かに `admin123` へフォールバックする（`mustChange=true` を返却）。パスワード自体は平文でファイル保存される（:52-58）。ログイン後に `POST /api/admin/change-password`（`admin_security.go:132-158`、`adminMiddleware` のホワイトリスト `server.go:157`）を呼び出せば任意のパスワードへ変更して乗っ取りが完了する。
- **悪用シナリオ**：管理者がパスワード環境変数を設定せずに公開（`go run` 直起動や secrets 未マウントのコンテナ等）した場合、攻撃者は `admin123` でログイン → 強制パスワード変更 → 長期セッション取得（`server.go:245`、7 日間）→ 全管理エンドポイントへアクセスし、全平文 API キーの取得、M365 アカウントトークンの窃取、悪意あるプロキシプールやデプロイ先の設定が可能になる。
- **推奨対策**：パスワード未設定時は起動を拒否して明確な手順を表示する、またはデフォルトパスワードを廃止して起動時にランダムパスワードを生成し対話的変更を強制する。パスワードは平文ではなくソルト付きハッシュ（argon2/bcrypt）で保存し、ログインエラーで「ユーザー不在／パスワード誤り」を区別しないこと。

### S-2 画像添付の「任意 URL ダウンロード」による SSRF

- **リスク箇所**：`internal/chathub/client.go:421-447` が添付 URL に対して `http.NewRequestWithContext(GET, a.URL)` を実行し、取得データを base64 化して Microsoft へアップロードしている。URL の出所は `/v1/chat/completions`、`/v1/messages`、`/v1/responses` のメッセージ内に含まれる任意の `image_url` / `attachment`（`internal/web/multimodal.go:28-60`、`chathub/images.go:43-53`）。スキームが `http:`/`https:` であることのみ検証しており（`data:` は base64 直送）、private / loopback / metadata アドレスのフィルタも DNS rebinding 対策もない。
- **悪用シナリオ**：有効な API キーを持つ呼び出し元がゲートウェイを内部ネットワークへの踏み台として悪用し、ローカル／内部ポートやクラウドメタデータ（`http://169.254.169.254/latest/meta-data/`）を探索、LAN 内機器や管理パネルへ GET を送信し、レスポンスボディを base64 化してバインド済み M365 セッションへアップロードさせることで情報を外部持ち出しできる。第三者サイトへの送信元偽装リクエストにも悪用可能。
- **推奨対策**：ダウンロード前に宛先 IP を解決・検証し（loopback / private / link-local / metadata 帯域を拒否し、DNS 解決後の再検証で rebinding を防止）、`https` のみかつ外部ホスト限定にするか、あるいは `data:` URL のみ許可してリモート直取得をデフォルト無効にする。

### S-3 クロスリクエスト状態に API キー単位のテナント分離がなく、マルチテナント間でデータが混線する

- **リスク箇所**：以下の 3 つのクロスリクエスト共有状態が API キー名前空間に紐付いていない：
  - `/v1/responses` の `previous_response_id` プール：プロセス全体共有のグローバルマップ `responseMessages`（`internal/web/protocol_handlers.go:242-250`、:312-314）。他者の `resp_` ID を知っていればその会話履歴を読み取って継続できる。
  - クライアントが自由に指定できる `X-M365-Session-Id`：`internal/web/session_resolver.go:225-257` でヒットすれば他者のセッションを再利用できてしまう。さらにコンテンツ前方一致（:327-349）が「同じ内容なら会話が混線する」問題を増幅させる。`/v1/chat/completions` の通常セッションの `user` フィールドも `userSessions` に保存される（`internal/server.go:833-845`、`sessions.go:136-166`）。
- **悪用シナリオ**：自ホストのゲートウェイを複数人／複数企業へキー配布して共有している場合、呼び出し元 A が B の過去会話（プロンプト、添付、機密業務情報）を参照でき、攻撃者が推測しやすい `session_id` で他者のセッションコンテキストを乗っ取ったり下流を誤導したりできる。
- **推奨対策**：すべてのクロスリクエスト状態（`responseMessages`、`sessionResolver`、`userSessions`、`conversationManager`）に「API キー／所属テナント」のプレフィックス分離を適用し、`previous_response_id` および `X-M365-Session-Id` の照合時に作成元と同一キーであることを必須化する。

---

## 2. 高（High）

### H-1 API キーの平文ディスク保存＋管理 API での平文返却

- **リスク箇所**：`internal/web/keys.go:60-61` の `create()` が `r.Raw = raw` を記録して `save()` で `data/api-keys.json`（`keys.go:44-53`、`0600`）へ永続化している。監査時の実ファイルにも平文キー（`"raw": "m365_...`）が含まれていた。`list()`（`keys.go:71-80`）は `Hash` のみ消去して `Raw` を残しており、`GET /api/admin/keys`（`internal/server.go:268-271`）が失効済みを含む全キーを平文でフロントエンドへ返している。
- **悪用シナリオ**：作業ディレクトリ上のファイルを読める主体（バックアップ、イメージ層、ボリューム参照など）が全テナントの API キーを一括取得でき、管理画面でも admin セッションがあれば全キーを平文閲覧できる。
- **推奨対策**：`create` 完了後は `Raw` を即座にクリアしてシリアライズしない。`list` や失効済みレコードでは `m365-....<last4>` 形式のみ返し、キーファイルは `0600` かつ `.gitignore` 対象とする。表示は作成時の 1 回限りとする。

### H-2 M365 アカウントの `access_token`/`refresh_token` の平文ディスク保存

- **リスク箇所**：`internal/auth/cache.go:12-24` の `AccountToken` 構造体に `AccessToken`、`RefreshToken`、`Scope` 等が含まれ、`saveLocked`（:97-101）が `0600` で `data/accounts.json` に全量書き出している。実ファイルには**長期有効な平文 `refresh_token`**、`access_token`、メールアドレス、表示名がそのまま保存されている。
- **悪用シナリオ**：`refresh_token` は最長 60 日程度の長期セッション維持に使えるため、ファイル漏洩やコンテナボリューム侵害時に M365 ユーザー権限を直接奪取される。
- **推奨対策**：`accounts.json` 内のトークンを OS キーチェーンまたは AES-GCM（環境変数 `M365_TOKEN_ENC_KEY` で鍵供給）で暗号化する。最低限、ドキュメントで明確に警告し、データディレクトリをイメージに含めない運用を徹底する。

### H-3 `local/` MCP server およびアップロード SSRF 増幅（上記 S-2 に統合）

- S-2 に統合済みのため重複記載は省略。

### H-4 匿名アクセス可能な `/api/stats` と `/api/stats/reset`

- **リスク箇所**：`internal/web/server.go` で `/api/stats`（:142）と `/api/stats/reset`（:143）が `handleCacheStats`/`handleCacheStatsReset` に登録されているが、両方とも `adminMiddleware` のホワイトリスト（`server.go:157`）に入っており、`handleCacheStats`（`conversations.go:97-116`）自身にも認証がない。`cache_stats.go:20-34` は各 API キーのプレフィックスごとのトークン数・ヒット数・アクティブセッション数を出力する。
- **悪用シナリオ**：ゲートウェイのアドレスを知る誰でも匿名で利用状況やキーの利用規模を覗き見でき、`reset` を連打して管理統計を無制限に消去（監視妨害・管理ビューへの DoS）できる。
- **推奨対策**：`/api/stats` と `/api/stats/reset` をホワイトリストから除外し、admin セッション認証配下に置く。また統計フィールドに完全なキーが含まれないことを確認する。

### H-5 レート／使用量制限がなく、`valid()` の検証ごとにファイル全体へ書き込んでいる

- **リスク箇所**：キー検証を行う `internal/web/keys.go:118-126` の `valid()` が `LastUsedAt` を更新するたびに**JSON 全体へ `s.save()` を実行**している（:125）。さらに後続の `bindConversation` でも `sessions.json` と `conversations.json` を即座に書き込む（`internal/server.go:1318-1320`）。またキー単位の RPS／トークンバケット制限や同時実行数上限もない（`ChatTimeoutSeconds` と 10MB body 制限のみ）。
- **悪用シナリオ**：任意のキー保持者が `/v1/*` へ高負荷リクエストを送ることで激しいディスク I/O DoS を引き起こし、さらに上流 M365 Copilot アカウントの会話クォータを枯渇させてアカウント凍結を招く。他のキーの処理も巻き込んで遅延する。
- **推奨対策**：`LastUsedAt` はメモリ更新のみとして非同期バッチ保存に変更し、`/v1/*` にキー単位の RPS／バースト制限（トークンバケット等）を導入する。

---

## 3. 中（Medium）

### M-1 会話・クエリデータの平文ディスク保存（debug、session、conversation）

- **リスク箇所**：
  1. `internal/web/debug.go:95-99` が `debug-logs.jsonl` を出力（デフォルトはカレントディレクトリ。Docker 内では `/app` でボリューム外のため再起動で消えるが、ローカル実行では起動ディレクトリに残る）。`debugHandler`（:184-187）が**全 `/v1/*` リクエストの完全な生ボディ（会話本文、data URL の base64 画像、ツール出力を含む）と完全なレスポンス**を記録している。`redact` はトップレベルの `api_key/access_token` のみマスク（:46-58）し、ネストされた attachments/messages は平文のまま。
  2. `internal/web/session_resolver.go:102`（フィールド 33）— `sessions.json` に平文の `ContextHistory`（完全なユーザーメッセージ）を保存。
  3. `internal/web/conversation_manager.go:103-116` — `conversations.json` の `Title` に初回プロンプト全文（実測で system 命令全体を含む）を記録。
- **悪用シナリオ**：バックアップやコンテナホスト側アクセス等でこれらのファイルを読まれた場合、機密業務テキストや会話内容がすべて露出する。
- **推奨対策**：debug ログはデフォルト無効化または非永続化し、`redact` を再帰マスクに対応させる。conversation の `Title` は要約または先頭 50 文字のみとし、全ファイルを `0600` の専用ディレクトリに配置してドキュメントに「平文保存」の警告を明記する。

### M-2 フロントエンドがバージョン未固定の外部スクリプトを参照し、CSP が緩い

- **リスク箇所**：`web/index.html` が `<script src="https://unpkg.com/lucide@latest">`（`@latest` でバージョン変動・`integrity` なし）を読み込んでおり、`internal/web/security_http.go:12-17` の CSP も `script-src 'self' 'unsafe-inline' https://unpkg.com https://cdn.jsdelivr.net` を許可している。
- **悪用シナリオ**：CDN の改ざんやサプライチェーン攻撃時に管理画面と同一オリジンで任意の JS が実行され、全 API キー・認証情報・プロキシ設定を窃取される恐れがある。
- **推奨対策**：lucide のバージョンを固定して `integrity` 属性を付与し、CSP を `'self'` に引き締める（inline および外部スクリプトを排除し、アイコンをセルフホスト化）。

### M-3 プロンプトインジェクションの増幅（テナント分離欠如と重なった場合に成立）

- **リスク箇所**：`internal/chathub/images.go:59-66` でユーザープロンプトをそのまま `Generate an image...` に連結し、`internal/web/protocol_compat.go:27-31` でクライアントの `instructions` を system 命令として扱い、`internal/chathub/tool_protocol.go:34-42` でユーザーテキストを `<tools>` 命令で包んでいる。
- **悪用シナリオ**：単独利用者への影響は限定的だが、S-3 のセッション非分離と組み合わさると、A が注入した「system 命令」を B が再利用してしまい、B に対する能動的なクロスユーザー・プロンプトインジェクションとなる。
- **推奨対策**：S-3 のセッション名前空間分離を前提とし、上流へ渡す `instructions`/description にツール関連タグが含まれる場合の除去・長さ制限、および Copilot 向け system の明確な区切りを行う。

### M-3（重複番号）エラーメッセージに上流レスポンス詳細をそのまま返却

- **箇所**：`internal/web/m365cloud.go:148,153` が Microsoft API のレスポンスボディ先頭数百バイトをそのままエラー JSON に結合して管理画面へ返している（`handleM365Delete/ListConversations`）。`internal/auth/token.go:84-90` と `device.go:114` もトークンエンドポイントの生ボディをそのまま返却している。
- **悪用シナリオ**：M365 のエラー発生時にセッションメタデータや OCP ヘッダー詳細が露出し、内部情報収集の手がかりになる。
- **推奨対策**：外部向けエラーメッセージは定数テンプレートに収束させて上流ボディを遮断し、詳細はサーバーログのみに出力する。

---

## 4. 低（Low）

1. **WebSocket の `access_token` を URL クエリに含めている** — `internal/chathub/buildClient.go / client.go:399-419`：プロキシの CONNECT ログ、リバースプロキシの `access.log`、トレース等にトークンが残り得る。`Authorization` ヘッダーへの移行、またはデプロイドキュメントでプロキシログ漏洩への注意喚起を推奨。
2. **HTTPS プロキシのホストが IP の場合に TLS 証明書検証をスキップ** — `internal/outbound/proxy.go:200-201`（`hpp.FirmName` ロジック）。`M365_PROXY_INSECURE_TLS` と合わせ、自管理プロキシ以外（本番プロキシ）で使用しないようドキュメントに明記すべき。
3. **`/api/chat`・`/api/chat/stream` にボディサイズ制限がない** — `server.go:916`、`stream.go:20` で `json.NewDecoder` に `MaxBytesReader` がない（`debugMiddleware` は `/v1/` のみ対象）。巨大リクエストでメモリ枯渇の恐れ。
4. **`responseMessages` と PKCE `state` プールに期限切れクリーンアップがない** — `protocol_handlers.go:312-314`、`server.go` の pkce state マップが長期稼働で緩やかにメモリ増加する（低リスク DoS）。
5. **`clientIP` が RemoteAddr=loopback 時に `X-Forwarded-For` を信頼する** — `internal/web/admin_security.go:71-81`：リバースプロキシが XFF を上書き／除去しない設定だと、攻撃者が任意の IP（管理者 IP など）を偽装してログインロックや 401 遮断を引き起こせる。リバースプロキシ側での XFF 上書き必須をドキュメント化すべき。
6. **未認証 GET パスが一律 401 を返す（パス列挙面）** — ミドルウェアが 404 より先に実行されるため（`server.go:157` のホワイトリスト外パス）、軽微な探索手がかりとなる。

---

## 5. 精査の結果「脆弱性ではない」と判断した項目（誤検知防止のため明記）

1. **SSE／ストリーミングプロトコルインジェクション（イベント経由の XSS）** — 全 `data:` フレームは `mustJSON`/`json.Marshal` を経由しており（`server.go:968,1135,1344`、`internal/web/tool_response.go:102`、`protocol_response.go:49-68`、`stream.go:96-98`）、`\n`、CR、`<`、`>`、`&` は JSON エスケープされ、`writeSSE` の `event:` 名も定数である。CRLF・`<script>`・フィールド脱出は成立しない。
- **CORS/CSRF**：管理 UI（`web/index.html` の `/api/*` 呼び出し）には `Access-Control-Allow-Origin` を一切設定しておらず同一オリジン制約で保護され、admin Cookie も `SameSite=Lax`（`server.go:247`）。`internal/mcp/server.go:55,118,156` の `Access-Control-Allow-Origin: *` は**デッドコード**であり、`/v1/mcp/tools|sse|message` は `Routes()` に一切マウントされていない（`HandleToolsList`/`HandleSSE`/`HandleMessage` は定義箇所のみ、`main.go` も `mcp` 未参照）ため攻撃面にならない。
- **コマンドインジェクション**：リポジトリ全体に `os/exec` の本番利用はなく（`internal/mcp/client_test.go:47` のテスト参照のみ）、bash ツールブロック（`internal/web/fenced_tools.go:9-24`）もツール呼び出しを `tool_calls` にエンコードして**クライアント側で実行させるため返却するだけ**であり、ゲートウェイ自身は実行しない。
- **パストラバーサル／ディレクトリトラバーサル**：`server.go` の `rootPage` は `os.Open("web/index.html")` の固定パスでありユーザー入力を展開しない。書き込み先パスもすべて管理者制御の環境変数由来である。
- **API キー認証バイパス**：`X-API-Key` / `Authorization: Bearer` のみ受け付け、クエリパラメータや亜種は非対応。組み込みデフォルトキーも存在しない。ミドルウェアは `url.Path` の `/v1/` 前方一致を用いており、`/v1/../api/accounts` 等は `ServeMux` が先に `../` を正規化して 301 リダイレクトするため `/api/` の admin 経路へ認証バイパスして到達することはできない。
- **ログイン総当たり攻撃**：5 回失敗で 15 分間ロック（`internal/web/admin_security.go:104-126`）かつ 4096 エントリ上限で保護されており適切な防御となっている（リバースプロキシの XFF 扱いのみ上記参照）。

---

## 修正状況（2026-08-07 第 2 弾）

- **[修正済み] S-2（SSRF）**：`internal/chathub/ssrf.go` の `validateRemoteDownloadURL` が添付／画像ダウンロード前に宛先を解決し、loopback / private / link-local / multicast / CGNAT / `169.254.169.254` メタデータ帯域を拒否、さらに `https` のみ許可するよう修正。
- **[修正済み] S-3（レスポンスプールのテナント分離）**：`s.responseMessages` を `X-API-Key`/`Bearer` の名前空間でネストしたマップに変更し、`previous_response_id` を同一テナントに厳格限定。テナントごとに上限 256 件＋1 時間での期限切れ追い出しを追加。
- **[修正済み] H-1（API キー平文保存）**：新規作成キーで `raw` をディスク保存しないよう変更（hash＋prefix のみ保存）。`list()`/create 返却時に hash/raw を消去し、読み込み時に過去の平文レコードを自動マイグレーションして書き戻す仕様に改善。
- **[修正済み] 低リスク 3（body 制限）**：`/api/chat`（`server.go`）と `/api/chat/stream`（`stream.go`）に `http.MaxBytesReader`（10 MiB）を適用。
- **[修正済み] M-1.1（debug のディープマスク）**：`redactBody` で `api_key`/`access_token`/`secret`/`password` 等 16 種の機密キーを再帰的にマスクし、ネストされたリクエスト／レスポンスを網羅。
- **[修正済み] M-3（エラー詳細の収束）**：`m365cloud.go` で上流ボディをそのままエラーに含めないように変更。`token.go`/`device.go` のエラーもステータスコードと `error` フィールドのみ保持し、生レスポンスボディの返却を廃止。
- **[修正済み] 低リスク（admin セッションの無制限マップ）**：`adminSessions` に上限 4096＋最古追い出しを追加（`loginAttempts` は上限 4096 と 15 分期限切れクリーンアップ済み）。
- **[未実施・既知リスク] H-2（M365 トークン平文保存）**：`access_token`/`refresh_token` は引き続き `auth` ストアに平文保存。暗号化移行の工数が大きいため現状は `0600` パーミッションで緩和しており、今後の AES-GCM 化を推奨。
- **[スキップ・現状方針に非該当] S-1 省略**：デフォルトパスワード警告は複数箇所の入口で既にカバーされており、ユーザー方針により強制ブロックは導入しない。

## 修正優先度の推奨（当初評価）

1. 即時：`M365_ADMIN_PASSWORD` の設定（デフォルト値での無設定運用を避ける）、`/api/stats`・`/api/stats/reset` への認証追加。
2. 高：S-2（リモート画像直取得の禁止または内部ネットワーク拒否）、S-3（セッション／responses プールのキー単位分離）、H-1/H-2（平文キー・トークンの暗号化永続化）。
3. 中：debug ログのマスク強化、CDN バージョン固定と CSP 引き締め、トークン／エラー詳細露出の抑制。
4. 低：レート制限、キー最終利用時刻のメモリ更新化、リバースプロキシ XFF 規範、PKCE／レスポンスプールのクリーンアップ。

---

*行番号はすべて実際のコード上で確認済み（プロジェクトルート：`D:\M365-Copilot2API`）。*
