# HAR リバースエンジニアリングレポート 08：テレメトリ体系・クライアント指紋・検知対策特徴

> **本ドキュメントが答える問い**：サーバー側は何を手がかりに「正規クライアント」を識別しているか――3 系統のテレメトリストリーム（`/events`、OneCollector、`client_health_ping`）の構造と送信リズム、4 層セッション ID 相関チェーン、`variants` 動的派生の三者整合性検証メカニズム、および Go クライアントの擬似度スコアカードと最小擬似化改修リスト。

データソース：ローカルキャプチャファイル `har1.har`〜`har6.har`（2026-08-05〜2026-08-23、M365 Copilot Web）。
解析手法：Python で全 2,229 エントリを解析し、`internal/chathub/client.go` の現行実装と交差比較。
証拠表記：`harN[特徴]`。トークンおよび識別値は匿名化済み。**本レポートの核心結論：サーバーが「正規クライアント」を判別する最強シグナルはヘッダーではなく、3 系統のテレメトリストリーム（`/events`、OneCollector、`client_health_ping`）＋ Trouter 長時間接続の存在そのものであり、現行の本プロジェクトではすべて欠如している。**

---

## 1. `m365.cloud.microsoft/events` テレメトリ完全解析

### 1.1 エンドポイント挙動

- `POST https://m365.cloud.microsoft/events`、同一オリジンリクエスト、`Content-Type: application/json`
- リクエストボディ：`{"events":[...], "context":{"sessionId":"…","officeHomeEcsRing":"StandardRelease","featureFlags":{…}}}`
- レスポンスボディ：`{"success":true,"received":N}`（HTTP 200 サンプル 89 件）
- `har1` にはさらに **328 件の `status=0`** の同名リクエストが存在：ページアンロード期の `navigator.sendBeacon` キャンセル後、**同一 payload を XHR で再送**している（`har1` では同一の 10,984B payload が 09:55:11〜09:55:14 に 4 回出現）。→ サーバー側は**重複イベントを冪等に重複排除**しており、クライアント再送は正常挙動であるためシミュレーション時も安全に再送可能。
- 送信タイミング（`har1` 時系列）：ページ読み込み後 0〜9 秒の間に SSR 段階の滞留イベントをバースト送信（1 バッチ最大 127KB）し、以降は会話 1 ターン終了ごとに 1 バッチ送信。**固定周期のハートビートではなく**、イベント駆動の一括送信である。

### 1.2 `_formatterKey` 列挙（12 種、計 6,712 イベント）

| formatterKey | 件数 | 用途 |
|---|---|---|
| `EventV2` | 3,505 | 主診断チャネル（Sydney 接続ライフサイクル、API 呼び出し、パフォーマンス） |
| `CopilotResultsRender` | 1,737 | 描画性能指標（`ChatE2ELatency` 等 30 項目／ターン） |
| `DiagnosticEvent` | 764 | debug 級診断（WebVitals、`StoreStateInfo`） |
| `CopilotAction` | 351 | ユーザー操作イベント（`QuerySubmit`、`InputFocused`…） |
| `3sEvent` | 288 | ページ読み込み 3 秒チェックポイント |
| `ErrorEvent` | 42 | error 級（`ClientProxyError`、`SSRClientAuthError`） |
| `CopilotSessionEvent` | 19 | `EventLoggerClientCreated`（ルートごとに 1 ロガーインスタンス） |
| `APIResponseReceived` / `Request` / `PageView` / `Performance` / `Impression` | 少数 | 補助 |

### 1.3 `eventId` 列挙（重要サブセット）

**`EventV2`（93 種）のうち擬似度向上に最重要なもの：**

```
SydneyClient.WarmupStarted / StartConnection / ConnectionBuilt / Connected / ConnectionClosed
SydneyVariants            ← 当該セッションで有効な全 variants を記録（§6 対照参照）
SydneyOptionsSets         ← optionsSets 全文を記録
SendingRequestToSydney / ReceivedResponseFromSydney(Success) / FirstServiceResponse
ChatFirstChunkReceived / ChatFirstControlReceived / StreamingLatency / ResponseTokenRate
TrouterTelemetry          ← "[Trouter-Wrapper] TrouterClient_13_26: Trouter started"
COTReceivedOverTrouter    ← CoT が Trouter 経由で配信された証拠
SydneyGetChatApiTokensStart/Finish (fluxVersion:"3")
SydneyReconnectAttempt    ← {attempt, maxAttempts:3, backoffDelayMs:500}
ClientProxySuccess / ClientProxyError / APIRequestAborted
DiscoverMCPServers (72回) / GetHeaderObjectAxios / GetMSALToken
UXDiagnostic(702) / AgentPerformanceMeasure(494) / IrisFetchDecision(173)
```

**`CopilotAction` のユーザー行動列（1 ターンの標準軌跡）**：
`InputFocused → InputChanged → QuerySubmit → USR → GPT5ChatModelUpdated`、履歴操作は `HistoryChatDeleted`。

**`DiagnosticEvent`**：`WebVitals(metricName:TTFB)`、`OAIKeyResolverSuccess`、`SubmitDisabled/Enabled`、`SbsEligibilityDecision`、`SafeLinksInitialization`、`FloodgateSetupSkipped`（Floodgate ＝ NPS アンケートシステム、8 セッション中 8 回とも skipped）。

### 1.4 セッション相関方式（サーバー側ビュー連結の鍵）

1 セッション内に 4 層の ID が並存し、すべてサーバー側で紐付け可能：

| ID 層 | ライフサイクル | 出現箇所 | 例 (`har1`) |
|---|---|---|---|
| `sessionId`（ブラウザセッション） | タブのライフサイクル全体 | `body.context.sessionId` == ヘッダー `X-Session-Id` == WS URL `X-SessionId` == Taos `Session.Id` | `<SESSION_ID_A_HEX>` |
| `clientCorrelationId` | **会話 1 ターンにつき 1 つ**（=`requestId`） | events properties ＋ substrate `client-request-id` ＋ WS `chatsessionid`/`clientrequestid`/`XRoutingParameterSessionKey` | `<REQ_ID_EVENT_SAMPLE>` |
| `BrowserSessionId` / `InteractionSessionId` | ページ読み込み周期 | `Taos.Hub.*` イベント内 | `<BROWSER_SESSION_ID>` |
| MSAL `sesId` | 1DS SDK インスタンスごとに 1 つ | OneCollector `ext.app.sesId` | `<MSAL_SESID>` (base64 風) |

形式法則：`sessionId` にはハイフン付き GUID と **32 桁ハイフンなし hex**（`<SESSION_ID_A_HEX>` 等）の 2 形態があるが、後者は同一 GUID から `-` を除いたもの。`traceId` フィールドは `clientCorrelationId`（ハイフン除去形式）。**本プロジェクトの Go クライアントの `SessionID`/`requestID` 生成方式はこれと一致しており変更不要。**

### 1.5 `context.featureFlags` ――クライアントフィルタ設定のエコーバック

```json
{"enableCalipsoEventPropertyFromCode":true,"enableUnifiedTelemetryIntegration":true,
 "enableSydneyBlockList":true,"enableServerSideEcsConfigIds":true,
 "enableBizChatConfigIdsForMcaSessionFlights":true,
 "enableClientEventBlockList":true,
 "clientEventBlockList":"{\"eventId\":[\"HybridAuth_GetToken\",\"^TokenAcquisitionSuccess$\",\"^TokenAcquisitionFailure$\"],\"message\":[\"No text block found in adaptive card\"]}"}
```

意味：ECS から配布された blocklist 正規表現により、どの `eventId` を**送信しないか**が決まる。サーバーは対象ユーザーへ配布した blocklist を把握しているため、`/events` を偽装した際に blocklist 除外対象のイベントを送ってしまうと逆に露見する。`officeHomeEcsRing` は 417 バッチすべてで `"StandardRelease"` 固定。

---

## 2. OneCollector テレメトリ（`browser.events.data.microsoft.com`）

### 2.1 リクエスト構造

```
POST /OneCollector/1.0/?cors=true&content-type=application/x-json-stream&w={0|2}
Headers:
  Content-Type: application/x-json-stream
  Client-Id: NO_AUTH                                ← 固定値（未認証コレクタ）
  client-version: 1DS-Web-JS-{3.2.15|3.2.18|4.2.1}  ← SDK インスタンスごとに異なる
  apikey: {iKeyGuid}-{uuid}-{port}                  ← マッピング表参照
  upload-time: {epoch ms}
  time-delta-to-apply-millis: use-collector-delta
Body: NDJSON ストリーム（1 行 1 イベント）
```

### 2.2 `apikey` ↔ `iKey` マッピング表（`apikey` 先頭 12 桁が `iKey`）

| `iKey (o:)` | 所属 | リクエスト数 |
|---|---|---|
| `d634483c…` | MSAL.js 認証テレメトリ (`clientId 4765445b`) | 153 |
| `eba12008…` | `Office.Taos.Hub.*`（M365 ポータル OTel） | 149 |
| `983f1bcd…` | Designer アプリ OTel | 104 |
| `6a8929bc…` | Designer パフォーマンス | 47 |
| `70ed233f…` | `Office.Dime.Sdk.*`（flight 割り当て） | 20 |
| `b8ffe739…` | MeControl（アバターコントロール） | 18 |
| `3de4087d` / `86e373bb` / `e5ad7601` | Designer サブコンポーネント | 少数 |

### 2.3 `ext` 共通指紋セグメント（全イベント必須）

```json
"ext": {
  "sdk": {"ver":"1DS-Web-JS-4.2.1","seq":N,"epoch":"4026885819"},   ← epoch はバッチごとのランダム 10 桁数字
  "app": {"locale":"zh-hans","sesId":"…"},
  "user":{"locale":"zh-CN"},
  "web": {"domain":"m365.cloud.microsoft","screenRes":"1920X1080","userConsent":false},
  "intweb": {}, "utc":{"popSample":100}, "loc":{"tz":"+08:00"}
}
```

### 2.4 高価値な指紋イベント

**① `Office.Taos.Hub.Session`（セッション開始、単一イベント 14KB）** — サーバー側プロファイリングの中核：

```
App.Version = 2.20260731.36.0        ClientBuildVersion = 同上    ← フロントエンドビルド番号（デプロイごとに更新！）
User.PrimaryIdentityHash = <PUID_HASH>   Space = OrgIdPuid
User.TenantId = <TENANT_ID>           User.TenantGroup = Commercial
UserLicenseType = AAD_Paid           Geo = koreacentral
FlightsHash = <FLIGHTS_HASH>
EcsRing = StandardRelease            Data.Session.Flights = "P-R-1755750-1-1,P-R-1088282-1-1,…(60+)"
Session.SamplingValue = 0.179        SamplingKey = PrimaryIdentityHash
```

**② `Office.Dime.Sdk.Flight`** — デバイス単位の永続 ID ＋ flight 割り当て：

```
Device.Id = <DEVICE_ID>      ← localStorage 永続 GUID、セッション横断で不変
PersistentId = Device.Id と同値
CorrelationVector = <CV_VALUE>                 ← cV ベクター、標準形式 base64＋連番
EcsETag = <ECS_ETAG>
EcsConfigIds = P-E-1851971-2-7,P-R-1905776-2-9,…(50+)  ← 当該デバイスに当たった config id 全集
PartnerId = cwc   EcsCountry = CN   Market = cn
UserAgent = Mozilla/5.0 …Edg/139.0.0.0                ← クロスチェック用にテレメトリ内でも UA を再送
```

**③ イベント名列挙（60 種以上、高頻度抜粋）**：`acquireTokenSilent(32)` / `acquireTokenByCode`、`localStorageUpdated(114)`、`Office.Taos.Hub.{Request,Impression,Performance,PageView.BizChat,Feature.HybridAuthGetToken}`、`Office.Fluid.EcsClient.Generic`、`MeControlWeb_{PageView,OutgoingRequest}`。MSAL イベントには完全な認証パラメータ（`authority` / `libraryVersion=5.9.0` / `cacheLookupPolicy=4`）が含まれる。

### 2.5 送信リズム（`har1` タイムライン）

読み込み後 11 秒以内に 10 バッチ（重複再送含む）、以降は 30〜90 秒ごとに 1 バッチ（各 1〜66KB）。**ログイン直後の 30 秒間が最もテレメトリ密度が高いウィンドウ**であり、定常状態だけ模倣して起動バーストを欠くと分布異常となる。

---

## 3. ブラウザ指紋収集ポイントとセッション識別子チェーン

> ⚠️ 本 HAR 群は新版 Chrome/Edge でエクスポートされており、**DevTools のプライバシー機構により Cookie / Set-Cookie ヘッダーが除去されている**ため、`MUID`/`PPAuth`/`SCC` の実値は直接列挙できない。ただしテレメトリペイロードから以下の識別子の存在とスコープを確認できる：

| 識別子 | スコープ | 更新メカニズム | HAR 証拠 |
|---|---|---|---|
| `MUID` | デバイス単位（`.microsoft.com` ドメイン群） | 1 年ローリング | 本 HAR では除去済み。Dime の `Device.Id` が localStorage 側で補完 |
| `Device.Id` / `PersistentId` | ブラウザプロファイル単位 | localStorage 永続・無期限 | `har1` `Office.Dime.Sdk.Flight` |
| SSO Cookie（`ESTSAUTHPERSISTENT` 等の `login.live.com` 群） | テナント単位 | OAuth 更新に追随 | レポート 03 で解析済み |
| SCC / Substrate トークン | リソース単位 | `expires_in` ≒ 4,300〜5,300 秒、`refresh_token` でサイレント更新 | レポート 03 §1 |
| `FlightsHash` | セッション単位 | ページ読み込みごとにサーバーが HTML 注入時に再計算 | `Taos.Session` |
| `EcsETag` / `EcsConfigIds` | デバイス単位キャッシュ | ECS レスポンスに伴い更新 | `Dime.Flight` |
| `sec-ms-gec` | リクエスト単位のアンチボットトークン | Edge 自動計算（バージョン `1-139.0.3405.102`） | `arc`/`bing` ドメインのみ 3 回 |

**整合性検証チェーン（サーバーが実施可能なクロスチェック）**：
`UA` ↔ `sec-ch-ua` ↔ `sec-ms-gec-version` ↔ テレメトリ内 `UserAgent` ↔ `screenRes`/`tz`/`locale` が自己矛盾なく一貫している必要がある。実測サンプルでは Edge 139 セッションが `Chromium/139 + Edg/139 + gec-version 1-139.x` 一式、Chrome 151 セッションが `151` 一式かつ gec なし。**混在（例：Chrome UA ＋ Edge gec）は即座に不整合として露見する。**

---

## 4. カスタムヘッダーの値法則

| ヘッダー | 値の法則 | 変更頻度 |
|---|---|---|
| `x-session-id` | GUID（ハイフンあり）＝ telemetry `sessionId` | タブごと |
| `x-host-context` | `{"clientPlatform":"web","hostName":"officeweb"}`（SSR 内層では `appName:"SSR","appMode":"default"` を追加） | 固定 |
| `x-client-eligibility` | サーバー配布 JSON をそのまま返送（`isCopilotEligible` / `m365CopilotAcquisitionState:"acquired"` / `featureSet.uxFeatures:[CodeInterpreter,Designer,GPTV,Threads,WebGroundingControls]` / `shareSetting:"Confidential"\|"All"` / `copilotAdminPinSetting:"Pinned"`） | セッションごとに `/chat` SSR 応答で更新 |
| `x-client-flights` | `enablePromptAutoSuggestProvider,enableeipa,ReGroupHistoryPromptOnTop,EnableMtgSeriesSuggClient` | バージョン固定 |
| `x-client-language` / `x-client-localtime` | `zh-cn` / タイムゾーン付き ISO8601 現在時刻 | リクエストごと |
| `x-edge-shopping-flag` | `0` | 固定 |
| `x-anchormailbox` | `Oid:{oid}@{tid}` | ユーザー単位 |
| `x-routingparameter-sessionkey` | `requestId`（ハイフンなし） | ターンごと |
| `x-ms-mac-appid` / `hostingapp` / `version` | `f6859b87-…` / `BizChatMetaOS` / `ocv-inapp-feedback-shared_local_build` | フィードバック部品のみ |
| `clientname` / `clientbuild` | `CWC` / `1.0.20260819.6` | バージョン単位 |
| `client-id` / `client-version` (OneCollector) | `NO_AUTH` / `1DS-Web-JS-x.y.z` | SDK 単位 |
| `x-dc-hint` | `WestUS2` | データセンターヒント |
| `x-scenario` | `OfficeWebIncludedCopilot`（小文字変種 `officeweb` も出現） | 固定 |
| `x-events-source` | `recovered-localstorage`（オフライン復旧バッチのみ） | 特殊ケース |

**`client_health_ping`（非公開ヘルスプローブ）**：
`GET /client_health_ping?type={documentLoad|loggerInit|mainLoad}&route=%2Fchat&traceId={reqid}&sessionId={sid}` → 204。ページ読み込みごとに厳密に 3 回・固定順序で送信される。**低コスト高効果の擬似化項目。**

---

## 5. ECS 設定配信の解析

### 5.1 `clients.config.office.net/user/v1.0/web/policies`

`Authorization: Bearer <clients.config.office.net/.default>`（`scope=UserPolicies.Read`、レポート 03 #3/#9/#24 参照）を付与。レスポンス：

```json
{"policiesHash":"<POLICIES_HASH>",
 "value":[{"policyType":1,"priority":0,
   "policiesPayload":[{"app":"office16","platform":"Web","settingId":"office16;L_CopilotPinning",
                       "type":"REG_DWORD","value":"1","valueName":"CopilotPinning"},…]}]}
```

純粋な IT 管理者ポリシー（Copilot ピン留め等）でありチャット A/B には関与しない。**GET は冪等で安定している**ためそのまま透過または `policiesHash` を固定利用できる。

### 5.2 `ecs.office.com/config/v1/Fluid/0.0.0.1`（15KB 設定）

クエリ：`agents=FluidExperiences,Segmentation&audience=Production&userId={oid}&tenantId={tid}&hostName=M365Chat`。数百のフラグを返却し、**その中の 1 項目が Sydney `variants` を直接上書きしている**：

```
loopApp.isNotebooksInfographicsSydneyVariantsOverride =
  "cdximage_gen_gpt_image_2_prod,cdiimage_gen_gpt_image_1_5,…,feature.EnableBypassHelix3PFlightAllowListWithRequestVariants"
```

### 5.3 A/B 振り分け機構とハードコード `variants` の露出リスク

振り分けチェーン：`ECS (デバイス別 EcsConfigIds) → フロントエンドが variants を組み立て → WS URL query.variants ＋ 初回フレーム arguments[0].optionsSets`、同時に `Taos.Session.Flights + FlightsHash` で割り当て集合を報告する。**そのためサーバーは「当該ユーザーの `EcsConfigIds` から導出される `variants` ≡ 実際の WS `query.variants` ≡ テレメトリ `SydneyVariants`」の三者整合性チェックを実施できる。**

実測 diff（ブラウザ `har1`〜`har6` vs `internal/chathub/client.go:173` のハードコード値）：

- ブラウザにあり本実装に欠けているもの **22 項目**（挙動に影響する高リスクスイッチを含む）：
  `rich_responses, SingletonEnvOn, EnableComposeWidget, -agt_researcheragent_enableMemoryRead, agt_researcheragent_enableMemoryRead, feature.EnablePersonalization, feature.EnableResearchSteering, feature.EnableResearcherTodo{ObserverSlim,SummarizerPacing,Observer}, feature.EnableCodeInterpreterConversion, feature.EnableBase64DataInMessageAnnotations, feature.EnableSkipEmittingMessageOnFlush, feature.EnableSkipRehydrationForSpeCIdImages, feature.EnableRemoveEmptySourceAttributions, feature.EnableContentApiandDocTypeHtmlInRichAnswers, agt_module_attr_enableReferencesForCodeInterpreter, agt_module_enableCodeInterpreterHallucinatedUrlFilter, cdxenablefccinmainline, cdxenablerenderforisocomp, cdxgrounding_api_v2_rich_web_answers_reference_bottom_force`
- 本実装に余分に存在する **3 項目**（実トラフィック未出現）：`feature.turnOnWorkTabRecommendation, turnOffWorkTabUpsellFromClient, feature.EnableCuaTakeControlApi`
- `-agt_researcheragent_enableMemoryRead`（負号付き＝メモリ読み取り無効）に注意。**有無そのものがサーバー側のメモリ書き込み挙動を変える**ため単なる装飾フラグではない。

結論：**`variants` は静的定数ではなくユーザー／flight ごとの動的集合である**。最もリスクの低い手法は初回ログイン時の ECS / `Taos.Flights` から導出してアカウント別にキャッシュすること。全アカウント一律のハードコードはアカウント軸でクラスタリング可能な異常シグネチャを生み出す。

---

## 6. Trouter / ChatHub のハートビート周期と切断判定

### 6.1 Trouter `v4/c` 長時間接続（`go.trouter.teams.microsoft.com`）

```
WSS /v4/c?tc={"cv":"2025.30.01.1","ua":"BizChat","hr":"","v":"3639/1.0.0"}
       &timeout=40 &epid={sessionId} &dom=m365.cloud.microsoft
       &cor_id={guid} &con_num={epoch_ms}_0 &check={epoch_ms}
ハンドシェイク直後: send  5:::{"name":"user.authenticate","args":[{"headers":{"Authorization":"Bearer …"}}]}
recv:  5:1::{"name":"trouter.connected","args":[{"id":"<TRouter_CONNECTION_ID>",…
         "url":"https://pub-ent-ince-10-f.trouter.teams.microsoft.com:8443/v4/f/{id}/",…}]}
recv:  trouter.message_loss ×N（切断期間中の tag/etag 一覧）
ハートビート: 40秒ごと send 5:{n}+::{"name":"ping"}   ← 実測 09:55:52 / :92 / 56:32、厳密に 40 秒
                      recv 6:::{n}+["pong"]
```

- `timeout=40` がサーバーの切断判定しきい値：**40 秒間無フレームで死活断判定**。アプリ層 ping 周期も正確に 40 秒。
- 切断復旧後にサーバーが `message_loss`（`tag="", messaging, messagingsync…`）を補完配信し、クライアントが差分取得する。`message_loss` を無視しても chat 自体は動くが、CoT 系メッセージの取りこぼしにつながる（`COTReceivedOverTrouter` イベントが Trouter 経由の CoT 配信を裏付け）。

### 6.2 ChatHub SignalR ハートビート（`substrate.office.com/m365Copilot/Chathub`）

- ハンドシェイク：send `{"protocol":"json","version":1}` → recv `{}` → **send `{"type":6}`（クライアント主導の初回 ping）**
- アイドル期間：サーバーが **15±1 秒** ごとに `{"type":6}` を送り、クライアントが即応答。双方向から発信可能（`har1` で 1785923758.5 server → 1785923758.7 client が交錯）。
- 切断判定：SignalR デフォルト `ServerTimeout=30s`（双方向）。実測では最長無音 15 秒でしきい値に迫った例なし。
- Go 現状（`client.go:716`）：`type:6` への受動応答は実装済み ✓ だが**ハンドシェイク直後の能動初回 ping が欠如**。意味的には等価だが時系列指紋が僅かに異なる（低リスク）。

### 6.3 Sydney 層の再接続パラメータ

`SydneyReconnectAttempt metaData = {"attempt":1,"maxAttempts":3,"backoffDelayMs":500}` → **最大 3 回再接続、500ms 指数バックオフ**。`ConnectionClosed` の `metaData` は全フレーム統計 `signalCounts`（up: `type6×1, type4×1, type1×2`、down: `type1×15, type2×1, type3×1`、`errorCount:0`）を記録してサーバーと突合する。本実装の接続がこうしたカウントパターン（例：`type:4` ストリーム呼び出し完了）を一切生成しないと、突合側で非対称が検出され得る。

---

## 7. 擬似度スコアカード（Go クライアント vs 実ブラウザ、リスク降順）

| # | 観点 | 実ブラウザ | 本プロジェクト現状 | サーバー側観測性 | リスク | 推奨対応 |
|---|---|---|---|---|---|---|
| 1 | **テレメトリの存在性** | 3 系統すべて稼働（`/events` ＋ OneCollector ＋ `health_ping`）、ログイン後 30 秒に集中送信 | すべてゼロ | 「chat WS 通信があるのにテレメトリ皆無」は最も容易な全体異常クラスタリング特徴 | **P0** | 最小案：ログイン後に `client_health_ping` ×3 ＋ `/events` 2 バッチを送信（実 payload 構造を複製、`eventId` は §1.3 参照） |
| 2 | **`variants` 集合** | ECS 動的派生、挙動スイッチ 22 項目含む | 51 項目ハードコード（22 欠落・3 余剰） | WS クエリ直接参照＋`EcsConfigIds` 突合 | **P0** | 初回実セッションからアカウント別に取得キャッシュ。負号付き項目（`memoryRead`）は個別精査 |
| 3 | **Trouter 長時間接続** | ログイン時必須確立、40 秒 ping | なし | 接続存在チェックで一発判別 | **P1** | 少なくともアクティブセッション中は 1 本の Trouter 接続を維持（認証＋ping のみで可、メッセージ消費不要） |
| 4 | UA エコシステム整合性 | Edge 139 ↔ `sec-ch-ua` 139 ↔ gec 139、または Chrome 150/151 一式 | Firefox/148 単体 UA（`sec-ch-ua` なし、Firefox としては整合） | ヘッダー組み合わせ統計 | P1 | Firefox 方式自体は技術的に整合。母集団分布に寄せたい場合は Chrome 一式＋擬似 `sec-ch-ua` へ切替 |
| 5 | `x-client-*` ヘッダー（m365 ドメイン） | `eligibility`/`host-context`/`session-id`/`flights`/`localtime` を全付与 | `m365.cloud.microsoft` 静的取得時に未付与 | SSR / eligibility 検証ログ | P1 | `eligibility` JSON は §4 サンプルを固定利用可能、`host-context`/`session-id` は低コストのため追加推奨 |
| 6 | ECS / policies 取得 | 起動時に policies ＋ Fluid config を GET | なし（内容自体は不要） | 「当該ユーザーが一度もポリシーを取得していない」弱シグナル | P2 | 低優先。セッション初期化時に policies を 1 回 GET する程度で十分 |
| 7 | SignalR 時系列 | 能動初回 ping ＋ 15 秒双方向 ＋ `type:4` 完了フレーム | 受動 pong のみ | `ConnectionClosed` `signalCounts` 突合 | P2 | ハンドシェイク直後の初回 ping を追加。`type:4` の要否はプロトコル解析（レポート 01）と整合 |
| 8 | セッション ID 形式 | GUID／ハイフン除去の 2 形態、4 層相関 | 一致 ✓ | — | ✅ | 現状維持 |
| 9 | ChatHub WS パラメータ | 13 個のクエリパラメータが完全一致 | 一致 ✓（`BuildWSURLWithOptions`） | — | ✅ | 現状維持 |
| 10 | `optionsSets` | 33 項目（§1.3 `SydneyOptionsSets` 全文） | 基本セット＋シナリオ追加 | WS 初回フレーム | P2 | `har1` の `SydneyOptionsSets` 全文に合わせて校正 |

---

## 8. 最小擬似化改修リスト（費用対効果順）

1. **`health_ping` 3 連発**（Go 約 20 行）：ログイン成功直後に `documentLoad` / `loggerInit` / `mainLoad` を順次 GET（既存の `sessionID`/`requestID` を流用）。
2. **`variants` 置換**：`har1` WS URL の完全な `variants` 文字列で `client.go:173` 定数を置換（+22 項目、−3 項目）。
3. **`/events` 2 バッチ**：起動バッチ（`EventLoggerClientCreated + StoreStateInfo + WebVitals(TTFB)`）＋ 毎ターン終了バッチ（`QuerySubmit/CopilotSuccessResponseRendered/StreamingLatency`）。`context.sessionId` を `X-Session-Id` と一致させる。
4. **Trouter キープアライブ goroutine**：WSS `v4/c` ＋ `user.authenticate` ＋ 40 秒 ping ループ。セッション 5 分アイドルで切断可。
5. （任意）Chrome UA 一式への切替：`plugins.go`/`m365cloud.go`/`server.go` 等 4 箇所のハードコードを同期変更する必要あり。

---
*生成：opencode har-mining タスク 08。解析スクリプトは一時ディレクトリに保存（`tel_scan`/`tel_events`/`tel_ext`/`tel_syd`/`tel_cookies`/`ecs_ws`/`variants_diff.py`）*

---

## 実装チェックリスト

> 最小擬似化改修リスト（費用対効果順）。詳細な根拠は §7 スコアカードおよび §8 参照。

- [ ] `health_ping` 3 連発（約 20 行）：ログイン成功後に `documentLoad`/`loggerInit`/`mainLoad` を順次 GET（既存 `sessionID`/`requestID` 再利用）
- [ ] `variants` 置換：実セッション採取の `variants` 文字列で `client.go:173` 定数を置換（+22 項目 / −3 項目、負号付き `memoryRead` は個別確認）
- [ ] `/events` 最小テレメトリ 2 バッチ：起動バッチ（`EventLoggerClientCreated`+`StoreStateInfo`+`WebVitals`）＋毎ターン終了バッチ（`QuerySubmit`/`CopilotSuccessResponseRendered`/`StreamingLatency`）、`context.sessionId` と `X-Session-Id` を一致させる
- [ ] Trouter キープアライブ goroutine：WSS `v4/c` ＋ `user.authenticate` ＋ 40 秒 ping ループ（5 分アイドルで切断可）
- [ ] （任意）Chrome UA 一式へ切替（`plugins.go`/`m365cloud.go`/`server.go` 等 4 箇所を同期変更）
- [ ] SignalR ハンドシェイク直後の能動初回 ping を追加（時系列指紋の整合、低リスク）
