# HAR リバースエンジニアリングレポート 07：エラー処理・リスク制御シグナル・アカウント停止境界

> **本ドキュメントが答える問い**：上流のリスク制御（風控）は実際にどのような仕組みになっているか――画像生成クォータのソフト拒否が `type:2` 成功フレーム内に潜んでいる実証、「HTTP 429 ゼロ」の結論と 3 段階の制限階層、`ErrorDisallowedAADUser` をはじめとするエラーコード全貌、ブラウザの実リトライ挙動と本プロジェクトのフェイルオーバー戦略との対比、およびアカウント健全性監視の予兆指標設計。
>
> データソース：`har5.har`（37MB、Designer 画像編集＋クォータ制限シナリオ、127 エントリ）を主とし、`har1`〜`har4`/`har6` で交差検証。
> 解析手法：Python による全 HTTP エントリ解析 ＋ `_webSocketMessages`（SignalR `\x1e` 区切りフレーム逐次解析）＋ OneCollector テレメトリ NDJSON ＋ RemoteUls フロントエンドログ ＋ JS チャンク難読化解除。
> アカウントサンプル：
> - アカウント A（`har1`/`har2`/`har3`）：`user-a@example.com`、`licenseType=Starter`、**SPE ストレージライセンスなし**（`copilotuploads` が 403）
> - アカウント B（`har4`/`har5`/`har6`）：`user-b@example.com`、**画像生成は可能だが SPE コンテナが無効**（`GetStorageInfo` が 403）
>
> 本 HAR 群は **429 ゼロ、5xx ゼロ、`Retry-After` 制限ヘッダーゼロ** ――上流の Copilot クォータ制御はほぼ HTTP 層を通らない。これが本レポート最大の結論である。

---

## 目次

1. [画像クォータ到達の完全フロー：正常 → 警告 → 拒否](#1)
2. [構造化エラーの完全解析：`ErrorDisallowedAADUser` とエラーコード全貌](#2)
3. [ブラウザのリトライ挙動 vs 本プロジェクトのフェイルオーバー戦略](#3)
4. [全非 200 レスポンスのリスク制御関連レスポンスヘッダー](#4)
5. [トークン失効とサイレントリフレッシュの流れ](#5)
6. [M365-Copilot2API 向けアカウント健全性予兆指標](#6)
7. [ソフト制限／ハード制限の境界シグナル総覧（P0 結論）](#7)

---

<a id="1"></a>
## 1. 画像クォータ到達の完全フロー：正常 → 警告 → 拒否

### 1.1 最重要結論

**画像生成クォータの「拒否」は HTTP 層にも WebSocket エラーフレームにも現れず、`type:2` 成功結果フレーム内の `result.meteringInformation[]` 配列に格納されている**。HTTP ステータスは終始 101/200、`result.value === "Success"` であり、唯一の異常マーカーは以下である：

```json
"meteringInformation":[{"meterError":"ImageGenInsufficientTokensThrottled","hasAccess":false}]
```

### 1.2 段階別トレース（アカウント A、`har1`、2026-08-05）

ユーザーメッセージごとに新規 ChatHub WebSocket が張られる（`har1` 計 7 本の WS：#263 trouter、#364/#590/#650/#789 の 4 ターン会話、#873/#976 の新規会話）。サーバー最終応答はすべて `type:2` フレーム（SignalR StreamItem）で返り、payload は `item` フィールドに入る：

| ターン | entry | ユーザー意図 | `throttling.metering` 主要値 | `result` | 判定 |
|---|---|---|---|---|---|
| msg#1 | `har1#364` | 挨拶 | `ImageGeneration:100, LLMOnly:100, WXPAgentMode:7, FileReference:3, CostQuota:0` | Success ＋ 通常 message | ✅ |
| msg#2 | `har1#590` | モデル質問 | 同上 | Success ＋ 通常 message | ✅ |
| msg#3 | `har1#650` | **「画像を生成できますか？猫を描いて」** | 同上（`ImageGeneration` は依然 **100** のまま！） | `value:"Success"`・**`message` フィールドなし**、`meteringInformation:[{"meterError":"ImageGenInsufficientTokensThrottled","hasAccess":false}]` のみ | 🚫 **ソフト拒否** |
| msg#4 | `har1#789` | （ユーザー追撃） | 同上 | Success ＋ **テキストへのフォールバック謝罪**：「今回は画像生成機能がうまく動きませんでした…代わりにアスキーアートの猫をどうぞ」 | ⚠️ モデル側が失敗を認識し縮退応答 |

4 ターンの完全な `metering` スナップショット（15 能力スロット、アカウント A）：

```json
{"TenantDataAccess":0,"ImageAnalysis":0,"LLMOnly":100,"VisualCreator":0,
 "PersonalDataAccess":0,"GraphicArt":0,"CodeInterpreter":0,"FileReference":3,
 "DeepResearch":0,"CopilotTuning":0,"DeepWork":0,"WXPAgentMode":7,
 "NotebookCowork":0,"CostQuota":0,"ImageGeneration":100}
```

**核心的パラドックス（P0 級の発見）**：msg#3 がスロットルされた瞬間も `ImageGeneration.remainingAllowance` は依然 **100** を返している。これにより以下が証明される：
1. クライアントへ配信される `throttling.metering` は**キャッシュされたスナップショットでありリアルタイム残高ではない**。
2. 実際の消費判定はサーバー側の metering サービスで行われており、クライアントが受け取る `remainingAllowance` は利用可否の判定材料に**使えない**。
3. 唯一信頼できる拒否シグナルは `meteringInformation[].meterError` ＋ `hasAccess:false` である。

対照：アカウント B（`har4`、2026-08-23）は msg#2「画像を 1 枚生成して」で生成成功し、「画像を生成しました」と応答。その metering には Claude 系クォータ（`ClaudeOpusQuery:100, ClaudeOpusQuery75:75, ClaudeOpusQueryDaily:40, ClaudeOpusQueryHourlyDev:2, ArtifactGeneration:3, ReasoningModelTurnUsage:10`）が追加されており、2 アカウント間で flight / クォータテンプレートが異なっていた。

### 1.3 `conversationExpiryTime` の観察

- `har1` msg#1：startTime `09:55:21` → expiry `2026-08-05T15:55:24Z`（**わずか +6 時間**）
- `har1` msg#2 以降：expiry `2026-09-03T09:55:46Z`（**+29 日** へ変化）
- `har4` msg#1 以降：一律 +29 日

初回 +6 時間から 2 ターン目以降 +29 日へ切り替わる理由は不明だが、`conversationExpiryTime` が動的更新されることを示しており、セッション維持時は常に最新フレームの値を参照すべきである。

### 1.4 チャット → Designer のドメイン遷移チェーン（`har4`/`har5`）

```
m365.cloud.microsoft/chat (WS Chathub 画像生成成功)
  → 遷移 https://designer.svc.cloud.microsoft/editor?designerhost=&clientName=CWC&hostAppName=officeweb&lng=zh-cn&correlationId={uuid}   (har4#273)
    → designerapp.officeapps.live.com/designerapp/*.ashx 業務 API:
       mediaprocessor.ashx (アップロード処理)              har5#3 200
       document.ashx?path=/{oid}/SAM/{id}.jpg (元画像取得、fileToken 必須)  har5#8 200 / #12+ 401
       designai.ashx (Action:GetOCR, multipart/mixed)      har5#13 200
       sam.ashx?Action=SAM (セグメンテーション embedding, 5.5MB fp32)  har5#15 200
       Export.ashx?forceUseDRS=true (protobuf body "+design-{uuid}\timage/png")  har5#52-59 200
       Media.ashx/?id={uuid}.png&fileToken=... (完成画像取得)  har5#61-69 200
       Account.ashx?action=GetStorageInfo (SPE ストレージ照会)  har5#19/114/122/124 **403**
    → m365.cloud.microsoft/library/visuals (LibraryModule、同一 designerapp バックエンドを再利用)  har5#108/115
```

`fileToken` は署名なしの base64 JSON である：`{"TokenPrefix":"<TOKEN_PREFIX>","UserObjectId":"<USER_B_OID>","ClientName":"CWC"}`（`har5#12` URL デコード結果）。`Export.ashx` はエクスポートのたびに新しい `TokenPrefix` を発行する。

### 1.5 「警告」状態についての補足

今回の HAR 群では明示的な「警告」中間状態（例：`remainingAllowance=10` のフレーム）は観測されなかった。フロントエンド JS（`har5#97` チャンク）には `aiHubCreateModuleWXPCreateWXPErrorToastQuotaLimitEnabled` などの toast スイッチが存在するため、「上限接近時の警告 toast」経路自体は定義されているが、トリガーはサーバー設定依存で実例は未出現。**エンジニアリング上の意味：「警告」シグナルを当てにすべきではなく、正常から拒否へ一段で遷移し得る前提で設計すること。**

---

<a id="2"></a>
## 2. 構造化エラーの完全解析

### 2.1 `ErrorDisallowedAADUser` ――エラー情報はすべてレスポンスヘッダーにあり、ボディなし

4 実例（`har5#19/#114/#122/#124`、`har4#452/#491`）の完全なヘッダー指紋：

```
GET /designerapp/Account.ashx?action=GetStorageInfo  →  403
x-errorcode:        ErrorDisallowedAADUser          ★ 機械可読エラーコード
x-failurereason:    User not allowed to access SPE container
access-control-allow-origin: https://designer.svc.cloud.microsoft   (Designer ページ内)
                    または https://m365.cloud.microsoft           (LibraryModule ページ内)
x-correlation:      {uuid}
x-dc-hint:          WestUS2 / WestUS
sessionid:          {uuid}
x-req-start:        {ms}
CSP: require-trusted-types-for 'script'; report-uri .../OfficeDesignerApp-Production
```

**発生条件**：AAD（職場アカウント）が SPE（SharePoint Embedded）コンテナ情報を要求して拒否された場合。アカウント B はチャットも画像生成も正常に行えており、このエンドポイントのみ 403 である。つまり **テナント／アカウントの SPE 保存資格がないこと ≠ Copilot 機能凍結** であり、両者は完全に独立している。
**補足**：401 版も同構造で `x-errorcode: ErrorInvalidFileToken` ＋ `x-failurereason: Auth token not present for validation`（`har5#12/#14/#16/#18/#23`）。

### 2.2 Graph 側の双子エラー（アカウント A、アップロード経路不可）

`har1#238` / `har3#194`：`GET graph.microsoft.com/v1.0/me/drive/special/copilotuploads` → **403**、JSON ボディ：

```json
{"error":{"code":"notAllowed",
 "innerError":{"code":"provisioningNotAllowed"},
 "message":"You do not have access to create this personal site or you do not have a valid license"}}
```

`SPLogId`、`x-ms-ags-diagnostic`（DataCenter/Slice/Ring/RoleInstance の特定情報）が付属する。意味は「OneDrive 個人サイトをプロビジョニングできない → `copilotuploads` 仮想ディレクトリ不可 → **ファイルアップロード経路全体が利用不可**」だが、チャット自体には影響しない（アカウント A は全編チャット可能）。

### 2.3 フロントエンドエラーコード列挙表（JS チャンク解析、リスク制御関連の全一覧）

**終端エラーコード一覧**（`har5#103` `m365-copilot-client-module-library.chunk.js`、該当時はリトライせず `ExpectedFailure` 扱い）：

```
ErrorBadDriveState, ErrorGraphStorageFull, ErrorGraphItemNotFound,
ErrorRaaSContainerProvisioning, ErrorSchemaVersionNotSupported,
ErrorProfileImageNotFound, ErrorClientClosedConnection,
ErrorFailedODAccountStorageFull, ErrorFailedItemNotFoundInOD,
ErrorViolateRAIGuidelines,
ErrorUserBanned,            ← ★ アカウント停止（終端）
ErrorUserThrottled,         ← ★ レート制限（終端）
ErrorDisallowedAADUser,     ← ★ 本レポートで実測ヒット
InsufficientTokens          ← ★ トークン枯渇（終端）
```

**Designer 画像生成エラー列挙**（`har5#99` チャンク）：

```
BackendOrUnexpectedError, RAIBlocklistError, RAIGenericError,
RAISuspensionWarningError, RAISuspendedError, HarmfulContentError,
AuthenticationError, CharacterLimitReachedError, UnsuccessfulLoginError,
StorageRehydrationError, UserBannedError, TooManyRequestsError,
UnsupportedDalleImage, UnsupportedMediaError, HumanFaceInInputError,
DesignerUserLimitThrottlingError, BICRequestInProgressError,
DallERequestTimeoutError, RegionBlockedError, TenantAccessBlocked,
ProtectedDocError,
AADImageOutOfCreditsError, AADPosterOutOfCreditsError, AADBannerOutOfCreditsError,
MSAFamilyOrPersonalOutOfCreditsError, MSAFreeOrBasicOutOfCreditsError,
OutOfCreditsError, BlankChatCardError, ThirdPartyRequestValidationError,
BrandificationError, RetrieveGroundingData*Error(4種), GenerationStoppedByClient/DueToTimeout...
```

**ポーリング子ステータス**（同チャンク）：`EmptyResponse, PollRequestFailed, GenerationStoppedDueToTimeout, ClientCanceled, MissingAuthToken, NoResponse, TooManyRequests, RAIError, BackendOrUnexpectedError`。

**`meterError` ファミリー**（本プロジェクト既使用の variants flight `feature.EnableImageGenInsufficientTokensThrottled` / `feature.EnableImageGenSystemCapacityThrottled`、`internal/chathub/client.go:173` と合わせて）：少なくとも `ImageGenInsufficientTokensThrottled`（個人クォータ、本バッチ実測）と `ImageGenSystemCapacityThrottled`（システム全体容量、flight 予約済み・実例未捕獲）の 2 種が存在する。

### 2.4 テレメトリ側のエラー記録構造（OneCollector 完全スキーマ）

403 発生後、フロントエンドは `Office.DesignerApp.Performance.OutgoingRequest` を送信する（`har5#123` 完全イベント）：

```json
"Data.StatusCode": 403,
"Data.RetryCounter": 0,                      // ★ 403 でリトライ回数ゼロの直接証拠
"Data.ServerHost": "designerapp.officeapps.live.com",
"Data.ServerPath": "/designerapp/account.ashx",
"Data.ExpectedNegativeImpact": "FeatureUnusable",
"Data.ErrorsFromAllAttempts": "{\"DataError-attempt-1\":\"StatusCode: 403\"}",
"Data.Error": "Status code 403, X-ErrorCode: ErrorDisallowedAADUser",
"Activity.Result.Type": "ExpectedFailure",
"Activity.Result.IsExpected": true           // ★ 終端エラー一覧にヒット → 想定内失敗に分類
```

---

<a id="3"></a>
## 3. ブラウザのリトライ挙動 vs 本プロジェクトのフェイルオーバー差異

### 3.1 実測タイムライン

**(a) `document.ashx` 401 ×5 ――自動リトライ（近似指数バックオフ）**

| attempt | 時刻 (`har5`) | 間隔 |
|---|---|---|
| 1 | 14:37:24.868 | – |
| 2 | 14:37:25.327 | 0.46s |
| 3 | 14:37:26.198 | 0.87s |
| 4 | 14:37:27.390 | 1.19s |
| 5 | 14:37:31.018 | 3.63s |

間隔 ≒ 0.46→0.87→1.19→3.63 秒でジッター付き指数バックオフの形状。5 連敗後に諦めてトークン再取得フローへ移行する（§5）。なおこれは `<img>`/メディア読み込みのリトライであり、401 の `x-errorcode` は `fileToken` 欠如を明示している。

**(b) `GetStorageInfo` 403 ×4 ――自動リトライゼロ**

時刻：14:37:27.802 → 14:38:25.553 → 14:38:29.857 → 14:38:32.926。1 回目は Designer エディタページ、後ろ 3 回は LibraryModule での 3 回の画面遷移（マウントのたびに `tanstack-react-query` の `queryFn` が新規発行）。テレメトリ `Data.RetryCounter: 0` と ULS ログ（RemoteUls、`har5#22`）に以下が明記されている：

```
Not retryable error: AxiosError: Request failed with status code 403
```

**(c) フロントエンド汎用リトライエンジン**（`har5#103` 難読化解除より復元）：

```js
// 擬似コード復元
retryPolicy = { maxRetries, waitBetweenTriesMs, retryOnStatusCodes }
for (; attempt <= maxRetries;) {
  resp = await fetch(...)
  if (attempt > 0) {
    if (!retryOnStatusCodes.includes(status)) break
    await sleep(retryAfterHeaderValue || waitBetweenTriesMs)   // ★ Retry-After が固定間隔より優先
  }
  if (resp.ok || isExpectedError(...) && !keepRetryingExpected) return resp
}
// 特殊ヘッダー：X-SkipRetry（サーバーがリトライを強制禁止）、X-Dc-Hint（データセンターヒント）
```

リトライ対象ホワイトリスト：`status < 300 || status === 422 || status === 429 || ネットワーク層エラー (ECONNABORTED/ERR_CANCELED/ERR_NETWORK/offline/document.hidden)`。
MSAL 側の自己申告機能：トークンリクエストボディに `x-ms-lib-capability=retry-after%2C%20h429` を含める（`Retry-After` と HTTP 429 対応を宣言、`har5#109`）。

**(d) WebSocket 層**：ChatHub はメッセージごとに独立接続し、単一接続内でのメッセージ単位リトライは行わない。socket.io `RealTimeChannel` は `__ping__`/`__pong__` でキープアライブ（`har4#530`）。augloop セッションはサーバー配布の `forceReconnect:false` と `sliceUrl` で再接続先を決定する（`har5#113`）。

### 3.2 本プロジェクトのフェイルオーバーとの対比（`internal/chathub/client.go` / `internal/web/errors.go`）

| 観点 | ブラウザ実挙動 | 本プロジェクト現状 | 改善提案 |
|---|---|---|---|
| 429 | リトライホワイトリスト、`Retry-After` 優先バックオフ | ✅ `QUOTA_429` ＋ `RetryAfter` 伝播 | 一致 |
| 403 | **終端エラー、一切リトライしない**（`RetryCounter=0` 実証） | `client.go:415` で 403 を dial 失敗として failover | アカウント切替（failover）は維持しつつ**同一アカウントへの 403 リトライは禁止**。さらに `ErrorDisallowedAADUser`（ストレージ不可 ≠ チャット不可）を区別する |
| 401 | メディア系は 5 回指数バックオフ後にサイレント更新 | auth 系に分類済み | 補足：401 時は即失格にせず先にトークン更新を試行 |
| 422 | **リトライホワイトリスト対象**（意外な仕様） | 特別扱いなし | 上流が 422 を返した場合はリトライ対象に含める |
| テキスト経路の制限 | Copilot がソフト拒否文言をメッセージ本文に記載（§1.2 msg#4） | ✅ `ErrRateLimitNotice` が "please retry"+"later" を検出 | 特徴文字列を追加：「图像生成功能没有成功」（画像生成失敗の縮退文言）、`meterError` キーワード |
| `meteringInformation` | ブラウザはこれを用いてソフト拒否を判定 | **未対応**――現状 `type:2` フレームの `item.result.meteringInformation` を未解析 | **P0：このフィールドを解析・公開し、アカウント残量プローブに活用**（§6 参照） |

---

<a id="4"></a>
## 4. 非 200 レスポンスのリスク制御関連ヘッダー全一覧

6 件の HAR 全スキャン（テレメトリの `status=0` ノイズを除外）の結果：

| entry | status | エンドポイント | リスク制御関連ヘッダー |
|---|---|---|---|
| `har5#12/14/16/18/23` | 401 | `document.ashx` | `x-errorcode: ErrorInvalidFileToken`、`x-failurereason`、`x-dc-hint: WestUS`、`x-correlation`。**`WWW-Authenticate`・`Set-Cookie`・`Retry-After` いずれもなし** |
| `har5#19/114/122/124`, `har4#452/491` | 403 | `Account.ashx?GetStorageInfo` | `x-errorcode: ErrorDisallowedAADUser`、`x-failurereason`、`x-dc-hint`、`sessionid`。`Set-Cookie` 変化なし |
| `har1#238`, `har3#194` | 403 | graph `copilotuploads` | JSON error body（§2.2）。`SPLogId`、`client-request-id`、`request-id`、`x-ms-ags-diagnostic`。`Access-Control-Expose-Headers` は `Retry-After,WWW-Authenticate` の**出現可能性**を宣言（今回は未発火） |
| `har4#132/224`, `har4#356` | 200/304 | `ecs.office.com/config` | `retry-after: 900`（設定キャッシュ指示であり**レート制限とは無関係**。誤認注意） |

要点：
- 全データセットを通じて **`X-RateLimit-*` ヘッダーは一切存在しない**。Copilot 主経路のレート制御は HTTP ヘッダーを使わない。
- 401/403 レスポンスは **Cookie を一切変更しない**（状態は完全に Bearer トークン依存）。凍結や制限を `Set-Cookie` から観測することはできない。
- designerapp 系エラーの標準キャリアは `x-errorcode`/`x-failurereason`、Graph 系は `{error:{code,innerError:{code}}}` JSON であり、パーサーは 2 系統の両対応が必要。
- `x-ms-ags-diagnostic` は上流トポロジ（`Korea Central/E/Ring 4/SE1PEPF000110B7`）を含み、障害切り分けやリージョンドリフト検知に利用できる。

---

<a id="5"></a>
## 5. トークン失効とサイレントリフレッシュの流れ

### 5.1 二重トークン体系

- **`fileToken`**（リソース単位、designerapp 専用）：署名なし base64(JSON) で Media/Export URL に付随して配布。欠如すると 401 `ErrorInvalidFileToken`。`har5` では同一 `TokenPrefix` が複数リクエストで再利用されていた。
- **OAuth `access_token`**（ユーザー単位）：MSAL.js 5.9.0 が管理し、リソース別 scope ごとに分離。

### 5.2 サイレントリフレッシュ標準手順（`har5#109`/`#117` 実測）

```
POST https://login.microsoftonline.com/{tenantId}/oauth2/v2.0/token?client-request-id={uuid}
Content-Type: application/x-www-form-urlencoded

client_id=4765445b-32c6-49b0-83e6-1d93765276ca        ← M365 Web 固定 clientId
&scope=https://designerappservice.officeapps.live.com//.default openid profile offline_access
&grant_type=refresh_token
&client_info=1&x-client-SKU=msal.js.browser&x-client-VER=5.9.0
&x-ms-lib-capability=retry-after,h429                  ← MSAL が Retry-After/429 対応を自己申告
&refresh_token=1.AT4A...                               ← 毎回ローテーション（#109 と #117 で別値）
&X-AnchorMailbox=Oid:<USER_B_OID>@<TENANT_ID>          ← ルーティングアンカー（Oid@Tid 形式）
```

レスポンス（200）：`token_type:Bearer`、`scope:"https://...//designerappservice.all ..."`、`expires_in:5330, ext_expires_in:5330`（約 89 分）。augloop リソースは `expires_in:3875`（約 65 分）で、augloop WS ハンドシェイク後にサーバーが `{"tokenExpirationTime":1787499783,"tokenExpirationSeconds":3875}`（`har5#113` フレーム）を返して寿命を確定させる。

### 5.3 更新トリガーのタイミング

`har5` の 2 回の更新（14:38:23 designerappservice、14:38:26 augloop）は 401 連発後の LibraryModule 読み込み時に発生しており、厳密な 401 コールバック駆動ではなく**新モジュール進入時に MSAL の `acquireTokenSilent` がリソース単位で順次更新している**。6 件の HAR のトークン呼び出し 16 回はすべて 200 で、`refresh_token` 失効（`interaction_required` / `invalid_grant`）の事例はなかった（`har2#79` のみログイン起点の `authorization_code` 交換、残りはすべて `refresh_token`）。

**エンジニアリング上の意味**：PKCE ゲートウェイ（`pkce_auth_gateway.py`）も同様にリソース単位の scope 分離と `AnchorMailbox` パラメータを模倣し、ローテーションされた新しい `refresh_token` を毎回必ず永続化する必要がある。

---

<a id="6"></a>
## 6. アカウント健全性管理「予兆指標」設計

シグナルの到達順および信頼度別に分類（すべて本プロキシの上流トラフィックから直接抽出可能）：

### P0 ――異常発生が確定した決定的シグナル

| 指標 | 抽出箇所 | 意味 | アクション |
|---|---|---|---|
| `item.result.meteringInformation[].meterError` | ChatHub WS `type:2` フレーム | 当該アカウントの当該機能が**上限到達**（実測値 `ImageGenInsufficientTokensThrottled`、姉妹値 `ImageGenSystemCapacityThrottled` は flight 予約済み） | アカウントにタグ付与：画像生成を翌日までクールダウンし、テキストチャットは継続許可 |
| `hasAccess:false` | 同上配列要素 | 機能単位のアクセス拒否 | 同上 |
| `x-errorcode ∈ {ErrorUserBanned, ErrorUserThrottled, InsufficientTokens}` | HTTP レスポンスヘッダー | 終端的な凍結／制限 | アカウントプールから即座にオフライン化 |
| graph 403 `error.innerError.code=provisioningNotAllowed` | `copilotuploads` レスポンス | ストレージ未プロビジョニングでアップロード経路が永久不可 | アカウントに `no-upload` を付与し、403 を繰り返してリスクスコアを悪化させない |

### P1 ――クォータ残量（トレンド予兆）

| 指標 | 抽出箇所 | 説明 |
|---|---|---|
| `throttling.metering.*.remainingAllowance` | 全 `type:2` フレーム | §1.2 のパラドックスに注意：**遅延スナップショット**のため、連続減少のトレンド監視のみに使用し、リアルタイムゲートには使わない |
| `numUserMessagesInConversation` vs `maxNumUserMessagesInConversation` (600) | `type:1`/`type:2` フレーム | 単一会話カウンタ。600 に近づいたら能動的に新規会話へ切り替え |
| `ClaudeOpusQueryDaily/HourlyDev` 等の個別スロット | metering スナップショット | 高価モデルの独立クォータは主枠より遥かに早く枯渇する（`har4` 実測 Daily=40、HourlyDev=2） |
| `conversationExpiryTime` の急激な短縮 | `item` フィールド | `har1` で +6h の異常値を観測。急短縮はセッション単位の介入予兆の可能性がある |

### P2 ――環境・プロファイルシグナル

| 指標 | 抽出箇所 | 説明 |
|---|---|---|
| `x-errorcode: ErrorDisallowedAADUser` | designerapp 403 | SPE コンテナ無効。**単独出現 ≠ アカウント危険**（アカウント B はチャット正常）だが、他シグナルと重なれば低権限プロファイル指標となる |
| `x-ms-ags-diagnostic` の DataCenter/Ring 変動 | graph レスポンスヘッダー | 同一アカウントで短時間にデータセンターが大きく跳ぶ＝出口 IP ドリフトでありリスク評価の入力となる |
| `ecs.office.com` 設定内の QuotaLimit 系フラグ反転 | ECS 設定レスポンス | フロントエンドの警告／縮退スイッチはサーバー配信であり、ユーザー体験変化より先にフラグが変わる |
| テレメトリ分類 `Activity.Result.IsExpected` | OneCollector | Microsoft 自身がどのエラーを「想定内」とみなしているかを学び、リトライホワイトリスト校正に活用 |

### 最小実装案

既存の `internal/web/stream.go` の `MarkFailure` 経路付近に `ParseMetering(item []byte)` フックを追加し、正規表現または JSON 解析で `meterError` / `hasAccess` / `maxNumUserMessagesInConversation` / `remainingAllowance` を抽出してアカウント台帳（`internal/web/agent_ledger.go` に既存骨格あり）へ記録する。変更箇所は `chathub/client.go` のメッセージディスパッチ部 1 箇所に集約でき、§6 の全指標を実装可能。

---

<a id="7"></a>
## 7. ソフト制限／ハード制限の境界シグナル総覧

| 観点 | ソフト制限（回復可能） | ハード制限（終端） |
|---|---|---|
| HTTP ステータス | **200 / 101 で全緑** | 403 / 401（ヘッダーに `x-errorcode` 付与） |
| 伝送媒体 | WS `type:2` フレーム `result.meteringInformation` | レスポンスヘッダー／Graph JSON error body |
| 実測エラー値 | `ImageGenInsufficientTokensThrottled` ＋ `hasAccess:false` | `ErrorDisallowedAADUser`、`provisioningNotAllowed`。列挙値として `ErrorUserBanned`/`ErrorUserThrottled`/`InsufficientTokens` |
| クライアント反応 | モデルがテキストで縮退応答（謝罪＋代替案）、UI エラー非表示 | ULS に `Not retryable error`、テレメトリに `IsExpected:true`、コンポーネントが即断念 |
| `remainingAllowance` | 満額 100 のまま表示され得る（スナップショット遅延） | — |
| アカウントプールへの意味 | 単一機能のクールダウン（数時間〜翌日）、アカウントは維持 | アカウント単位の除外または機能単位の永久無効化 |
| リトライ意味論 | 次ターン／新規会話で再試行可能 | 同一パラメータでのリトライは悪性プロファイルを悪化させるのみ |

**一言結論**：Copilot のリスク制御は *metering ソフト拒否（WS 成功ストリーム内） → 機能終端コード（`x-errorcode`） → アカウント／テナントのハード凍結（列挙は存在するが今回実例なし）* の 3 階層構造である。監視は必ず WebSocket アプリケーションフレーム内部まで踏み込む必要があり、HTTP ステータスコードだけを見ていては第 1 層を 100% 見逃す。

---

## 付録：証拠インデックス

| 発見事項 | 証拠箇所 |
|---|---|
| `ImageGenInsufficientTokensThrottled` | `har1#650` IN フレーム（OUT プロンプト「你能生成图像吗？画一只猫咪吧」）、縮退応答 `har1#789` |
| 2 アカウントの metering 全スナップショット | `har1#364/#590/#650/#789/#873/#976`、`har4#4/#163/#194/#201/#211/#546` |
| `ErrorDisallowedAADUser` | `har5#19/#114/#122/#124`、`har4#452/#491` レスポンスヘッダー |
| `ErrorInvalidFileToken` | `har5#12/#14/#16/#18/#23` レスポンスヘッダー |
| `provisioningNotAllowed` | `har1#238`、`har3#194` body |
| 401 リトライバックオフ列 | `har5#12→#23` `startedDateTime` |
| 403 ゼロリトライ | `har5#123` テレメトリ `Data.RetryCounter:0`、`har5#20` RemoteUls `"Not retryable error"` |
| フロントエンド終端エラーコード一覧 | `har5#103` チャンク `@offset 2893` |
| Designer エラー列挙 | `har5#99` チャンク `@offset 28082` |
| リトライエンジン実装 | `har5#103` チャンク retry loop（`maxRetries`/`waitBetweenTriesMs`/`Retry-After` 優先/`X-SkipRetry`） |
| MSAL リフレッシュパラメータ | `har5#109`/`#117` リクエストボディ |
| `fileToken` 平文構造 | `har5#12` URL パラメータの base64 デコード |
| `Retry-After=900`（非レート制限） | `har4#132/#224/#354` `ecs.office.com` |
| Designer 遷移入口 | `har4#273` `/editor?clientName=CWC&hostAppName=officeweb` |
| augloop トークン寿命 | `har5#113` WS `TokenProvisionResponse` |

---

## 実装チェックリスト

> 本レポートのリスク制御・エラー処理改善提案まとめ。詳細は §3.2 対比表および §6 予兆指標を参照。

- [ ] **P0** `chathub/client.go` のメッセージディスパッチ部に `ParseMetering` フックを追加：`item.result.meteringInformation` の `meterError`/`hasAccess` を抽出しアカウント台帳へ記録
- [ ] `meterError=ImageGenInsufficientTokensThrottled` → 当該アカウントの画像機能を翌日までクールダウン、テキストは継続許可
- [ ] `x-errorcode ∈ {ErrorUserBanned, ErrorUserThrottled, InsufficientTokens}` → 当該アカウントをプールから即オフライン化
- [ ] graph `copilotuploads` の `provisioningNotAllowed` → `no-upload` マークを付与し 403 連打によるリスク悪化を防止
- [ ] 403 で同一アカウントへのリトライを禁止（ブラウザ `RetryCounter=0` 実証）。`ErrorDisallowedAADUser` はストレージ不可でありチャット不可と混同しない
- [ ] 401 は即失格にせず先にトークン更新を試行（ブラウザの指数バックオフ＋サイレント更新に整合）
- [ ] 上流 422 をリトライホワイトリストに追加（ブラウザ実測でリトライ対象）
- [ ] `rateLimited` ヒューリスティックに画像生成失敗文言および `meterError` キーワードを追加
- [ ] `throttling.metering.remainingAllowance` はトレンド監視専用としリアルタイム遮断には使わない（§1.2 の遅延パラドックス）
- [ ] `conversationExpiryTime` の急短縮を監視（+6h 異常値はセッション介入の予兆可能性あり）
