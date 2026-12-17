# HAR リバースエンジニアリングレポート 02：`substrate.office.com` および `graph.microsoft.com` 全業務エンドポイント

> **本ドキュメントが答える問い**：チャット主経路以外に M365 Copilot フロントエンドが呼び出している業務エンドポイントの全容――`substrate` / `graph` / `designer` 3 ドメインの全エンドポイント列挙、画像生成の完全呼び出しチェーンとスロットリングシグナル、認証体系（JWT scope / `fileToken` / `x-anchormailbox`）、および各発見事項の 2API プロジェクトに対する価値分類と実装提案。
>
> データソース：ローカルキャプチャファイル `har1.har`〜`har6.har`（計 6 ファイル、約 2,225 エントリ）
> 解析手法：Python による HAR 全量解析（HTTP エントリ ＋ `_webSocketMessages` WebSocket フレーム逐次解析）
> アカウントサンプル：
> - アカウント A（`har1`/`har2`/`har3`）：`user-a@example.com`、OID `<USER_A_OID>`、テナント `<TENANT_ID>`、`licenseType=Starter`、ring=`Dogfood`
> - アカウント B（`har4`/`har5`/`har6`）：`user-b@example.com`、OID `<USER_B_OID>`、同一テナント
>
> 補足：調査候補にあった `dataservice.o365filtering` は本 6 HAR で**出現ゼロ**。独立エンドポイント `m365Copilot/UploadFile` も未出現（アップロードは `graph.microsoft.com/v1.0/me/drive/special/copilotuploads` ＋ OneDrive 経路を使用、§4.2 参照）。

---

## 目次

1. [`substrate.office.com/m365Copilot/*` エンドポイント全件列挙](#1)
2. [`substrate.office.com/search/api/v1/*`](#2)
3. [`substrate.office.com/puds/v1/*`](#3)
4. [`graph.microsoft.com/v1.0/*`](#4)
5. [`designerapp.officeapps.live.com/designerapp/*`（画像生成経路の中核）](#5)
6. [画像生成の完全呼び出しチェーンと throttling シグナル（深掘り）](#6)
7. [`m365.cloud.microsoft` サーバー関数（`_serverFn` / `POST /chat` action）](#7)
8. [認証体系の復元（JWT scope / `fileToken` / `x-anchormailbox`）](#8)
9. [価値分類総覧 P0 / P1 / P2](#9)
10. [M365-Copilot2API 向け実装提案](#10)

---

<a id="1"></a>
## 1. `substrate.office.com/m365Copilot/*` エンドポイント全件列挙

### 1.1 `wss://substrate.office.com/m365Copilot/Chathub/{oid}@{tid}` — チャット主経路（P0）

- **メソッド**：GET（WebSocket アップグレード、HTTP 101）
- **出現箇所**：`har1#364/#590/#650/#789/#873/#976`、`har4#4/#163/#194/#201/#211/#246/#546`
- **完全 URL パラメータ**：
  ```
  wss://substrate.office.com/m365Copilot/Chathub/{oid}@{tenantId}
    ?chatsessionid={hex32}
    &XRoutingParameterSessionKey={chatsessionidと同値}
    &clientrequestid={uuid}
    &X-SessionId={uuid}
    &ConversationId={uuid}            // 2 ターン目以降も継続付与
    &access_token=<JWT>               // aud=substrate.office.com/sydney
    &variants=<カンマ区切りflight一覧> // 下記の詳細参照
    &source=%22officeweb%22
    &product=Office
    &agentHost=Bizchat.FullScreen
    &licenseType=Starter              // ★ アカウントのライセンス等級（平文）
    &isEdu=false
    &agent=web
    &scenario=OfficeWebIncludedCopilot
  ```
- **プロトコル**：Microsoft SignalR JSON（ハンドシェイク `{"protocol":"json","version":1}` → `{}`、ping/pong は `{"type":6}`）
- **リクエスト構造**（invoke フレーム、type:1/4）：
  ```json
  {"arguments":[{
    "source":"officeweb",
    "clientCorrelationId":"<hex32>",
    "sessionId":"<hex32>",
    "optionsSets":[ /* 後述 */ ],
    "streamingMode":"ConciseWithPadding",
    "allowedMessageTypes":["Chat","Suggestion","InternalSearchQuery","Disengaged",
      "InternalLoaderMessage","Progress","GeneratedCode","RenderCardRequest","AdsQuery",
      "SemanticSerp","GenerateContentQuery","GenerateGraphicArt","SearchQuery",
      "ConfirmationCard","AuthError","DeveloperLogs","TriggerPlugin","HintInvocation",
      "MemoryUpdate","EndOfRequest","TriggerConfirmation","ResumeInvokeAction",
      "ResumeUserInputRequest","TriggerUserInputRequest","EscapeHatch","TriggerPluginAuth",
      "ResumePluginAuth","SideBySide","ReferencesListComplete","SwitchRespondingEndpoint"],
    "threadLevelGptId":{},
    "traceId":"<hex32>",
    "isStartOfSession":false,
    "clientInfo":{"clientPlatform":"mcmcopilot-web","clientAppName":"Office",
      "clientEntrypoint":"mcmcopilot-officeweb","ProductCategory":"Chat",
      "clientAppType":"Web","productEntryPoint":"ChatPanel","deviceOS":"Windows"},
    "message":{
      "author":"user","inputMethod":"Keyboard","text":"こんにちは",
      "entityAnnotationTypes":["People","File","Event","Email","TeamsMessage"],
      "requestId":"<hex32>",
      "locationInfo":{"timeZoneOffset":8,"timeZone":"Asia/Shanghai"},
      "locale":"zh-cn","messageType":"Chat","experienceType":"Default",
      "connectedFederatedConnections":["dummyId"]},
    "extraExtensionParameters":{},"options":{}
  }],"target":"chat","type":1}
  ```
- **レスポンスフレーム構造**（`type:1` `target:"update"` ストリーミング ＋ `type:2` 完了フレーム）：
  - Progress フレーム：`messages[].messageType="Progress"`、`contentType:"EarlyProgress"`
  - **`throttling` フィールド（毎ターン送信）**：
    ```json
    "throttling":{"maxNumUserMessagesInConversation":600,
                  "numUserMessagesInConversation":3,
                  "numLongDocSummaryUserMessagesInConversation":0}
    ```
    （`har1#364` msg、`har4#194` msg6 等、単一会話上限 **600 件**）
  - 差分テキスト：`writeAtCursor` カーソル追記 ＋ `patches[]`（JSON-Patch `op:replace` `path:"/{messageId}/spokenText"`）
  - 完了：`conversationTransferToken`（base64 → `{"type":"FullConversation","conversationId":"..."}`）、`suggestedResponses[]`、`scores[{component:"BotOffense"|"dea_violation",score}]`
  - クライアント計測送信：`{"arguments":[{"Timestamps":{"RequestSent":..,"FirstTokenReceived":..}}],"target":"Metrics","type":1}`
- **`optionsSets` 主要 flight**（`har1#364` SEND）：
  `cwc_flux_image, cwc_code_interpreter, cwcfluxgptv, flux_v3_gptv_enable_upload_multi_image_in_turn_wo_ch, gptvnorm2048, cwc_fileupload_odb, update_memory_plugin, add_custom_instructions, cwc_flux_v3, flux_v3_progress_messages, enable_batch_token_processing, enable_gg_gpt, flux_v3_references(_entities/_ci), add_filestore_filetype, flux_v3_image_gen_enable_dimensions/non_watermarked_storage/icon_dimensions/system_text_with_params/designer_dimensions_meta_prompting_in_system_prompts/story, code_interpreter_interactive_charts, rich_responses`
- **URL `variants` 重要リスト**（`har1#364`、サーバー機能スイッチ全集）：
  ```
  EnableMcpServerWidgets, feature.EnableImageGenInsufficientTokensThrottled,     // ★ 画像生成スロットル①
  feature.EnableImageGenSystemCapacityThrottled,                                 // ★ 画像生成スロットル②
  feature.EnableLuForChatCIQ, feature.enableChatCIQPlugin, EnableRequestPlugins,
  feature.EnableSensitivityLabels, EnableUnsupportedUrlDetector,
  feature.IsCustomEngineCopilotEnabled, feature.bizchatfluxv3, feature.enablechatpages,
  feature.enableCodeCanvas, feature.turnOnDARecommendation, IncludeSourceAttributionsConcise,
  feature.EnableDeduplicatingSourceAttributions, feature.IsCitationsReferencesOutputEnabled,
  feature.enableDeltaStreamingForReferences, feature.enablereferencesforagents,
  feature.EnableCodeInterpreterConversion, Enable3PActionProgressMessages,
  feature.enableClientWebRtc, feature.EnableMeetingRecapOfSeriesMeetingWithCiq,
  feature.StorageMessageSplitDisabled, SingletonEnvOn, cdxenablefccinmainline,
  EnableComposeWidget, -agt_researcheragent_enableMemoryRead,   // 負号 = 明示無効化
  feature.cwcallowedos, feature.EnableMergingPureDeltas, feature.disabledisallowedmsgs,
  feature.enableGenerateGraphicArtOptionsSet, cdximagen,
  feature.EnableClientFileURLSupportForOfficeWebPaidCopilot,     // ★ Paid Copilot ファイル URL 能力検出
  feature.EnableDesignEditorImageGrounding, feature.EnableDesignerEditor,
  feature.EnablePersonalization, feature.EnableConversationShareApis,
  feature.EnableContentApiandDocTypeHtmlInRichAnswers,
  feature.OfficeWebToHelix, ...Agt_bizchat_enableGpt5ForHelix    // ★ GPT-5 for Helix スイッチ
  ```

### 1.2 `/m365Copilot/CustomInstructions?variants=feature.EnablePersonalization` — カスタム指示 CRUD（P0）

| 操作 | メソッド | HAR 参照 | ステータス |
|---|---|---|---|
| 一覧 | GET | `har6#23/#27/#30/#32/#35` | 200 |
| 作成 | POST | `har6#29` | 200 |
| 削除 | DELETE `/{base64ItemId}` | `har6#33` | 204 |

- **POST リクエストボディ**：
  ```json
  {"instruction":"You are an AI assistant accessed via an API...Today's Yap score is: {Yap-Score}.",
   "userAssignedName":"Global Instruction",
   "useCase":"GenericChat"}
  ```
- **POST レスポンス**：
  ```json
  {"id":"<MAILBOX_ITEM_ID>",  // メールボックス GUID 主キー
   "conversationId":"<SERVER_CORRELATION_ID>",
   "requestId":"<CLIENT_REQUEST_ID_HEX>",
   "result":{"value":"Success","serviceVersion":"1.0.03520.49037"}}
  ```
- **GET レスポンス**：
  ```json
  {"instructions":[{"id":"<MAILBOX_ITEM_ID>","instruction":"...","displayName":"",
    "useCase":"Copilot Custom Instruction"}],
   "result":{"value":"Success","renewCert":false,"serviceVersion":"1.0.03520.49037"}}
  ```
- **DELETE**：URL = `CustomInstructions/{id}?variants=feature.EnablePersonalization`、204 空ボディ。
- ヘッダーに `x-anchormailbox: Oid:{oid}@{tid}` ＋ Bearer トークンが必須。
- 補足：POST の `instruction` 内容はシステムプロンプトへそのまま注入される原文（自由テキストが LLM の system prompt へ直通する）。

### 1.3 `/m365Copilot/PersonalizationUserFlags?variants=feature.EnablePersonalization` — メモリスイッチ（P0）

- **GET** (`har6#8`) レスポンス：
  ```json
  {"isMemoryEnabled":false,"isCustomInstructionEnabled":true,
   "isPersonalizationEnabledByTenant":true,
   "isInsightsFromConversationHistoryEnabled":false,
   "isM365GraphContentEnabled":false,
   "result":{"value":"Success","renewCert":false}}
  ```
  ★ これら 5 つの真偽値でテナント級＋ユーザー級のパーソナライズ権限を完全に把握できる。
- **POST**（部分更新セマンティクス、変更フィールドのみ送信）：
  - `har6#10`: `{"isMemoryEnabled":true}` → 200 `{"result":{"value":"Success","message":"Successfully updated personalization user flags."}}`
  - `har6#21`: `{"isCustomInstructionEnabled":false}` → 200 同上
- 同等のフロントエンドラッパー：`POST https://m365.cloud.microsoft/chat` ボディ `{"action":"GetPersonalizationUserFlags"}`（`har1#122`、`store.personalizationFlags` 配下に同一構造を返却）。

### 1.4 `/m365Copilot/EventListener/Client?EventId=ExecuteAction` — コネクタ／MCP 列挙（P0）

- **メソッド**：POST（別途 OPTIONS 204 プリフライトあり、`har1#245`）
- **リクエストボディ** (`har1#240`)：
  ```json
  {"ConversationId":"",
   "clientData":{"Verb":"list_connectors","Data":{"skipFunctions":true},
                 "MessageId":"","VisualElementId":""}}
  ```
- **レスポンス**（抜粋）：
  ```json
  {"data":{"messages":[{"status":"Success","executeActionResult":[
    {"id":"AiwynTaxMCP01","name":"Aiwyn Tax","description":"Aiwyn Tax","icon":"...",
     "pluginType":"FederatedConnector","connectionState":"None",
     "auth":{"type":"OAuthPluginVault","referenceId":"<VAULT_REFERENCE>"},   // base64 vault 参照
     "additionalMetadata":{"dataSourceName":"Aiwyn Tax",
       "connectionIds":["AiwynTaxMCP01"],
       "providerIds":["<CONNECTOR_PROVIDER_ID>"],
       "isInstalled":true,
       "federatedConnectionIds":["AiwynTaxMCP01"],
       "federatedProviderIds":["<CONNECTOR_PROVIDER_ID>"]}},
    {"id":"ArticleGalaxyMCP01",...},{"id":"AutodeskMCP01",...},
    {"id":"BitlyMCP01",...},{"id":"BlockscoutMCP01",...},{"id":"BoardwiseMCP01",...},
    {"id":"CanvaMCP01",...} /* 計数十件の MCP / Federated Connector */]}]}}
  ```
- ★ この Verb は会話コンテキストなし（`ConversationId:""`）で直接呼び出せ、テナントにインストール済みの全 Federated Connector（MCP サーバー）一覧と OAuth vault 参照を取得できる――「そのアカウントが接続可能な外部ツール」の完全プローブとなる。

### 1.5 未出現だが存在が確認されている `m365Copilot` サブパス

ChatHub の flight から存在が裏付けられるが今回 HAR に未出現のエンドポイント（今後の採取目標）：
- `UploadFile`（flight `cwc_fileupload_odb`/`add_filestore_filetype` に対応）
- Conversation Share API（flight `feature.EnableConversationShareApis`）
- Memory Update プラグインコールバック（`allowedMessageTypes` に `MemoryUpdate` を含む）

---

<a id="2"></a>
## 2. `substrate.office.com/search/api/v1/*`

### 2.1 `POST /search/api/v1/userconfig` — 検索コンテンツソース設定（P2）

- 出現：`har1#236`、`har3#222`（＋OPTIONS#223）、`har6#3`
- リクエストボディ：
  ```json
  {"RequestedConfigTypes":["ContentSources"],
   "Scenario":{"Name":"officeweb"},
   "TextDecorations":"Off","UICulture":"zh-cn"}
  ```
- レスポンス：
  ```json
  {"ContentSourcesConfigResponse":{"Sources":[
    {"ContentSource":["SharePoint","OneDriveBusiness"],
     "SourceDisplayName":"SharePoint - OneDrive",
     "IconUrl":"https://res.cdn.office.net/.../sposite.svg",
     "EntityType":"File"}]},
   "Instrumentation":{"TraceId":"<SEARCH_TRACE_ID>"}}
  ```
- 価値：アカウントが検索可能な Graph コンテンツソースを判別できる（法人アカウントは SharePoint/OneDrive を返すが個人 MSA は空になる可能性が高い）→ 弱アカウント属性シグナル。

### 2.2 `POST /search/api/v1/suggestions?setflight=disablePromptRerankPerClientLayout,EnableMtgSeriesSugg` — 入力サジェスト（P1）

- 出現：`har1` で計 25 回（`#361/#363/#365/#372/#373/#872/#887`…、一部 `status=0` クライアントキャンセル）、`har4#1/#3` `status=0`
- リクエストボディ（`har1#363`）：
  ```json
  {"Scenario":{"Name":"Harmony.Web.Copilot_QF",
    "Dimensions":[{"DimensionName":"Canvas","DimensionValue":"Default"},
                  {"DimensionName":"UserLicenseType","DimensionValue":"Starter"},   // ★ ライセンス次元
                  {"DimensionName":"UserExperience","DimensionValue":"Web"}]},
   "EntityRequests":[
     {"EntityType":"Prompt","Query":{"QueryString":"nh"},"Size":10,
      "PropertySet":"ProvenanceOptimized","Provenances":["Exchange"]},          // ★ 過去プロンプト候補
     {"EntityType":"People","Query":{"QueryString":"nh"},"Size":10,
      "Filter":{"And":[{"Or":[{"Term":{"PeopleType":"Person"}},
                              {"Term":{"PeopleType":"Other"}}]},
                       {"Or":[{"Term":{"PeopleSubtype":"OrganizationUser"}},
                             {"Term":{"PeopleSubtype":"Guest"}},
                             {"Term":{"PeopleSubtype":"OrganizationContact"}}]}]},
      "Provenances":["Mailbox","Directory"],"ServeNoEmailContacts":true,"From":0},
     {"EntityType":"File","Query":{"QueryString":"nh"},"Size":10},
     {"EntityType":"Event","Query":{"QueryString":"nh"},"Size":10}],
   "SearchContext":{"InputContext":[{"Name":"CopilotConversationId","Value":""},
                                    {"Name":"TurnCount","Value":"0"}]},
   "TextDecorations":"Forward","TimeZone":"UTC",
   "LogicalId":"<LOGICAL_ID>","Cvid":"<CVID>"}
  ```
- レスポンス（結果なし時）：`{"Groups":[],"LayoutHints":{"BestMatchSuggestions":[]},"Instrumentation":{"TraceId":"..."}}`
- 価値：
  - `EntityType=Prompt` ＋ `Provenances=["Exchange"]` ＝ メールボックス履歴から頻出プロンプトを抽出（メモリマイニングに活用可）
  - People / File / Event の 3 種エンティティ検索 ＝ 複雑な Graph クエリ不要のあいまい検索 API
  - ヘッダーに `x-anchormailbox` が必須

---

<a id="3"></a>
## 3. `substrate.office.com/puds/v1/*`

### 3.1 `PATCH /puds/v1/me/settings/copilot` — Copilot Web 設定（P1）

- 出現：`har6#14/#17`、いずれも 204 No Content
- リクエストボディ：
  ```json
  {"isWebSearchInWebEnabled":false}   // har6#14 Web 検索オフ
  {"isWebSearchInWebEnabled":true}    // har6#17 Web 検索オン
  ```
- レスポンスボディなし。ヘッダーは同じく `x-anchormailbox` ＋ Bearer 必須。
- PUDS ＝ Personalization User Data Store。このキーでチャットの Web 検索有効／無効を制御できる。2API 側では「セッション単位の Web 検索スイッチ」として利用できるほか、他の設定項目（conversation history 等）の読み書きテンプレートにもなる。
- 注意：GET 方向は未採取のため、`GET /puds/v1/me/settings/copilot` で直接取得可能かは今後の検証対象。

---

<a id="4"></a>
## 4. `graph.microsoft.com/v1.0/*`

### 4.1 `GET /me/informationProtection/sensitivityLabels` — 秘密度ラベル（P1）

- 出現：`har1#235`、`har2#90`、`har3#49` いずれも 200
- レスポンス：`{"@odata.context":"...users('<USER_A_OID>')/informationProtection/sensitivityLabels","value":[]}`
- 価値：アカウントのコンプライアンス機能検出。ラベル設定済みテナントは非空配列を返し、フロントエンドがファイルアップロード時のラベル UI 表示に使う。

### 4.2 `GET /me/drive/special/copilotuploads` — Copilot アップロード専用ディレクトリ（P0★）

- 出現：`har1#238` (GET 403)、`har3#194` (GET 403) ＋ OPTIONS#195
- 403 レスポンスボディ（エラー指紋）：
  ```json
  {"error":{"code":"notAllowed",
    "innerError":{"code":"provisioningNotAllowed"},
    "message":"You do not have access to create this personal site or you do not have a valid license"}}
  ```
- 極めて高い価値：
  - M365 Copilot の**ファイルアップロード経路の第 1 ホップ**（flight `cwc_fileupload_odb`）。通常の有効アカウントなら 200 で driveItem を返す。
  - `provisioningNotAllowed` ＝ OneDrive 個人サイト未プロビジョニングであり、**「OneDrive 個人サイトなし」と「Copilot ライセンスなし」を正確に切り分け可能**。
  - 2API プロジェクトでは実チャットより遥かに低コストなアカウント能力事前チェックとして利用できる。

### 4.3 `GET /me/licenseDetails` — ライセンス明細（P0★）

- 出現：`har3#216`（＋OPTIONS#219）、200
- レスポンス主要フィールド（抜粋）：
  ```json
  {"value":[{"skuPartNumber":"STANDARDPACK",
    "servicePlans":[
      {"servicePlanName":"MDOLITE_ENTERPRISE","provisioningStatus":"Success"},
      {"servicePlanName":"MICROSOFT_TEAMS_EVENTS","provisioningStatus":"Success"},
      {"servicePlanName":"Bing_Chat_Enterprise","provisioningStatus":"Disabled"},
      ...
      {"servicePlanName":"GRAPH_CONNECTORS_SEARCH_INDEX","provisioningStatus":"Disabled"}]}]}
  ```
- 価値：`servicePlans` から `MICOPT`/`SPZA_IW`/`Bing_Chat_Enterprise`/`Microsoft_365_Copilot` 系の `provisioningStatus` を確認すれば Copilot 付与状況と機能サブセットを判定できる。サンプルアカウントは Copilot SKU なしでも Starter チャットが使えている（ChatHub URL 上は `licenseType=Starter`）ため、**Starter 無料枠は `licenseDetails` の明示 SKU に依存しない**。最終判定は ChatHub `throttling` 実測を基準とすること。

### 4.4 `GET /me/photos/96x96/$value` — アバター画像（P2）

- `har1#233`(404)、`har2#89/#91`(404)、`har3#47/#48`(404)。未設定時は 404。UI 用途のみ。

---

<a id="5"></a>
## 5. `designerapp.officeapps.live.com/designerapp/*`（Designer／画像生成ドメイン）

ホストページ：`GET https://designer.svc.cloud.microsoft/editor?designerhost=&clientName=CWC&hostAppName=officeweb&lng=zh-cn&correlationId={uuid}&hostChannel=WorldWide&iframeid={uuid}`（`har4#273`、200 HTML、CSP nonce 埋め込み）

### 5.1 `POST /designerapp/designai.ashx` — DesignAI マルチアクションゲートウェイ（P0★）

`multipart/mixed` プロトコル（boundary=`DesignAI-Boundary-Outer`）。1 リクエストに複数 JSON パートを載せられる。
- 出現：`har5#13` (200)
- リクエストパート例（`Action=GetOCR`）：
  ```json
  {"Action":"GetOCR","Scenario":"Posters",
   "Inputs":[{"Image":{"Url":"https://designerapp.officeapps.live.com/designerapp/document.ashx?path=%2F{oid}%2FSAM%2F0251614804959094137600.jpg&dcHint=WestUS2&fileToken=<REDACTED_TOKEN>"}}],
   "Hints":{},
   "Expectations":{"IncludeDesignAnalysisResult":false,"BatchSize":1,"OCRMinWordConfidence":0.75}}
  ```
- レスポンス（multipart）：
  ```json
  {"OCRResults":[{"Polygon":["27, 35","603, 35","603, 65","27, 65"],"Text":"1. 今日のAI業界5大重要ニュース..."}, ...]}
  ```
- 価値：座標ポリゴン付きの無料 OCR エンジン。既知の Action は `GetOCR`、JS チャンクからデザイン生成系 Action（シナリオ `Posters`）の存在も推定される。

### 5.2 `POST /designerapp/sam.ashx?Action=SAM` — 画像 embedding／セグメンテーション（P1）

- 出現：`har5#15` (200)
- リクエストボディ：
  ```json
  {"Content":"https://designerapp.../document.ashx?path=...&fileToken=<REDACTED_TOKEN>",
   "ContentType":"Url","EnableFileCacheUrl":"false",
   "EnableObjectDetection":"true","EnableGZipCompression":"true",
   "EnablePreprocessing":true,"Version":"v2",
   "ODCoef":0.5,"ODNMSThreshold":0.6,"ODTopK":100,"EmbeddingPrecision":"fp32"}
  ```
- レスポンス：`{"Embedding":"k05VTVBZAQB2AHsnZGVzY3InOiAnPGY0JywgJ2ZvcnRyYW5fb3JkZXInOiBGYWxzZSwgJ3NoYXBlJzogKDEsIDI1NiwgNjQsIDY0KSwgfSA..."}`（base64 → numpy マジック `\x93NUMPY`、descr `<f4`、shape `(1,256,64,64)` ――SAM 画像エンコーダ特徴マップ）
- 価値：画像理解のベクトル化パイプライン。Designer 権限があれば 2API 側で画像 embedding サービスとして転用可能。

### 5.3 `POST /designerapp/mediaprocessor.ashx` — メディア処理アクションゲートウェイ（P0★）

- 出現：`har5#3` (200)、OPTIONS#4
- リクエストボディ（`ImageSuperResolution`）：
  ```json
  {"ActionType":"ImageSuperResolution",
   "ActionPayload":{"ImageURL":"https://designerapp.../document.ashx?path=%2F{oid}%2FDocumentCache%2Fdesign-{uuid}%2Fmedia%2Fasset-{uuid}.png&dcHint=WestUS2&fileToken=<REDACTED_TOKEN>",
                    "MetaData":{"ScalingFactor":2}}}
  ```
- レスポンス：
  ```json
  {"ActionType":"ImageSuperResolution",
   "ActionResponse":{"MOBDOV":null,
     "ImageSuperResolution":{"ImageUrl":"https://designerapp.../document.ashx?path=%2F{oid}%2FSAM%2F0251614804959094137600.jpg&dcHint=WestUS2&fileToken=<REDACTED_TOKEN>"},
     "ImageAutoAdjust":null,"ObjectSuggestions":null,"NormalMap":null}}
  ```
- 既知の `ActionType`：`ImageSuperResolution`。レスポンススロットから `ImageAutoAdjust`、`ObjectSuggestions`、`MOBDOV`（背景除去系か）、`NormalMap` の 4 つの未観測アクションが示唆される。
- ★ 無料 2 倍超解像（`ScalingFactor` 調整可）。出力は `/SAM/` へ保存され新 `fileToken` が発行される。

### 5.4 `POST /designerapp/Export.ashx?forceUseDRS=true` — デザインエクスポート（P0★）

- 出現：`har5#52/#53/#56/#59` (200)、OPTIONS#54/#55/#57
- リクエスト：`Content-Type: application/octet-stream`、ボディは 70 バイト固定長の protobuf 断片（`+design-{uuid}\timage/png(\x0108@H` 等）
- レスポンス：
  ```json
  {"inferredArtifactType":null,"WebUrl":null,"crop":null,
   "url":"https://designerapp.officeapps.live.com/designerapp/Media.ashx/?id=<MEDIA_ID>.png&fileToken=<REDACTED_TOKEN>&dcHint=WestUS2",
   "manifestStoreJson":null,"progress":0,"exportId":null}
  ```
- `fileToken` base64 デコード：`{"TokenPrefix":"<TOKEN_PREFIX>","UserObjectId":"<USER_B_OID>","ClientName":"CWC"}`
- DRS ＝ Document Rendering Service。`forceUseDRS=true` でローカル canvas ではなくクラウドレンダリングを実行。

### 5.5 `GET /designerapp/Media.ashx/?id={uuid}.{ext}&dcHint=WestUS2[&fileToken=...]` — 完成メディア取得（P1）

- 出現：`har5#61/#64/#66/#68`（200、`image/png|jpeg`）。Export レスポンスの `url` がここを指す。
- `dcHint` はデータセンタールーティングヒント（`WestUS2`/`JapanEast` の双方を確認）。

### 5.6 `GET /designerapp/document.ashx?path=%2F{oid}%2F{Dir}%2F{file}[&dcHint=&speCId=&speType=&speIdx=&fileToken=]` — ドキュメント／キャッシュ読み取り（P0★）

- 実測ディレクトリ種別：
  - `%2F{folderGuid}%2FDallEGeneratedImages%2Fdalle-{uuid}...png`（DALL·E 生成物、`har4#175`〜`#216` で複数回 200、`dcHint=JapanEast`）
  - `%2F{folderGuid}%2FDallEGeneratedImages%2Fdalle-<GENERATED_IMAGE>.png`（`har4#489`〜`#550`）
  - `%2F{oid}%2FSAM%2F0251614804959094137600.jpg`（mediaprocessor 出力、`har5#8`）
  - `%2F{oid}%2FDocumentCache%2Fdesign-{uuid}%2Fmedia%2Fasset-{uuid}.png`（エディタ文書キャッシュ、mediaprocessor 入力）
- **二重認証経路**（`har5` 実証）：
  - `#8`：`fileToken` なし・Cookie のみ → **200**
  - `#12/#14/#16/#18/#23`：期限切れ `fileToken`（`TokenPrefix=<TOKEN_PREFIX>`）付き → **401**
  - 結論：Cookie セッションが優先され、`fileToken` は短命トークン（`TokenPrefix`＋`UserObjectId`＋`ClientName` の 3 要素）でセッションをまたぐと失効する。
- `speCId`/`speType`/`speIdx` ＝ SharePoint コンテンツアドレッシング（`SkipRehydrationForSpeCIdImages` flight に対応）。

### 5.7 `GET /designerapp/Account.ashx?action=ProfileInfo` / `?action=GetStorageInfo` — アカウント情報（P0★）

- `ProfileInfo`（`har4#354`、200）：
  ```json
  {"DisplayName":"UserB","UPN":"user-b@example.com",
   "AgeGroup":"Undefined","CompanyName":"","JobTitle":""}
  ```
- `GetStorageInfo`（`har4#452/#491`、`har5#19/#114/#122/#124`、全件 **403**）
- ★ `har5#22` RemoteUls ログに記録された 403 エラー原文：
  ```
  Account.ashx info. Status code 403, X-ErrorCode: ErrorDisallowedAADUser,
  Axios error code: ERR_BAD_REQUEST
  ```
- 価値：**`ErrorDisallowedAADUser` ＝ Designer が AAD 組織アカウントを拒否するエラー指紋**。完全な Designer ストレージは個人 MSA のみ利用可能。`har5` の「制限シナリオ」の真因はレート制限ではなくアカウント種別による拒否であり、2API 側で Designer 対応可否の事前判定に使える。

### 5.8 その他の designerapp エンドポイント

| エンドポイント | メソッド | HAR | 説明 | 等級 |
|---|---|---|---|---|
| `/designerapp/CreateKit.ashx?includesharedkits=true` | POST | `har4#446` (200 `[]`) | リクエスト `{"IncludeKitDefinition":false,"includesharedkits":true,"AppContext":{"Name":"Designer","SupportedSchemaVersions":"1.0.0"}}`、Kit テンプレート一覧（本アカウントは空） | P2 |
| `/designerapp/RemoteUls.ashx?usid={sid}&HostApp=CWC&Platform=Web&ReleaseChannel=` | POST | `har4×15`, `har5×7` (200) | ULS ログ一括送信（`{"G":..,"T":..,"M":"msg","C":383,"I":n,"D":50}` 配列）。**各上流リクエストのステータスコードとエラーコードが含まれる**（サイドチャネル情報源） | P2 |
| `tracerequest.designerapp.../TraceRequest.ashx` | POST | `har4#435`, `har5#49/#70/#106` | シナリオテレメトリ：`sessionInfo{userId,tenantId,buildVersion,docId,endpoint:"MiniApp-UnifiedEditor"...}` ＋ `requests[{scenarioName:"ActiveUsage"/"CoreUsage",stopReason:"DownloadArtifact",metadata:{aiActions:2,...}}]` | P2 |
| `rtc.designerapp.../RealTimeChannel.ashx?sessionId=&cid=` | WS(101) | `har4#477/#530` | エディタのリアルタイム共同編集チャネル | P2 |

---

<a id="6"></a>
## 6. 画像生成の完全呼び出しチェーンと throttling シグナル（深掘り）

### 6.1 チャット内画像生成チェーン（`har4` 実測、ChatHub WebSocket 内で完結）

```
ユーザーメッセージ（「画像を1枚生成して」）
  └─① ChatHub invoke フレーム: messageType=Chat, allowedMessageTypes に GenerateGraphicArt,
      optionsSets に cwc_flux_image/cwc_flux_v3/flux_v3_*  (har4#246 msg3 SEND, len=4030)
  └─② RECV Progress: contentGenerationProgressList=[{
        "contentType":"image","size":"Xlimage","orientation":"Portrait",
        "pollUrl":"<base64>",           // HTTP URL ではなくポーリング資格情報！
        "fileToken":"<IMAGE_FILE_TOKEN>",
        "ImageReferenceUrls":[]}]       // msg7, har4#246
  └─③ RECV ポーリング更新フレーム (msg18/msg19): ImageReferenceUrls が埋まる →
        https://designerapp.officeapps.live.com/designerapp/document.ashx
          ?path=%2F{genFolderGuid}%2FDallEGeneratedImages%2Fdalle-<GENERATED_IMAGE>.png
          &dcHint=JapanEast&speCId={uuid}&speType=Image&speIdx=0&fileToken=AAD-{uuid}
  └─④ ブラウザが GET document.ashx で画像取得 (har4#489〜#550, 200 image/png)
  └─⑤ type:2 完了フレーム: adaptiveCards に GenerateGraphicArt カード ＋ invocation 関数名
```

**`pollUrl` デコード**（`har4#163` msg6、base64 デコード）：
```json
{"PollId":"<POLL_ID>",
 "Intent":0,
 "FileToken":"<REDACTED_TOKEN>",
 "SubIntent":null,"Handled":true,"InteractionId":null}
```
内側の `FileToken` を再デコード：`{"TokenPrefix":"AAD-<TOKEN_PREFIX>","UserObjectId":"<USER_B_OID>","ClientName":"CopilotSydney"}`
→ 3 重ネストの資格情報（`pollUrl ⊃ FileToken ⊃ TokenPrefix`）であり、`ClientName` が発行元（`CopilotSydney` / `CWC`）を識別している。

生成パラメータはモデル側が決定し `invocation` フィールドで透過される（msg7 の `"invocation":"[\"{\\\"function\\\":{\\\"arguments\\\":\\\"{\\\\\\\"or..."`、orientation / prompt を含む function-call JSON）。

### 6.2 Throttling シグナル総覧

| シグナル | 場所 | 内容 | 発火の意味 |
|---|---|---|---|
| 会話ターンカウンタ | ChatHub 毎ターン RECV | `throttling:{maxNumUserMessagesInConversation:600,numUserMessagesInConversation:N}` | 単一会話 600 件のハード上限。N の増加をクォータ監視に活用可 |
| 画像生成スロットル flight① | ChatHub URL `variants` | `feature.EnableImageGenInsufficientTokensThrottled` | トークン消費に基づく画像クォータ不足スロットル（専用エラー返却） |
| 画像生成スロットル flight② | ChatHub URL `variants` | `feature.EnableImageGenSystemCapacityThrottled` | システム容量由来の一時的スロットル（ピーク時縮退） |
| 生成進捗フレーム | `contentGenerationProgressList` | `pollUrl` ＋空 `ImageReferenceUrls` → 後続フレームで埋まる | ポーリング中継続配信（失敗形態サンプルは未採取・要追加取得） |
| Designer アカウント拒否 | `har5#22` RemoteUls | `X-ErrorCode: ErrorDisallowedAADUser` (`Account.ashx` 403) | AAD アカウントに対する Designer ストレージ／生成入口の無効化――**`har5`「制限」の実体であり 429 ではない** |
| `document.ashx` 資格情報失効 | `har5#12`〜`#23` | `fileToken` 付きで連続 401、Cookie 経路は 200 | `TokenPrefix` は短命。完成画像のダウンロードにはレスポンスで**新規発行された `fileToken`** が必須 |

> 結論：`har5` シナリオに HTTP 429 / `Retry-After` サンプルは存在しない。真の「制限」は 2 系統に分かれる：**(a) チャット内画像生成** は `throttling` ＋ 2 つの `ImageGen*Throttled` flight で制御（ソフト制限、WS フレームで通知）、**(b) Designer 単独エディタ** は AAD に対して一律 403（ハード拒否）。2API から Designer 単独生成を行う場合は個人 MSA アカウントのみが有効経路となる。

### 6.3 画像理解／後処理パイプライン（同一ファイルドメイン）

```
アップロード画像 → document.ashx (DocumentCache) へ格納
  ├─ designai.ashx GetOCR        （文字抽出、Polygon 座標付き）
  ├─ sam.ashx Action=SAM         （256×64×64 fp32 特徴マップ ＋ 物体検出枠 ODTopK=100）
  └─ mediaprocessor.ashx ImageSuperResolution ScalingFactor=2 → 新画像を /SAM/ へ出力
       ↓
Export.ashx?forceUseDRS=true （protobuf octet-stream、PNG レンダリング）
       ↓
Media.ashx?id={uuid}.png&dcHint=WestUS2 （最終配信 CDN）
```

---

<a id="7"></a>
## 7. `m365.cloud.microsoft` サーバー関数

### 7.1 `POST /chat` with `{"action":"GetPersonalizationUserFlags"}`（P1）

- `har1#122`、200。レスポンスは `store.personalizationFlags` にラップされ、構造は §1.3 の GET と同一。
- React Server Action 形式：同一 URL で `action` 名によって異なるバックエンド処理へ振り分けている。

### 7.2 `POST /_serverFn/{sha256}` — RSC Server Function チャネル（P1）

- `har2#70`、200。ボディは圧縮シリアライズ形式（t/i/p/k/v 符号化）。デコード後の主要ペイロード：
  - `action=RefreshNavPane`、`accountInfo={accountType:"AAD", upn, objectId, tenantId, physicalRing:"Dogfood", audience:"WorldWide"}`
  - レスポンスに含まれる項目：
    - `copilotPluginList: []`（プラグイン一覧）
    - `bizchatAsAgentGpt`: `{gptId:"bizchat-as-gpt-scenario", type:"DeclarativeCopilot", requiredClientFeatures:["FluxV3"], executionControls:{connectors/work/web/personalOneDrive/builtInPlugins/localDevice/dataverse}}` ――**組み込み BizChat Agent の完全機能宣言**
    - `modelSelectorMetadata`: `{defaultModelSelectionId:"Magic", availableModelSelectionOptions:[{id:"Magic",title:"自動"},{id:"Chat",title:"クイック応答"},{id:"Reasoning",title:"深い思考"},...]}` ――**モデル段階セレクタ**（GPT-5 reasoning スイッチ `Agt_bizchat_enableGpt5ForHelix` に対応）
- 価値：WebSocket なしでアカウントの agent / モデル / コネクタ設定スナップショットを取得可能（ハッシュパスは関数指紋のためバージョン依存）。

### 7.3 ページルート（P2）

`/chat`、`/chat/all`、`/chat/agentstore`、`/chat/blocked`（`har3#132`、レスポンス `{"store":{"pageName":"ChatBlocked"}}` ――凍結ページのステートマシン）、`/agents/new`、`/library`、`/library/visuals/all`、`/search`。`/chat/blocked` の存在は独立した凍結ランディングページがあることを示し、アカウント健全性チェックのシグナルの一つになり得る。

---

<a id="8"></a>
## 8. 認証体系の復元

### 8.1 JWT `access_token`（ChatHub クエリ付与、`har1#364`）

```json
{"aud":"https://substrate.office.com/sydney",
 "iss":"https://sts.windows.net/<TENANT_ID>/",
 "appid":"c0ab8ce9-e9a0-42e7-b064-33d422df41f1",       // M365 Copilot Web client id
 "idtyp":"user","scp":"CopilotPlatformContent.Process.All CopilotPlatformDataLossPreventionPolicy.Evaluate
   CopilotPlatformFiles.Read CopilotPlatformFiles.ReadWrite CopilotPlatformFiles.ReadWriteAll
   CopilotPlatformFileStorageContainer.Selected CopilotPlatformLicenseAssignment.Read.All
   CopilotPlatformMail.Read CopilotPlatformMail.Read.Shared CopilotPlatformMail.ReadWrite.Shared
   CopilotPlatformPresence.Read CopilotPlatformPresence.Read.All CopilotPlatformProtectionScopes.Compute.All
   CopilotPlatformSites.Read.All CopilotPlatformTeams.ReadWrite.All CopilotPlatformUser.Read
   M365Chat.Read sydney.readwrite",
 "secaud":{"aud":"00000003-0000-c000-0000-000000000000","scp":"Channel.Create Chat.ReadWrite ... Mail.Read ..."},
 "signin_state":["kmsi"],"xms_act_fct":"5 3","xms_sub_fct":"3 10"}
```
要点：
- 二重 `aud`：外層は sydney（Copilot バックエンド）、`secaud` は Graph `00000003-0000-c000...`
- `sydney.readwrite` scope がチャット主経路の通行証
- 有効期限 `exp-iat ≒ 4694s`（約 78 分）。`tokenExpirationTime` は AugLoop ハンドシェイクフレームにも出現（`1787499783`、TTL 3,875 秒）

### 8.2 `fileToken`（Designer ドメイン独自トークン）

`base64({"TokenPrefix":<uuid|AAD-uuid>, "UserObjectId":<oid>, "ClientName":"CopilotSydney"|"CWC"})`
- `ClientName=CopilotSydney`：チャット画像生成経路での発行
- `ClientName=CWC`：Designer エディタでの発行
- 短命でありセッションをまたぐと 401（§5.6 実証）

### 8.3 `x-anchormailbox` ルーティングヘッダー

`Oid:{oid}@{tid}` ――`substrate` 系全 API（`search`/`puds`/`m365Copilot`）で必須。バックエンドのメールボックスルーティングに使われ、欠落すると 401 やルーティング異常を引き起こし得る。

---

<a id="9"></a>
## 9. 価値分類総覧

### P0（2API のコア機能・アカウント能力を直接左右）

| # | エンドポイント／シグナル | 価値ポイント | HAR 参照 |
|---|---|---|---|
| 1 | ChatHub WebSocket 全プロトコル | チャット主経路：SignalR ハンドシェイク/invoke/update/type2/throttling/writeAtCursor/patches | `har1#364`, `har4#246` |
| 2 | `throttling` フィールド | `maxNum=600` 会話上限のリアルタイムカウンタ → クォータ照会 | `har1#364` msg |
| 3 | `CustomInstructions` CRUD | メモリ／ペルソナ管理 3 点セット（GET/POST/DELETE）、system prompt 直通 | `har6#23`〜`#35` |
| 4 | `PersonalizationUserFlags` GET/POST | `isMemoryEnabled` 等 5 スイッチの読み書き → メモリ管理 API | `har6#8`〜`#22` |
| 5 | `EventListener list_connectors` | テナントの MCP / Federated Connector 全列挙＋OAuth vault 参照 | `har1#240` |
| 6 | `copilotuploads` 403 指紋 | `provisioningNotAllowed`/`notAllowed` 2 エラーコード → ゼロコスト事前検査 | `har1#238`, `har3#194` |
| 7 | `licenseDetails` | SKU/`servicePlans` 全量 → Copilot 権限判定 | `har3#216` |
| 8 | ChatHub URL `variants` | 100+ の flight スイッチ（GPT5-Helix / ImageGen スロットル×2 / Paid ファイル対応 / DesignerEditor） | `har1#364` |
| 9 | `licenseType=Starter` クエリパラメータ | ライセンス等級の平文通知フィールド | `har1#364` |
| 10 | `ErrorDisallowedAADUser` | Designer のアカウント種別ハード拒否指紋 → MSA/AAD 振り分け事前チェック | `har5#22` |
| 11 | 画像生成 `pollUrl`/`FileToken` 3 層資格情報 | 画像生成非同期ポーリングの資格情報構造と発行元識別 | `har4#163/#246` |
| 12 | `document.ashx` 二重認証 | 完成画像ダウンロード経路（`DallEGeneratedImages`/`SAM`/`DocumentCache` 3 ディレクトリ） | `har5#8/#12`, `har4#489` |

### P1（拡張機能・データ面強化）

| # | エンドポイント／シグナル | 価値ポイント | HAR 参照 |
|---|---|---|---|
| 13 | `suggestions EntityRequests` | Prompt 履歴 / People / File / Event の 4-in-1 サジェスト検索（Exchange Provenance） | `har1#363` |
| 14 | `puds settings/copilot` PATCH | `isWebSearchInWebEnabled` Web 検索スイッチ（セッション粒度制御） | `har6#14/#17` |
| 15 | `sensitivityLabels` | コンプライアンスラベル対応検出 | `har1#235` |
| 16 | `_serverFn` スナップショット | `bizchatAsAgentGpt` 能力宣言 ＋ Magic/Chat/Reasoning モデル段階 | `har2#70` |
| 17 | `userconfig ContentSources` | 検索可能コンテンツソース列挙 | `har1#236` |
| 18 | `mediaprocessor ImageSuperResolution` | 無料 2 倍超解像（未観測の 4 アクションスロット含む） | `har5#3` |
| 19 | `Export.ashx forceUseDRS` | クラウドレンダリング PNG エクスポート | `har5#52` |
| 20 | `sam.ashx` SAM embedding | 画像特徴抽出（numpy fp32 shape `(1,256,64,64)`） | `har5#15` |
| 21 | `designai.ashx GetOCR` | 座標付き OCR | `har5#13` |
| 22 | `Media.ashx` ダウンロード | エクスポート完成画像 CDN 経路（`dcHint` ルーティング） | `har5#61` |
| 23 | `POST /chat` action ディスパッチ | `GetPersonalizationUserFlags` 等の server action | `har1#122` |

### P2（補助・テレメトリ・低頻度）

| # | エンドポイント | 説明 | HAR |
|---|---|---|---|
| 24 | `CreateKit.ashx` | Kit テンプレート一覧（サンプルは空） | `har4#446` |
| 25 | `RemoteUls.ashx` | ログサイドチャネル情報源（上流エラーコード露出点） | `har4#289`, `har5#22` |
| 26 | `TraceRequest.ashx` | シナリオテレメトリ（`aiActions` カウント） | `har5#49` |
| 27 | `RealTimeChannel.ashx` WS | Designer 共同編集チャネル | `har4#477` |
| 28 | `me/photos 96x96` | アバター 404/200 | `har1#233` |
| 29 | `/chat/blocked` | 凍結ページ状態 | `har3#132` |
| 30 | `dogfood.augloop` WS | AugLoop セッションプロトコル トークン配布（3,875s TTL） | `har5#113` |

---

<a id="10"></a>
## 10. M365-Copilot2API 向け実装提案

1. **チャット中核**：§1.1 に従って SignalR over WSS を再現し、ハンドシェイク後は `{"type":6}` ping でハートビート維持。`throttling.numUserMessagesInConversation`/`maxNumUserMessagesInConversation` を OpenAI 形式の usage/quota フィールドへマッピングして下流へ返す。
2. **メモリ管理の API 化**：`CustomInstructions` ＋ `PersonalizationUserFlags` ＋ `puds copilot` の 3 点セットを `/v1/memory`、`/v1/preferences` REST API としてラップする。`instruction` は system prompt に直通するため API キー別ペルソナ注入にも応用可能。
3. **アカウントプールの 5 段階格付け**：ログイン後に `copilotuploads`(403 コード) → `licenseDetails`(SKU) → `ProfileInfo` → ChatHub URL `licenseType` → 初回メッセージ `throttling.maxNum` の 5 ステップでアカウントにラベル付け（Starter / Paid / AAD 制限 / OneDrive 未開通）。
4. **画像生成**：短期的には ChatHub `GenerateGraphicArt`（`pollUrl` ポーリング → `document.ashx` ダウンロード、`fileToken` の短命性に注意）を採用。Designer 単独経路（`designai`/`sam`/`mediaprocessor`/`Export`）は個人 MSA のみ有効（AAD は `ErrorDisallowedAADUser` で拒否）。
5. **追加採取対象**：`m365Copilot/UploadFile`、Conversation Share API、`MemoryUpdate` プラグインコールバック、ImageGen スロットル発火時の WS エラーフレームサンプル、`puds` GET 読み取り方向、`dataservice.o365filtering`（本バッチ未出現）。

---

## 実装チェックリスト

> 本レポートの実装提案まとめ。詳細は §10 および各節の P0/P1/P2 分類を参照。

- [ ] §1.1 に沿って SignalR over WSS チャット主経路を再現し、`throttling` カウンタを OpenAI 形式の usage/quota フィールドへマッピング
- [ ] `CustomInstructions` ＋ `PersonalizationUserFlags` ＋ `puds` の 3 点セットを `/v1/memory`、`/v1/preferences` REST API としてラップ（API キー別ペルソナ注入可）
- [ ] アカウントプールの 5 段階プローブ：`copilotuploads`(403 コード) → `licenseDetails`(SKU) → `ProfileInfo` → ChatHub `licenseType` → 初回ターン `throttling.maxNum`
- [ ] 画像生成は短期的に ChatHub `GenerateGraphicArt`（`pollUrl` ポーリング → `document.ashx` 取得、`fileToken` 短命性に注意）を使用
- [ ] Designer 単独画像生成経路は個人 MSA 限定（AAD は `ErrorDisallowedAADUser` でハード拒否）
- [ ] 追加採取目標：`m365Copilot/UploadFile`、Conversation Share API、`MemoryUpdate` コールバック、ImageGen スロットル WS エラーフレーム、`puds` GET 方向、`dataservice.o365filtering`
