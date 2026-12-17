# HAR リバースエンジニアリングレポート 03：OAuth/PKCE 認証・トークン更新・Trouter 長時間接続

> **本ドキュメントが答える問い**：ログイン状態がどのように維持されているか――ブラウザの OAuth broker ラッピング詳細、20 回のトークン更新から実測した `expires_in` の法則、FOCI ファミリー間での `refresh_token` 相互利用の決定的証拠、Trouter 通知長時間接続のプロトコルと認証方式、および `internal/auth` と `pkce_auth_gateway.py` に対する 10 項目の改善リスト。

データソース：ローカルキャプチャファイル `har1.har`〜`har6.har`（2026-08-05〜2026-08-23 記録、M365 Copilot Web、Edge/Windows）。
証拠表記形式：`harN[entryインデックス]`。すべてのトークン値は匿名化済み（プレフィックスと文字長のみ保持）。

---

## 1. `login.microsoftonline.com` OAuth 呼び出し全件一覧

6 件の HAR で合計 **20 回のトークンエンドポイント呼び出し** があり、すべて
`POST https://login.microsoftonline.com/<TENANT_ID>/oauth2/v2.0/token`
でした――authority が `/common` ではなく**テナント専用**（`tid=<TENANT_ID>`）である点に注意。

| # | har/idx | body `client_id` | `grant_type` | リクエスト scope（リソース部） | レスポンス scope 要約 | `expires_in` |
|---|---------|----------------|------------|------------------------|------------------|-----------|
| 1 | har1[508] | c0ab8ce9 (brk) | refresh_token | dataservice.o365filtering.com/.default | ServiceHealth.Read | 4293 |
| 2 | har1[511] | c0ab8ce9 (brk) | refresh_token | loki.delve.office.com/.default | Chat.Read Files.ReadWrite LLM.Read Mail.Read Policy.Read User.* | 4275 |
| 3 | har1[527] | c0ab8ce9 (brk) | refresh_token | clients.config.office.net/.default | UserPolicies.Read | 4532 |
| 4 | har2[79] | **4765445b** | **authorization_code** | www.office.com/v2/OfficeHome.All | M365Copilot.Read.All MDCPP.ALL OfficeHome.All | 5347 |
| 5 | har2[85] | c0ab8ce9 (brk) | refresh_token | graph.microsoft.com/.default | Graph 委任スコープ 25 件 | 4955 |
| 6 | har2[86] | c0ab8ce9 (brk) | refresh_token | titles.prod.mos.microsoft.com/.default | AuthConfig.Read Title.ReadWrite | 4831 |
| 7 | har2[87] | c0ab8ce9 (brk) | refresh_token | m365.cloud.microsoft/v2/.default | M365Copilot.Read.All | 5300 |
| 8 | har2[88] | c0ab8ce9 (brk) | refresh_token | arc.msn.com/v4/.default | User.Read | 4341 |
| 9 | har2[162] | c0ab8ce9 (brk) | refresh_token | clients.config.office.net/.default | UserPolicies.Read | 4458 |
| 10 | har3[100] | c0ab8ce9 (brk) | refresh_token | titles.prod.mos.microsoft.com/.default | 同上 | 3687 |
| 11 | har3[217] | c0ab8ce9 (brk) | refresh_token | substrate.office.com/search/.default | SubstrateSearch-Internal.ReadWrite | 4157 |
| 12 | har3[218] | c0ab8ce9 (brk) | refresh_token | ic3.teams.office.com/.default | Calling/Endpoint/Media/Messaging.ReadWrite.All | 4152 |
| 13 | har4[127] | c0ab8ce9 (brk) | refresh_token | dataservice.o365filtering.com/.default | ServiceHealth.Read | 5290 |
| 14 | har4[136] | c0ab8ce9 (brk) | refresh_token | loki.delve.office.com/.default | #2 と同じ | 4391 |
| 15 | har4[174] | c0ab8ce9 (brk) | refresh_token | designerappservice.officeapps.live.com/.default | designerappservice.all | 4361 |
| 16 | har4[267] | **4765445b** | refresh_token | loki.delve.office.com/.default | #2 ＋ Files.Read | 4566 |
| 17 | har4[456] | **4765445b** | refresh_token | loki.delve.office.com/.default | 同上 | 5114 |
| 18 | har5[109] | **4765445b** | refresh_token | designerappservice…//.default | designerappservice.all | 5330 |
| 19 | har5[117] | **4765445b** | refresh_token | augloop.office.com/v2/.default | AugLoop.All | 3875 |
| 20 | har6[13] | c0ab8ce9 (brk) | refresh_token | substrate.office.com/.default | ActivityFeed/Contacts/Context/SubstrateSearch 等 11 件 | 4705 |

### 1.1 Broker（brk）ラッピング――重要プロトコル詳細

body の `client_id=c0ab8ce9` となる呼び出しはすべて 3 層構造の識別情報を付与しています（`har1[508]` 全文）：

```
URL query : brk_client_id=4765445b-32c6-49b0-83e6-1d93765276ca
            brk_redirect_uri=https%3A%2F%2Fm365.cloud.microsoft%2Fspalanding
body      : client_id=c0ab8ce9-e9a0-42e7-b064-33d422df41f1
            redirect_uri=brk-multihub://outlook.office.com   ← URL エンコード済み
            grant_type=refresh_token
```

これは MSAL.js の multihub broker モードであり、M365 ポータル SPA（`4765445b`）が broker として機能し、組み込み Copilot クライアント（`c0ab8ce9`）の代わりに AAD から各リソースのトークンを取得しています。

### 1.2 固定テレメトリヘッダー（毎回の更新で必須付与）

```
x-client-SKU: msal.js.browser        x-client-VER: 5.9.0
x-ms-lib-capability: retry-after, h429
x-client-current-telemetry / x-client-last-telemetry: 5|61,0,…
client_info: 1
X-AnchorMailbox: Oid:<ユーザーoid>   ← har1[508]: Oid:<USER_A_OID>
client-request-id: <guid>（URL クエリにも付与）
```

### 1.3 `expires_in` の法則

- 実測レンジは **3,687〜5,347 秒（約 61〜89 分）、平均 ≒ 4,680 秒** であり、固定の 3,600 秒ではありません。
- `ext_expires_in == expires_in`（20/20 件）。**`refresh_in` フィールドは一度も返却されません。**
- 同一リソースでも呼び出しごとに `expires_in` が変動する（例：loki で 4275 / 4391 / 4566 / 5114）ため、AAD 側で動的に発行されています。
- 結論：コード側で 3,600 秒や固定値を前提とせず、レスポンスの `expires_in` または JWT の `exp` を基準にすべきです。

### 1.4 リフレッシュ手順と FOCI ファミリー間のトークン共有（決定的証拠）

- すべての RT はプレフィックス `1.AT4A`、長さ 1,300〜1,620 で変動し、**毎回の更新で新しい RT が返却されます（rotate-on-use）**。
- ファミリー共有の証拠連鎖：`har2[79]` で `client_id=4765445b` が `authorization_code` により RT（len=1304）を取得し、直後の `har2[85..88]` の 4 リクエストで body `client_id=c0ab8ce9` が同一の len=1304 の RT を使って更新に成功しています。逆もまた然りで、`har4[267]/[456]` では `c0ab8ce9` フローで得た RT を `client_id=4765445b` で更新成功しています。
- すなわち **`4765445b` と `c0ab8ce9` は同一のファーストパーティトークンファミリー（FOCI）に属し、RT が相互交換可能** です。これが本プロジェクトの `FOCIClientID`（`d3590ed6`）と `DefaultClientID`（`c0ab8ce9`）の間で RT が通用する理由を裏付けています。

---

## 2. ブラウザ実測の `client_id`/scope と本プロジェクト実装の差異

### 2.1 `client_id` の比較

| 出典 | `client_id` | 役割 |
|---|---|---|
| 本プロジェクト `internal/auth/config.go:8` `DefaultClientID` | `c0ab8ce9-e9a0-42e7-b064-33d422df41f1` | ブラウザの ChatHub WS トークンの `appid` と一致 ✓ |
| ブラウザ broker 層 | `4765445b-32c6-49b0-83e6-1d93765276ca`（M365 ポータル SPA） | 本プロジェクトでは未実装 |
| ブラウザ `authorization_code` 入口 | `4765445b`（`har2[79]`、`scope=OfficeHome.All`） | 本プロジェクトは `nativeclient` で `c0ab8ce9` に直結して broker をバイパス（動作可） |

結論：本プロジェクトが PKCE で `c0ab8ce9` へ直結する方式は有効（`appid` 一致）ですが、ブラウザ本来の経路は「`4765445b` で code 取得 → broker 経由で `c0ab8ce9` の各リソーストークンへ交換」です。両経路で得られる sydney トークンの権限は同一です（§4 参照）。

### 2.2 scope の差異（重要）

本プロジェクト `config.go:12` の `DefaultScope`：
```
openid profile offline_access
https://substrate.office.com/sydney/M365Chat.Read
https://substrate.office.com/sydney/sydney.readwrite
```

ブラウザの ChatHub WS が実際に使用している sydney トークン（`har1[364]` クエリ `access_token`、len=3471）の `scp` は **18 項目** を含みます：
```
CopilotPlatformContent.Process.All
CopilotPlatformDataLossPreventionPolicy.Evaluate
CopilotPlatformFiles.Read / ReadWrite / ReadWriteAll
CopilotPlatformFileStorageContainer.Selected
CopilotPlatformLicenseAssignment.Read.All
CopilotPlatformMail.Read / Mail.Read.Shared / Mail.ReadWrite.Shared
CopilotPlatformPresence.Read / Presence.Read.All
CopilotPlatformProtectionScopes.Compute.All
CopilotPlatformSites.Read.All
CopilotPlatformTeams.ReadWrite.All
CopilotPlatformUser.Read
M365Chat.Read
sydney.readwrite
```

つまりブラウザ側の権限は上位集合（ファイル・メール・Teams・サイトなどの Copilot プラットフォーム検索機能を追加保持）です。記録期間中にブラウザが sydney scope を明示リクエストした履歴はなく（セッション前キャッシュ由来）、`https://substrate.office.com/sydney/.default` の静的展開で一括取得していると推定されます。
**本プロジェクトも `/sydney/.default` へ切り替えることで、1 回で全 18 項目を取得することを推奨します。**

### 2.3 特殊 scope の用途一覧

| scope リソース | 返却権限 | 用途 | 証拠 |
|---|---|---|---|
| `dataservice.o365filtering.com/.default` | `ServiceHealth.Read` | M365 サービス正常性バナー（障害通知） | `har1[508]`, `har4[127]` |
| `loki.delve.office.com/.default` | `Chat.Read Files.* LLM.Read Mail.Read Policy.Read User.*` | **BizChat/Copilot 会話履歴ストレージ**（`aud=GUID 394866fc-eedb-4f01-8536-3ff84b16be2a`） | `har1[511]`, `har4[136][267][456]` |
| `ic3.teams.office.com/.default` | `Calling/Endpoint/Media/Messaging.ReadWrite.All` | **Trouter 認証専用**（§3 参照） | `har3[218]` |
| `substrate.office.com/search/.default` | `SubstrateSearch-Internal.ReadWrite` | 検索サジェスト | `har3[217]` |
| `clients.config.office.net/.default` | `UserPolicies.Read` | クライアント設定ポリシー | `har1[527]` |
| `titles.prod.mos.microsoft.com/.default` | `AuthConfig.Read Title.ReadWrite` | アプリタイトル／エントリ設定 | `har3[100]` |
| `m365.cloud.microsoft/v2/.default` | `M365Copilot.Read.All` | ポータル自身の API | `har2[87]` |
| `www.office.com/v2/*` | `OfficeHome.All MDCPP.ALL` | ポータルホーム | `har2[79]` |
| `arc.msn.com/v4/.default` | `User.Read` | コンテンツカードのパーソナライズ | `har2[88]` |
| `augloop.office.com/v2/.default` | `AugLoop.All` | リアルタイム共同編集／AI 補助パイプライン | `har5[117]` |
| `designerappservice…/.default` | `designerappservice.all` | Designer 画像生成 | `har4[174]`（Go 側 `RefreshWithScope` コメントに対応） |

---

## 3. Trouter WebSocket 解析

### 3.1 接続方式

```
wss://go.trouter.teams.microsoft.com/v4/c
    ?check=<epoch_ms>&cor_id=<guid>
    &epid=<chatsessionid>          ← ChatHub WS の chatsessionid と同一
    &tc={"cv":"2025.30.01.1","ua":"BizChat","hr":"","v":"3639/1.0.0"}
Sec-WebSocket-Protocol サブプロトコルなし
```

`ua=BizChat` は、これが Teams 本体のチャネルではなく M365 Copilot（BizChat）の通知チャネルであることを示します。`har1[263]`（18 フレーム）、`har3[227]`（7 フレーム）で観測されました。

### 3.2 プロトコルフレーム形式（socket.io v4 テキストフレーム）

```
1::                                  ← サーバー open
5:::{json}                           ← クライアント event
5:N::{json}                          ← サーバー event（N=連番）
5:N+:{"name":"ping"}                 ← クライアント ack-ping
6:::N+["pong"]                       ← サーバー pong
```

### 3.3 認証ハンドシェイク（`har1[263]` 第 2 フレーム send）

```json
{"name":"user.authenticate","args":[{"headers":{
  "Authorization":"Bearer <REDACTED_TOKEN>" }}]}
```

この JWT のデコード結果：`aud=https://ic3.teams.office.com`、`scp=Calling.ReadWrite.All Endpoint.ReadWrite.All Media.ReadWrite.All Messaging.ReadWrite.All`、`appid=c0ab8ce9`、有効期間 5,021 秒、`iss=https://sts.windows.net/<tid>/`。
**Trouter 認証は sydney トークンを受け付けないため、事前に `ic3.teams.office.com` トークンを取得する必要があります**（`har3[218]` の更新タイミングがちょうど WS の前後と一致）。

### 3.4 サーバーイベント

- `trouter.connected`（830B）：`id`/`ccid`、`url`/`surl`/`curlb`（`pub-ent-ince-10-f` 等のリージョンノード）、`healthUrl=go.trouter.../v4/h`、`reconnectUrl`（wss フォールバック）、`registrarUrl=communications.svc.cloud.microsoft/registrar/apac/v3/registrations`、`ttl=597348s`、および `connectparams{sr,sp,se,st}` 署名パラメータを配布。
- `trouter.message_loss`：`droppedIndicators[{tag,etag}]`、`tag ∈ {"", messaging, messagingsync, pinnedchannel, tps}` ――オフライン中に取り逃したメッセージカテゴリの通知。
- 以降は ping/pong ハートビートのみ（約 25 秒間隔）。記録期間中に業務プッシュフレーム（新着メッセージ）は観測されませんでした。

### 3.5 レート制限やアカウント異常のプッシュ受信に利用できるか？

- **メッセージ単位の通知には利用可能**：`messaging`/`messagingsync` タグの `message_loss` が示す通り、会話系イベントはこのチャネル経由で配信されます。長時間接続を維持すればポーリング不要で BizChat の新着イベントをリアルタイム受信できます。
- **レート制限シグナルは Trouter を通らない**：ChatHub ストリーミング応答のレート制限・エラーは SignalR レスポンスフレーム内にインラインで返ります（§3.6 参照）。Trouter は「オフライン補完」の要約のみです。セッション失効などのアカウント異常は `message_loss` ＋再接続失敗として現れる見込みであり、接続拒否／`user.authenticate` 失敗 ≒ トークンまたはアカウント異常とみなすヘルスプローブとして活用できます。
- エンジニアリング価値：アカウントプール内の各アカウントに 1 本の Trouter 接続を張るコストは極めて低く（40 秒タイムアウトのハートビート）、能動ポーリングの代替としてアカウント死活監視に使えます。

### 3.6 対照：ChatHub WS（本来の対話チャネル）

`wss://substrate.office.com/m365Copilot/Chathub/<oid>@<tid>?chatsessionid=…&access_token=<JWT len=3471>`
――**`access_token` はヘッダーではなく URL クエリに平文配置**されています。SignalR JSON ハンドシェイク：`{"protocol":"json","version":1}` → `{}`、キープアライブ `{"type":6}`、invoke フレーム `arguments[0]={source:"officeweb", sessionId, optionsSets:[…cwc_flux_image, cwc_code_interpreter…]}`（`har1[364]`）。ターンごとに新規 WS を張ります（har4 では 7 本、最大 222 フレーム）。同一 URL にある `variants` パラメータは機能フラグのカンマ区切り文字列であり、JWT でも認証用途でもありません。

---

## 4. Access Token JWT 構造と Copilot 必須 scope

デコードした 53 件の JWT の集計結果：

| claim | 観測値 | 説明 |
|---|---|---|
| `aud` | `https://substrate.office.com/sydney`（文字列）/ GUID `394866fc…`（loki）/ `https://graph.microsoft.com` 等 | v1.0 トークンはリソース URI を `aud` に使用 |
| `iss` | `https://sts.windows.net/<TENANT_ID>/`（v1 形式） | `ver=1.0` は v1 issuer とペア |
| `appid`/`azp` | `c0ab8ce9`（loki では `4765445b` も使用） | 呼び出し元クライアント |
| `scp` | §2.2 の 18 項目 | **すべて委任（delegated）権限であり、`roles` は 20/20 件が空** |
| `ver` | `1.0`（sydney/ic3/dataservice）、`2.0`（loki） | 同一ユーザーでもリソースによって v1/v2 が混在 |
| `idtyp` | `user` | |
| `tid`/`oid` | `<TENANT_ID>` / `<USER_A_OID>` または `<USER_B_OID>` | 2 アカウント（複数アカウントをまたいで記録） |
| その他 | `rh, aio, uti, sid, signin_state[kmsi], xms_act_fct, xms_ftd, xms_pftexp, puid, acct, amr, acr, ipaddr, tenant_region_scope, secaud, xms_idrel, xms_sub_fct` | |
| `lifetime(iat→exp)` | 4,694s / 4,805s / 5,021s | `expires_in` と同水準 |

**Copilot 必須 scope の判定**（ChatHub WS の受理基準）：最小セット ＝ `M365Chat.Read + sydney.readwrite`（本プロジェクトの現状で対話可能）。フル機能セットには追加の 16 個の `CopilotPlatform*`（ファイル／メール引用、DLP 評価、プレゼンス、Teams/Sites 検索）が必要です。純粋なチャットだけであれば `CopilotPlatform*` 欠如でも動作しますが、サーバー側でライセンス・権限に応じて引用系機能が制限される可能性があります。

---

## 5. `cache.go` と `pkce_auth_gateway.py` の改善リスト

対象：`internal/auth/cache.go`、`internal/auth/config.go`、`internal/auth/token.go`、ルート直下の `pkce_auth_gateway.py`：

**P1（正確性・セッション維持）**
1. `config.go:12` の `DefaultScope` を `openid profile offline_access https://substrate.office.com/sydney/.default` に変更する――1 回の静的同意で全 18 項目を展開し（§2.2）、将来サーバー側が `CopilotPlatform*` を要求した際の再認証を防ぐ。
2. `token.go:76` の `Refresh()` に `X-AnchorMailbox: Oid:<oid>` ヘッダーを追加する（ブラウザが毎回送信、`har1[508]`）。AAD ルーティング親和性が向上し、Store に OID もあるため変更は軽微。
3. テナント保存後は `/common` ではなく `<tid>/oauth2/v2.0/token` でリフレッシュする（ブラウザはすべてテナント専用エンドポイントを使用、§1）。`AccountToken.TID` は既に永続化済み。
4. RT ローテーション対策：AAD は毎回新 RT を返すため（§1.4）、`cache.go` の `Upsert` は適切に保存している ✓。一方 Python ゲートウェイの `persist_tokens` は平文の `accounts.json` を余分なフィールド付きで書き出しており、`cache.go` の AES-GCM `enc:v1` 暗号化をバイパスしている――Python 側も同じ暗号化を共有するか、中間ファイルのみ出力して Go 側へ取り込むべき。
5. 時刻校正：`ExpiresAt = now + expires_in` はローカル時計のズレに影響されるため、AT の `exp`/`iat` をデコードして `iat + expires_in` とローカル計算をクロスチェックすべき（JWT に `iat`/`exp` があり、`token.go` で claims はデコード済みだが `exp` 未使用）。

**P2（堅牢性）**
6. `pkce_auth_gateway.py:279` で `state` 不一致を警告出力のみで通過させている――PKCE の CSRF 対策の片翼であるため厳格に拒否すべき。
7. `pkce_auth_gateway.py:136` の単一グローバル `SESSION`：2 件目のアカウントを連続追加すると `verifier` が上書きされて 1 件目の code が無効になるため、`state` キーのセッションテーブルに変更すべき。
8. `EnsureValid` の先行更新マージンが 30 秒固定（`cache.go:460`）。実測 `expires_in` は平均 78 分かつ振れ幅が大きい（61〜89 分、§1.3）ため、「残存寿命 <10% または <120 秒」の二重しきい値＋singleflight ジッターへ改め、複数アカウントの一斉更新を避ける。
9. §3.5 の Trouter ヘルスプローブを実装する場合、`RefreshWithScope(refreshToken, clientID, "https://ic3.teams.office.com/.default openid offline_access")` で Trouter 認証情報を取得する（関数自体は実装済みでそのまま利用可能）。

**P3（情報補強）**
10. `accounts.json` に `foci` フラグと `appid`/`aud` を記録する（Python ゲートウェイは既に記録しているが Go 側の `TokenSet` は未保存）。どのファミリーの RT がどのエンドポイントで失効したかの調査が容易になる。AADSTS エラーコード解析（`token.go` の `aadstsCode`）は実装済みのため維持。

---

## 6. 証拠インデックス早見表

| 発見事項 | 箇所 |
|---|---|
| broker 3 層パラメータ全文 | `har1[508]` postData |
| FOCI RT 相互交換 | `har2[79]` (`4765445b`, RT len=1304) → `har2[85..88]` (`c0ab8ce9` で同一 RT) |
| `expires_in` 変動 | §1.3 の表（全 20 行） |
| ChatHub WS クエリ内トークン | `har1[364]` wss URL `access_token` (len=3471) |
| sydney `scp` 18 項目全文 | `har1[364]` 該当 JWT payload |
| Trouter 認証 JWT (`ic3`) | `har1[263]` ws send フレーム `user.authenticate` |
| `trouter.connected` 全フィールド | `har1[263]` recv フレーム（`registrarUrl`/`ttl`/`connectparams` 含む） |
| `message_loss` タグ | `har1[263]`/`har3[227]` recv ×9 |
| SignalR ハンドシェイク列 | `har1[364]` 先頭 4 フレーム |
| `id_token` claims (`kmsi`) | `har2[79]` `id_token` |
| `Authorization` ヘッダーなし REST | har1 `EventListener`/`CustomInstructions`/search suggestions（cookie/session 認証） |

---

## 実装チェックリスト

> 本レポートの認証モジュール向け改善提案まとめ（P1 正確性・維持 → P3 情報補強）。詳細は §5 参照。

- [ ] **P1** `DefaultScope` を `https://substrate.office.com/sydney/.default` に変更し、1 回の静的同意で全 18 項目を展開（`config.go:12`）
- [ ] **P1** `Refresh()` に `X-AnchorMailbox: Oid:<oid>` ヘッダーを追加（`token.go:76`）
- [ ] **P1** トークン更新を `/common` ではなくテナント専用エンドポイント `<tid>/oauth2/v2.0/token` へ変更
- [x] **P1** RT rotate-on-use の新値はディスク保存済み（`cache.go` `Upsert` ✓、変更不要）
- [ ] **P1** Python ゲートウェイの平文 `accounts.json` 書き出しを是正：`cache.go` と同じ AES-GCM 暗号化を共有するか、中間ファイルのみ生成して Go 側へ取り込み
- [ ] **P1** `ExpiresAt` を JWT の `iat`/`exp` とローカル `now+expires_in` で相互校正し、時計ズレ耐性を確保
- [ ] **P2** `pkce_auth_gateway.py:279` の `state` 不一致を警告からハード拒否へ変更
- [ ] **P2** `pkce_auth_gateway.py:136` を `state` 単位のセッションテーブルに変更し、複数アカウント追加時の `verifier` 上書きを防止
- [ ] **P2** `EnsureValid` の事前更新マージンを二重しきい値（残存寿命 <10% または <120 秒）＋ singleflight ジッターへ変更
- [ ] **P2** Trouter ヘルスプローブに必要な `RefreshWithScope(ic3)` は既存関数をそのまま利用可能
- [ ] **P3** `accounts.json` に `foci` フラグと `appid`/`aud` を記録し、どの family／エンドポイントで RT が失効したかを追跡可能にする
