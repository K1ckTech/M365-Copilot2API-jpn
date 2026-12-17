# HAR リバースエンジニアリングレポート 01：ChatHub WebSocket プロトコルと `chatPayload` のフィールドレベル復元

> **本ドキュメントが答える問い**：ブラウザは ChatHub WebSocket 接続と chat ペイロードを具体的にどう組み立てているか――アップグレード URL の各クエリパラメータの出所、SignalR フレームの送信順序、`chatPayload` 各フィールドのブラウザ実測値、および Go 実装（`internal/chathub/client.go`）とブラウザ挙動の逐一差分・改修提案。
>
> 調査対象：`wss://substrate.office.com/m365Copilot/Chathub/{oid}@{tid}` アップグレードリクエスト、SignalR フレームシーケンス、`chatPayload`（`type:4` `target:chat`）フィールド構成、および `m365.cloud.microsoft` フロントエンド JS チャンク内の `BuildWSURL` / Sydney クライアント構築コード。
>
> 照合コード：`internal/chathub/client.go`（`BuildWSURLWithOptions` / `chatPayload`）
>
> データソース：
> | ファイル | サイズ | entries | ChatHub WS アップグレード | `_webSocketMessages` |
> |---|---|---|---|---|
> | `har1.har` | 79 MB | 1105 | 6 (`#364,#590,#650,#789,#873,#976`) | 373 フレーム |
> | `har2.har` | 14 MB | 172 | 0 | 0 |
> | `har3.har` | 24 MB | 230 | 0 | 0 |
> | `har4.har` | 69 MB | 560 | 7 (`#4,#163,#194,#201,#211,#246,#546`) | 530 フレーム |
> | `har5.har` | 37 MB | 127 | 0 | 0 |
> | `har6.har` | 1.1 MB | 36 | 0 | 0 |
>
> 重要な点：`har1`/`har4` の HAR には **`_webSocketMessages`（計 903 フレーム）が含まれている**ため、本ドキュメントのペイロード結論はすべて推測ではなく**ブラウザが実際に送信したバイト列**に基づいている。JS に関する結論も HAR に埋め込まれた `response.content.text`（1,023 件の JS エントリ、約 87 MB）から抽出している。

---

## 目次

1. [WS アップグレードリクエストのクエリパラメータ全表](#1-ws-アップグレードリクエストのクエリパラメータ全表)
2. [JS ソース復元：ブラウザ側 `BuildWSURL`](#2-js-ソース復元ブラウザ側-buildwsurl)
3. [`variants` の厳密な diff（HAR vs Go）](#3-variants-の厳密な-diffhar-vs-go)
4. [SignalR フレームシーケンスプロトコル（`AttachToSession` と二重 `Metrics` を含む）](#4-signalr-フレームシーケンスプロトコル)
5. [`chatPayload` フィールドレベル比較（`argument` 層／`message` 層）](#5-chatpayload-フィールドレベル比較)
6. [`tone` / `streamingMode` / `optionsSets` の列挙と仕組み](#6-tone--streamingmode--optionssets)
7. [`CreateConversation` と `conversationId` の由来](#7-createconversation-と-conversationid-の由来)
8. [`UploadFile` アップロードプロトコル補足](#8-uploadfile-アップロードプロトコル補足)
9. [Go 改修提案まとめ（擬似コード／diff レベル）](#9-go-改修提案まとめ)
10. [付録：証拠インデックス](#10-付録証拠インデックス)

---

## 1. WS アップグレードリクエストのクエリパラメータ全表

サンプル：13 件のアップグレードリクエストすべてが `101 Switching Protocols`。
URL 形式：`wss://substrate.office.com/m365Copilot/Chathub/{oid}@{tid}?{query}`
（`har1` の 6 回は `<USER_A_OID>@<TENANT_ID>`、`har4` の 7 回は `<USER_B_OID>@<TENANT_ID>`）

### 1.1 パラメータ出現統計

| パラメータ | 出現数 / 13 | 例 | Go `BuildWSURL` 有無 | 差分説明 |
|---|---|---|---|---|
| `chatsessionid` | 13 | `<REQ_ID_RECONNECT>` | ✅ `= requestID` | 一致。ただし §2 参照：reconnect モード時のみ付与 |
| `clientrequestid` | 13 | 同上 | ✅ `= requestID` | 一致（小文字形式） |
| `XRoutingParameterSessionKey` | 13 | 同上 | ✅ `= requestID` | 一致。3 値は常に同一 |
| `X-SessionId` | 13 | `<SESSION_ID_B>` | ✅ `= sessionID` | **ページ単位のセッション ID**。全 13 接続で再利用（`har1` 内は常に `<SESSION_ID_A>`）。Go は毎回 Chat でランダム生成 |
| `ConversationId` | 13 | `<CONVERSATION_ID_B>` | ✅ | マルチターンで同一 ID を再利用（`har4` 7 接続共有）。Go は単一ターンで差し替え |
| `access_token` | 13 | `<REDACTED_TOKEN>` len≒3471 | ✅ | 一致。トークンはクエリのみ、`Authorization` ヘッダーなし |
| `source` | 13 | `"officeweb"`（引用符付き） | ✅ | 一致。引用符をそのまま送信 |
| `product` | 13 | `Office` | ✅ | 一致 |
| `agentHost` | 13 | `Bizchat.FullScreen` | ✅ | 一致 |
| `licenseType` | 13 | `Starter` | ✅ | 一致（デフォルト `Starter`） |
| `agent` | 13 | `web` | ✅ | 一致 |
| `scenario` | 13 | `OfficeWebIncludedCopilot` | ✅ | 一致（デフォルト `OfficeWebIncludedCopilot`） |
| `isEdu` | 13 | `false` | ✅ | 一致 |
| `disableMemory` | 7（`har4` 全 7 回のみ） | `1` | ✅ 条件付き | **JS 上の意味は `isInPrivateChat`（プライベートチャット）** であり汎用の「メモリオフ」スイッチではない、§2 参照 |
| `variants` | 13 | 2,163 文字 CSV | ✅ ただし内容が古い | §3 diff 参照：HAR +16 / −4 |

### 1.2 アップグレードリクエストヘッダーの要点

- `Origin: https://m365.cloud.microsoft`（末尾スラッシュなし）— Go `NewClient()` と一致 ✓（`client.go:303`）
- UA：キャプチャは Chrome 系 `Mozilla/5.0 … AppleWebKit/537.36 (KHTML, like Gecko) Chrome/…`。**Go は Firefox/148 UA をハードコード**（`client.go:304`）。サーバーは WS ハンドシェイク成否に UA を使っていないが、HTTP API 側の UA と不一致だと指紋矛盾になる（全経路での統一を推奨）。
- `Sec-WebSocket-Protocol`・`Authorization` ヘッダーなし。

### 1.3 未観測だが JS がサポートするパラメータ（Go はすべて未実装）

`BuildWSURL` JS ソース（`har1#17` pos≒8018–8700、§2 参照）より：

| パラメータ | 発動条件 | 説明 |
|---|---|---|
| `ClientRequestId=<id>` | デフォルト形態（非 reconnect） | 大文字開始の **`ClientRequestId`** である点に注意。reconnect 時のみ小文字 `clientrequestid` に変わり `chatsessionid` を併送 |
| `hostClientSessionContext=<ctx>` | ホストが `T` を提供 | ホストコンテキストの透過渡し |
| `developerMode=Basic` | developer フラグ `h` が有効 | デバッグチャネル |
| `trafficType=<t>` | `g` が存在 | JS に `'test'` 値あり：`trafficType: R.enableSydneyTrafficTypeProp&&(0,o.C)()||(0,r.q)()?'test':void 0`（`har1#97` pos≒157800） |
| `gptId=<enc>` | `E`（選択中 agent / gpt） | URL エンコードして付与 |
| `X-TargetPartition=<p>` | `fluxV4TargetPartition` `O` | パーティションルーティング |

---

## 2. JS ソース復元：ブラウザ側 `BuildWSURL`

証拠：`har1#17`（JS チャンク、pos≒8018 以降）。難読化解除後の完全ロジック：

```js
// 入力分割代入: ring:n, urlOverride:o, objectId:s, tenantId:c, clientRequestId:l,
//   trafficType:g, puid:b, sessionId:_, isInPrivateChat:v,
//   isSydneyReconnectEnabled:x, isSydneyReconnectRoutingQueryParamEnabled:S,
//   enableFluxV4StreamHub:C, enableFluxV4SkipConversationId:w,
//   hostClientSessionContext:T, gptId:E, fluxV4FrontierEndpoint:D,
//   fluxV4TargetPartition:O, fluxV4UseSvcStreamHub:k

let j = base;                       // ring テーブルまたは override
if (D) j = D;                       // fluxV4FrontierEndpoint:
//   j = 'https://substrate.office.com/m365copilotfrontier/streamhub'
else if (k) j = n==='frontier'
//   ? 'https://substrate.office.com/m365copilotfrontier/streamhub'
//   : j.replace(/\/chathub$/i, '/StreamHub');      // ★ chathub→StreamHub 置換

j += '/' + (s || b || '') + '@' + (c ?? '') + '?';    // path: objectId または puid フォールバック

if (l) {
  let e = 'ClientRequestId';                        // デフォルトパラメータ名（パスカルケース）
  if (x || C) {                                     // reconnect または FluxV4StreamHub
    j += `chatsessionid=${l}&`;
    e = 'clientrequestid';
    if (S || C) j += `XRoutingParameterSessionKey=${l}&`;
  }
  j += `${e}=${l}&`;
}
if (T) j += `hostClientSessionContext=${T}&`;
if (_) j += `X-SessionId=${_}&`;
if (h) j += 'developerMode=Basic&';                 // developer フラグ
if (g) j += `trafficType=${g}&`;
if (!(w && P) && f) j += `ConversationId=${f}&`;    // w&&P=StreamHub+skip フラグ時は省略
if (v) j += 'disableMemory=1&';                     // ★ v = isInPrivateChat
if (E) j += `gptId=${encodeURIComponent(E)}&`;
if (O) j += `X-TargetPartition=${O}&`;
```

直接的結論：

- **[F1] `disableMemory=1` の真の意味は「プライベートチャット」**（変数名 `isInPrivateChat`）。Go の `DisableMemory` フィールドと意味論的には互換だが、プロダクト上の「メモリパーソナライズ無効」とはサーバー側の課金／ログ方針が異なる可能性がある。
- **[F2] 3 点セット `chatsessionid`/`clientrequestid`/`XRoutingParameterSessionKey` はリコネクトモードの特徴**。13/13 すべてに含まれており、対象テナントの flight で `enableSydneyReconnect=true` かつ `enableSydneyReconnectRoutingQueryParam=true` が有効。Go も常に 3 点セットを送信しており一致 ✓。なお「通常の初回接続」形態を模倣するなら大文字 `ClientRequestId=` のみ送る形になるが、サーバーが区別している証拠は現状ない。
- **[F3] `StreamHub` 変種エンドポイントが存在**：`/m365Copilot/Chathub` → `/m365Copilot/StreamHub`（正規表現 `/\/chathub$/i` 置換）、さらに frontier 専用の `https://substrate.office.com/m365copilotfrontier/streamhub` がある。FluxV4 新ストリーミングアーキテクチャの入口であり、Go は現在 `wsBase = ".../Chathub"`（`client.go:165`）に固定しているため将来の FluxV4 全面展開に備え切替可能にすべき。
- **[F4] パスの `oid` は `puid` でフォールバック可能**：`(s || b || '')`。Go は OID のみ使用しているが、OID 欠損アカウントでは puid を使える。

関連傍証（リコネクト機構のフラグ群、`har1#4` pos≒1078259 / `har1#89` pos≒42398）：

```js
{ enableSydneyReconnect:P, disableTrouterStreaming:F,
  enableSydneyReconnectRoutingQueryParam:I, enableReconnectReplay:L,
  enablePreCalForSydney:R, enableSydneyReconnectBackOff:…,
  enableReconnectWarmupRaceFix:…, enableReconnectDisposalGuard:… }
```

---

## 3. `variants` の厳密な diff（HAR vs Go）

HAR 実測の `variants`（13 件のアップグレード、len=2,163、63 項目） vs Go `variants` 定数（`client.go:173`、len=1,705、51 項目）：

**HAR にあり Go にないもの（16 項目、すべて追加推奨）：**

```
feature.EnableCodeInterpreterConversion
agt_module_attr_enableReferencesForCodeInterpreter
agt_module_enableCodeInterpreterHallucinatedUrlFilter
SingletonEnvOn
cdxenablefccinmainline
EnableComposeWidget
feature.EnableContentApiandDocTypeHtmlInRichAnswers
cdxgrounding_api_v2_rich_web_answers_reference_bottom_force
cdxenablerenderforisocomp
feature.EnableSkipRehydrationForSpeCIdImages
feature.EnablePersonalization
rich_responses                                  ← 注意：optionsSets にも同時に出現
feature.EnableBase64DataInMessageAnnotations
feature.EnableSkipEmittingMessageOnFlush
feature.EnableRemoveEmptySourceAttributions
agt_researcheragent_enableMemoryRead            ← '-' プレフィックス付き（後述）
```

**Go にあり HAR にないもの（4 項目、廃止の疑いがあるため削除または経過観察）：**

```
feature.turnOnWorkTabRecommendation
turnOffWorkTabUpsellFromClient
feature.EnableCuaTakeControlApi
feature.EnableConversationShareApisForMsa
```

**負号プレフィックス構文**：13 件のアップグレードでは実際には 2 種類の `variants` 文字列が出現し、唯一の差は researcher 関連項目群の反転だった。そのうち 1 項目が `-agt_researcheragent_enableMemoryRead` となっており、**`-` プレフィックスが当該 flight の明示的無効化**を表す。もう一方のパターンには `feature.EnableResearchSteering` / `feature.EnableResearcherTodoListObserver` / `feature.EnableResearcherTodoObserverSlim` / `feature.EnableResearcherTodoSummarizerPacing` が追加されていた（同一セッションの前後接続間で ECS ホットアップデートされた）。Go の静的定数文字列では負スイッチやホットアップデートを表現できない。

> 証拠：`ws_upgrades.json` `param_examples.variants`。2 パターンは `har1#364` 等 12 件と残り 1 件から取得（A/B グループの diff は解析スクリプト出力参照）。

---

## 4. SignalR フレームシーケンスプロトコル

1 回の完全な対話接続（`har4#4`、計 45 フレーム）の実測シーケンス：

```
S→ {"protocol":"json","version":1}\x1e          (f0)
R← {}\x1e                                        (f1, ハンドシェイク ACK)
S→ {"type":6}\x1e                                (f2, サーバー ping 応答／初回 ping)
S→ <chat type:4>\x1e<Metrics type:1>\x1e         (f3, ★ 2 フレームを結合して 1 回で送信！)
R← {"type":1,"target":"update",...} × N          (ストリーミング応答)
S→ {"type":6}\x1e                                (必要に応じたハートビート)
S→ <第 2 Metrics type:1>\x1e                     (f44, 応答完了後に追送)
```

### 4.1 [F5] `chat` ＋ `Metrics` 結合フレーム

ブラウザは chat ペイロードと第 1 Metrics フレームを `\x1e` で連結し**単一の write で送信**している（`har4#4` f3 ＝ chat JSON ＋ `\x1e` ＋ Metrics JSON ＋ `\x1e`）。Go 側も `client.go:1455-1457` で `return string(b1)+rs+string(b2)+rs` として 1 回の `wsWrite` で送信しており **一致 ✓**。

### 4.2 [F6] 第 1 `Metrics` フレームの実測内容（Go は `RequestSent` 欠落かつ空文字）

```json
{"arguments":[{"Timestamps":{
  "ConnectionStart":"2026-08-23T14:25:26.822Z",
  "UserInputStart":"2026-08-23T14:25:27.022Z",
  "ConnectionEstablished":"2026-08-23T14:25:29.071Z",
  "UserInputSubmit":"2026-08-23T14:25:36.673Z",
  "RequestSent":"2026-08-23T14:25:37.590Z"     ← Go にはこのキーがない
}}],"target":"Metrics","type":1}
```

Go（`client.go:1441-1454`）が送信する `Timestamps` は 4 キーのみで値がすべて空文字列 `""`。ブラウザは実測 ISO タイムスタンプを送信し、`RequestSent` キーも多い。空文字 vs 実タイムスタンプは明白な非人間指紋となる。

### 4.3 [F7] 第 2 `Metrics` フレーム（Go は完全未実装）

応答完了後、ブラウザは以下のテレメトリフレームを追送する（`har4#4` f44、`har4#546` f6）：

```json
{"arguments":[{
  "Timestamps":{
    "RequestSent":"2026-08-23T14:25:37.590Z",
    "FirstServiceResponseReceived":"2026-08-23T14:25:38.041Z",
    "FirstServiceResponseRendered":"2026-08-23T14:25:38.047Z",
    "FirstTokenReceived":"2026-08-23T14:25:38.794Z",
    "LastTokenReceived":"2026-08-23T14:25:41.206Z",
    "FirstTokenRendered":"2026-08-23T14:25:38.797Z",
    "SuggestionsRendered":"2026-08-23T14:25:41.210Z",
    "SuggestionsReceived":"2026-08-23T14:25:41.585Z"},
  "ReceivedTokenMetrics":{
    "TokenCount":12,"CharCount":57,
    "TimeBetweenTokens":{"Mean":113.8,"Median":5,"Sd":184.7,
                         "Variance":34105.3,"Max":498.7,"Min":1},
    "AverageChunkSize":4.75,"BurstRate":0.727,"StallRate":0}
}],"target":"Metrics","type":1}
```

JS 側フラグ名：`enableReceivedTokenMetricsInSydneyMetrics`（`har1#97` pos≒157800）。トークン到達間隔統計を運ぶサーバー品質分析用の入力であり、欠落しても致命的ではないが「セッション完全性プロファイル」の観点で観測可能な欠損となる。Go には既に全タイムスタンプがあるため追送コストは極めて低い。

### 4.4 [F8] `AttachToSession` 再接続フレーム（Go 未実装）

`har4#546` は切断後の再接続（ページリロード後に同一セッションを継続）：

```json
{"arguments":["<REQ_ID_RECONNECT>"],
 "invocationId":"0","target":"AttachToSession","type":4}
```

- 引数は元の接続の `chatsessionid`。
- WS URL 自体は通常のアップグレードと完全同一（3 点セッションパラメータと `disableMemory` も同様に付与）。
- 以降は `target:chat` を送らず、サーバーからの `update` ストリーム再生／継続を待機する。
- 完了後は通常通り第 2 `Metrics` フレームを送信。

Go には `FeatureFlags.SydneyReconnect` スイッチ（`client.go:213`）が定義されているが未使用である。`AttachToSession` を実装すればプロセス再起動や瞬断後に生成中レスポンスを引き継げる。

### 4.5 ハートビート

サーバー ping `{"type":6}\x1e` → クライアントが即座に `{"type":6}\x1e` を返送。Go と一致 ✓（`client.go:716-718`）。

---

## 5. `chatPayload` フィールドレベル比較

基準サンプル：`chatpayload_har4.har_4_3.json`（完全ダンプ。全 12 件の chat ペイロードは構造が完全一致しており、差異は `text`/`tone`/`sessionId` のみ。`har4#246` のみ長文のためサイズ大）。

### 5.1 `argument` 層（`arguments[0]`）

| フィールド | ブラウザ値 (`har4#4`) | Go `chatPayload` | 判定 |
|---|---|---|---|
| `source` | `"officeweb"` | 同 | ✓ |
| `clientCorrelationId` | `<REQ_ID_1>`（=`chatsessionid`=`requestId`=`traceId`、**4 値一体**） | 毎回 `uuid.NewString()`（`client.go:1389`） | ✗ F9 参照 |
| `sessionId` | `<SESSION_ID_B>`（=`X-SessionId`、ハイフンあり） | `req.SessionID` | ✓（生成方針は F10 参照） |
| `optionsSets` | 33 項目（§6.3 参照） | 31＋フラグ項目 | 内容は概ね一致、順序が異なる |
| `streamingMode` | `"ConciseWithPadding"` | 同じくハードコード | ✓（任意で `ConciseV2`、§6.2） |
| `options` | `{}` | `{}` | ✓ |
| **`extraExtensionParameters`** | `{}`（skills 利用時に `enabled-skills` を注入、後述） | **欠落** | ✗ F11 |
| `allowedMessageTypes` | 30 項目 | 30 項目完全一致 | ✓ |
| `sliceIds` | `[]` | `[]` | ✓ |
| `threadLevelGptId` | `{}` | `{}` | ✓ |
| `traceId` | `<REQ_ID_1>`（=`requestId` と同値） | 独立 `uuid.NewString()`（`client.go:1408`） | ✗ F9 |
| `isStartOfSession` | **`false`**（新規会話の 1 発目も含め 12/12 すべて `false`） | `firstTurn`（新規時 `true`、`client.go:1409`） | ✗ F12 |
| `clientInfo` | 9 キー | 9 キー完全一致 | ✓ |
| `message` | §5.2 参照 | §5.2 参照 | 一部差異 |
| `plugins` | デフォルト必須 `[{"Id":"BingWebSearch","Source":"BuiltIn"}]` | ツールなし時 `[]`（`tools.go:10-33`） | ✗ F13 |
| **`isSbsSupported`** | `true` | **欠落** | ✗ F11 |
| `tone` | `"Magic"` 等 | `req.Tone` デフォルト `"magic"` | ⚠ 大文字小文字：ブラウザは `Magic`、Go デフォルトは `magic`（`client.go:164`） |
| **`renderReferencesBehindEOS`** | `true` | **欠落** | ✗ F11 |
| **`disconnectBehavior`** | `"continue"` | **欠落** | ✗ F11 |
| `conversationId` | **存在しない** | 送信している（`client.go:1407`） | ✗ 冗長 F14 |
| `productThreadType` | **存在しない** | `"Office"` を送信（`client.go:1410`） | ✗ 冗長 F14 |
| `toolChoice` | **存在しない**（ツールありでも未観測） | 常に送信（null の場合あり、`client.go:1428`） | ✗ 冗長 F14 |
| `previousMessages` / `conversationSignature` | サンプル未出現（マルチターンはサーバー状態依存） | 条件付き送信 | 中立（維持） |

### 5.2 `message` 層

| フィールド | ブラウザ値 | Go | 判定 |
|---|---|---|---|
| `author`/`inputMethod`/`text`/`entityAnnotationTypes`/`requestId`/`locationInfo`/`locale`/`messageType`/`experienceType`/`adaptiveCards`/`clientPreferences`/`connectedFederatedConnections` | 完全一致 | 同 | ✓ |
| **`clientInfo`（ネストコピー）** | `message` 内にも `argument` 層と同じ `clientInfo` を埋め込み（dump L117-128） | **欠落** | ✗ F15 |
| `market` | **存在しない** | 常に送信（`client.go:1275`） | ✗ 冗長 F14 |
| `requestId` | `chatsessionid` と同値 | `requestID`（=`chatsessionid` ✓） | ✓ 由来一致 |
| `locale` | `"zh-cn"`（小文字） | デフォルト `en-us` | ⚠ 設定可能なら十分 |
| `locationInfo` | `{"timeZoneOffset":8,"timeZone":"Asia/Shanghai"}` | デフォルト UTC/0 | ⚠ 呼び出し元準拠を推奨 |
| `text` 末尾 | 長文サンプルに `<br aria-hidden="true">` が混入（リッチテキストエディタ由来、`har4#246`） | なし | 無視（模倣不要） |

### 5.3 [F9] ID 体系：ブラウザは「4 値一体」、Go は「1 値＋3 ランダム」

ブラウザ（`har4` 全 7 接続）：

```
chatsessionid = clientrequestid = XRoutingParameterSessionKey
              = message.requestId = arguments.traceId = arguments.clientCorrelationId
              = <同一 UUID>              （X-SessionId / sessionId / clientInfo.clientSessionId は別のページ単位定数）
```

すなわち、メッセージごとに新 UUID 1 つ（リクエスト単位）、ページライフサイクルで固定 UUID 1 つ（セッション単位）を生成しており、`traceId`/`clientCorrelationId` は独立乱数ではなくリクエスト UUID を再利用している。

Go の現状：`requestID` を `chatsessionid`/`clientrequestid`/`XRouting`/`message.requestId` に共用しているのは正しい（✓）が、`traceId` と `clientCorrelationId` を個別に `uuid.NewString()` しており不要な乱数源を 2 つ増やしている（✗）。

傍証（SSR 状態でも `clientCorrelationId` は永続フィールド）：`har1#0` pos≒636351 の `"clientCorrelationId":"<SESSION_ID_A_HEX>"` が同ページ全 WS の `chatsessionid` と一致しており、`har2#0` の別セッションでも 32 桁ハイフンなし hex が有効であることを確認。

### 5.4 [F12] `isStartOfSession` は常に `false`

12/12 件すべての chat ペイロードで `"isStartOfSession":false` だった（`har1#364` の `<CONVERSATION_ID_A1>` 初回、`har4#4` の `<CONVERSATION_ID_B>` 初回を含む）。§7（`conversationId` はクライアント生成で `CreateConversation` 未呼び出し）と合わせ、M365 Copilot ChatHub はセッション初期化にこのフラグを使っていないことが分かる。Go で初回ターンを `true` にしているのは旧 Bing Chat 時代の慣習であり根拠のない冗長シグナル。

### 5.5 [F11] `extraExtensionParameters` の注入構文

デフォルト `{}`。agent skills 有効時（`har1#22` pos≒251600）：

```js
extraExtensionParameters: b ? {...y, "enabled-skills":
    {enabledSkillIds: l, ...(c.length>0?{expSkillIds:c}:{})}} : y
// ほかに除外された "prefetch-agent-skills" キーが存在
```

連動する `variants`：skills 有効時は `feature.EnableForceSbsShown, feature.EnableSkillExperiment` を追加（`har1#22` pos≒251600 `Xe` 配列）。Go で agent/skills に対応する場合の正確な構造となる。

### 5.6 [F13] `plugins` のデフォルト値

ブラウザはサードパーティツールなしでも常に `[{"Id":"BingWebSearch","Source":"BuiltIn"}]` を送信する（12/12 サンプル。SSR 履歴にも同様に保存、`har1#0` pos≒571460）。Go はツールなし時に `[]` を送っており、空配列だとサーバーが「検索ツールなし」分岐に入り Web 検索能力や応答形態に影響する恐れがある。

---

## 6. `tone` / `streamingMode` / `optionsSets`

### 6.1 [F16] `tone` 完全列挙（モデル選択メニュー SSR ダンプ、`har1#0`）

```
Magic               自動          —— section 1（デフォルト、実測 10/12 サンプル）
Chat                クイック応答   —— section 1
Reasoning           深い思考      —— section 1
── OpenAI group ──
Gpt_5_6_Reasoning   GPT 5.6 Think deeper (shortTitle: GPT 5.6 Think)
Gpt_5_5_Chat        GPT 5.5 クイック応答 (shortTitle: GPT 5.5 高速)
```

実測ペイロード出現値：`Magic`（10 回）、`Gpt_5_6_Reasoning`（`har1#590`）、`Gpt_5_5_Chat`（`har1#789`）。会話履歴ストアにも `"tone":"Gpt_5_6_Reasoning"` が多数保存されている（`har1#0/#283` `conversationPageHistoryList`）。
**Go の `defaultTone="magic"`（小文字、`client.go:164`）** に対し、実測はすべて先頭大文字の `Magic`。サーバー側はおそらく大文字小文字を区別しないが、類似度最大化のため `Magic` へ変更すべき。

### 6.2 [F17] `streamingMode` は flight で決定

```js
streamingMode: Y.enableConciseV2 ? 'ConciseV2' : 'ConciseWithPadding'
// 列挙: Full | Concise | ConciseWithPadding | None   (har1#431 pos≒2288)
```
（`har1#89` pos≒36205、`har1#97` pos≒157845、`har3#163` pos≒36361 の 3 箇所で一致）
Go のハードコード `ConciseWithPadding` は今回キャプチャと一致 ✓。`ConciseV2` は段階展開中の新値であり、フォールバック候補になり得る。

### 6.3 [F18] `optionsSets` の組み立て機構と順序

JS：`optionsSets: [...ECS配布文字列.split(','), ...ローカル静的配列]`（`har1#4` pos≒524543）――サーバー flight 設定が先、クライアント静的リストが後。

ブラウザ最終配列（`har4#4` ダンプ L7-41、33 項目）と Go リストの差：
- 要素集合は一致（`MemoryV2=true` 時）。
- **順序が異なる**：ブラウザは `update_memory_plugin, add_custom_instructions` を `cwc_fileupload_odb` の直後・`cwc_flux_v3` の直前（22〜23 番目）に挿入しているが、Go は末尾に append している（`client.go:1361-1363`）。配列比較型の検知で順序差が見抜かれ得る。
- Go で `MemoryV2=false` の場合はブラウザより 2 項目少なくなる（キャプチャアカウントはメモリ有効）。

---

## 7. `CreateConversation` と `conversationId` の由来

- **6 件の HAR・複数回の新規会話作成において、`/m365Copilot/CreateConversation` の呼び出しはゼロ回**（全 method+url スキャンで空）。
- `BuildWSURL` JS の `enableSetConversationIdFromClient` スイッチ（`har1#89` pos≒40199）および WS URL クエリにクライアント生成の `ConversationId` を直接渡している事実から、**クライアントローカルの `crypto.randomUUID()` で `conversationId` を生成して直接 WS 接続するのが公式の主経路**であることが確認された。Go の `req.ConversationID == "" → uuid.NewString()`（`client.go:369-372`）はブラウザと一致 ✓。
- `CreateConversation` REST API 自体は存在する（JS `har1#144` pos≒20920）。将来「サーバー側でのスレッド命名／セッション移行」が必要になった際のボディ形式は以下の通り：

```js
body = { source: t, productThreadType: f(t), threadType: 'bizchat',
         gptIdentifier: y, threadCreationType: v,
         conversationTransferToken: S?p(S):void 0, audiences: C }
url  = <avalon endpoint> + '/m365Copilot/...' + '?variants=' + w   // POST
```

注目点：`productThreadType` はこの REST ボディにのみ出現し **`chatPayload` には登場しない**――Go が `chatPayload` へ `productThreadType` を入れているのが冗長であることの裏付け（F14）。

- マルチターン挙動：ブラウザは同一会話で `ConversationId` を再利用しつつメッセージごとに新規 WS を開く（接続再利用なし）。Go のコネクションプールによる再利用はサーバー側で許容されており（実動確認済み）、性能と擬似度の既知のトレードオフとして記録にとどめる。

---

## 8. `UploadFile` アップロードプロトコル補足

JS ソース（`har1#22` pos≒161441）にあるブラウザの `FormData` 版：

```js
d.append('scenario','UploadImage'); d.append('conversationId',t);
d.append('FileBase64',e); d.append('optionsSets','cwcgptvsan');
// 条件付き追加：
c && FileName=l, optionsSets+='flux_v3_image_normalize_file_name'
s && optionsSets+='flux_v3_gptv_enable_upload_multi_image_in_turn'
o && optionsSets+='flux_v3_gptv_enable_upload_multi_image_in_turn_wo_ch'
n && optionsSets+='gptvpng2048'      ← PNG 専用！
r && optionsSets+='gptvnorm2048'     ← その他形式
i && …
```

Go（`client.go:1153-1166`）は `x-www-form-urlencoded` を採用しており（実測で multipart が 400 で拒否された旨の検証コメントあり）、`cwcgptvsan` ＋ `flux_v3_gptv_enable_upload_multi_image_in_turn_wo_ch` の 2 項目で成功している ✓。参考点として、**PNG 画像に `gptvpng2048` を追加**すると PNG の前処理経路が改善する可能性がある（未検証・低リスク実験項目）。

---

## 9. Go 改修提案まとめ

優先度順（P0＝高価値・低リスク、P2＝実験的）。

### P0-1 [F9] `traceId`/`clientCorrelationId` で `requestID` を再利用

```go
// client.go chatPayload()
- "clientCorrelationId": uuid.NewString(),
+ "clientCorrelationId": requestID,
...
- "traceId": uuid.NewString(),
+ "traceId": requestID,
```

### P0-2 [F11/F14] `argument` 層フィールドの追加・削除

```go
chat := map[string]any{"arguments": []any{map[string]any{
    ...
+   "extraExtensionParameters": map[string]any{},
+   "isSbsSupported": true,
+   "renderReferencesBehindEOS": true,
+   "disconnectBehavior": "continue",
-   "conversationId": req.ConversationID,   // WS URL クエリのみに残す
-   "productThreadType": "Office",          // ブラウザはここでは決して送らない
    ...
-   "toolChoice": req.ToolChoice,           // ツール指定時のみ付与し、それ以外はキー自体を省く
}}}
```

### P0-3 [F14/F15] `message` 層の追加・削除

```go
message := map[string]any{
    ...
-   "market": market,          // ブラウザの message 層に market なし（locale のみ）
+   "clientInfo": clientInfo,  // argument 層と同一マップを再利用（ネストコピー）
}
```

### P0-4 [F12] `isStartOfSession` を常に `false`

```go
- "isStartOfSession": firstTurn,
+ _ = firstTurn
+ "isStartOfSession": false,   // 12/12 HAR サンプルで常に false
```
（慎重に進める場合は `FeatureFlags` スイッチを設けデフォルト `false` にする。）

### P0-5 [F13] `plugins` デフォルトに `BingWebSearch` を含める

```go
func clientPlugins(tools []Tool, mcpServerURL string) []any {
    if mcpServerURL == "" && len(tools) == 0 {
        return []any{map[string]any{"Id": "BingWebSearch", "Source": "BuiltIn"}}
    }
    ...
}
```

### P0-6 [F6] `Metrics` タイムスタンプに実測値＋`RequestSent` を設定

```go
now := time.Now().UTC().Format(time.RFC3339Nano)  // 各フェーズで実時刻を取得
metrics := map[string]any{"arguments": []any{map[string]any{
    "Timestamps": map[string]string{
        "ConnectionStart": connStart, "ConnectionEstablished": connEstab,
        "UserInputStart": userInputStart, "UserInputSubmit": submitAt,
        "RequestSent": sentAt,            // 新規追加キー
    },
}}, "target": "Metrics", "type": 1}
```

### P1-7 [F18] `optionsSets` 順序合わせ ＋ `tone` 大文字化

```go
- defaultTone = "magic"
+ defaultTone = "Magic"
// update_memory_plugin/add_custom_instructions を cwc_fileupload_odb の直後へ移動：
..., "cwc_fileupload_odb",
+ "update_memory_plugin", "add_custom_instructions",   // MemoryV2 フラグ連動
"cwc_flux_v3", ...   // 末尾 append 分岐を削除
```

### P1-8 [§3] `variants` 定数の更新

+16 項目（`rich_responses`、`feature.EnablePersonalization`、`feature.EnableBase64DataInMessageAnnotations` 等）、−4 項目（WorkTab / CuaTakeControl / ShareApisForMsa / turnOffWorkTabUpsellFromClient）。`client.go:173` の文字列を置換する。負スイッチ表現が必要な場合は `"-agt_researcheragent_enableMemoryRead"` を使用。

### P1-9 [F7] 応答終了時に第 2 `Metrics` フレームを追送

`type:3` completion 受信後、return 前（または非同期 goroutine）で送信：`Timestamps` 8 キー（既存 `ts` 構造体に `FirstServiceResponseRendered`/`FirstTokenRendered`/`SuggestionsRendered`/`SuggestionsReceived` を拡張）＋ `ReceivedTokenMetrics`（`TokenCount=len(deltas)`、`CharCount=len(text)`、`TimeBetweenTokens` は delta 到着時刻から算出、`AverageChunkSize`/`BurstRate`/`StallRate` はサンプルから逆算）。

### P1-10 [F5] UA の統一

`NewClient()` の Firefox UA はキャプチャの Chrome UA と不一致。HTTP 側と同じモダン Chrome UA へ統一するか環境変数化し、WS と REST の指紋を揃える。

### P2-11 [F8] `AttachToSession` 実装（`SydneyReconnect` の実体化）

```go
if reuseSession {   // 切断再接続：前回の chatsessionid を継続使用
    payload = `{"arguments":["` + prevChatSessionID + `"],"invocationId":"0",
               "target":"AttachToSession","type":4}` + rs
    wsWrite(payload)   // 以降はそのまま読み取りループで update 再生を待機
}
```

### P2-12 [F3] `StreamHub` エンドポイントの予約

```go
var wsBase = "wss://substrate.office.com/m365Copilot/Chathub"
// FeatureFlag: FluxV4 → strings.TrimSuffix(wsBase,"Chathub")+"StreamHub"
// frontier  → "wss://substrate.office.com/m365copilotfrontier/streamhub"
```

### P2-13 [F11] skills 注入（agent シナリオ）

```go
eep := map[string]any{}
if len(enabledSkills) > 0 {
    eep["enabled-skills"] = map[string]any{"enabledSkillIds": enabledSkills}
}
// 同時に variants へ feature.EnableForceSbsShown, feature.EnableSkillExperiment を追加
```

---

## 10. 付録：証拠インデックス

| 結論 | 証拠箇所 |
|---|---|
| パラメータ表 13 サンプル | `ws_upgrades.json`（解析成果物） |
| `BuildWSURL` JS | `har1.har` entry#17 pos≒8018-8700 |
| chat ペイロード完全ダンプ | `chatpayload_har1.har_364_3.json` 等 12 件（解析成果物） |
| chat+Metrics 結合フレーム／二重 Metrics | `har4.har` entry#4 `_webSocketMessages` f3/f44 |
| `AttachToSession` | `har4.har` entry#546 f3 |
| Trouter v4 認証層 | `har1.har` entry#263（`user.authenticate`/`trouter.connected`） |
| Designer `RealTimeChannel` | `har4.har` entry#477/#530（protobuf+bearer、非 ChatHub） |
| `streamingMode` フラグ | `har1#89` pos≒36205、`har1#97` pos≒157845、`har3#163` pos≒36361 |
| 列挙 `StreamingMode` | `har1#431` pos≒2288 |
| `extraExtensionParameters` skills | `har1#22` pos≒251600-252124 |
| sydney 設定コンテキスト初期値 | `har1#4` pos≒1076892-1078307、`har2#4` pos≒1136701 |
| `renderReferencesBehindEOS`/`isSbsSupported` フラグ | `har1#89` pos≒40199-40331、`har1#97` pos≒159455-159587 |
| `productThreadType`/`CreateConversation` | `har1#144` pos≒20920 |
| `UpdateConversation`(`isStartOfSession:false`) | `har1#381` pos≒109849、`har1#470` pos≒81322 |
| `UploadFile` FormData/`optionsSets` 分岐 | `har1#22` pos≒161441-161508 |
| `tone` メニュー SSR | `har1#0` `availableModelSelectionOptions`（pos≒550761 以降） |
| `clientCorrelationId` ページ単位定数 | `har1#0` pos≒636351、`har1#866` pos≒31854、`har2#0` pos≒349127 |
| SignalR ライブラリ（`invocationId` 機構） | `har1#85`（`@microsoft/signalr` 完全ソース） |
| `variants` A/B 2 グループ diff | 解析スクリプト `variants_diff.py` 出力 |
| `trafficType`/`mocksydney`/debug フラグ | `har1#97` pos≒157800-157900 |

*2026-08-25 HAR 詳細解析タスクにて作成。解析スクリプトは一時作業ディレクトリに保管（リポジトリ未登録）。*

---

## 実装チェックリスト

> 本レポートの Go 改修提案まとめ（優先度 P0 > P1 > P2）。詳細は §9 参照。

- [ ] **P0 [F9]** `traceId`/`clientCorrelationId` で `requestID` を再利用し、余分な乱数源 2 箇所を排除（`client.go:1389/:1408`）
- [ ] **P0 [F11/F14]** `argument` 層の増減：`extraExtensionParameters`/`isSbsSupported`/`renderReferencesBehindEOS`/`disconnectBehavior` を追加、`conversationId`/`productThreadType`/`toolChoice` を削除
- [ ] **P0 [F14/F15]** `message` 層の増減：`market` を削除、`clientInfo` ネストコピーを追加
- [ ] **P0 [F12]** `isStartOfSession` を常に `false`（12/12 サンプル）、`firstTurn` 分岐を削除
- [ ] **P0 [F13]** `plugins` デフォルトに `[{"Id":"BingWebSearch","Source":"BuiltIn"}]` を設定
- [ ] **P0 [F6]** `Metrics` フレームのタイムスタンプに実 ISO 時刻を設定し、`RequestSent` キーを追加
- [ ] **P1 [F18/F16]** `optionsSets` 順序を整合（`update_memory_plugin`/`add_custom_instructions` を `cwc_fileupload_odb` 直後へ移動）、`defaultTone` を `"Magic"` へ変更
- [ ] **P1 [§3]** `variants` 定数を更新（+16 項目 / −4 項目、`-` プレフィックス負スイッチ構文対応）
- [ ] **P1 [F7]** 応答終了時に第 2 `Metrics` フレームを追送（`Timestamps` 8 キー ＋ `ReceivedTokenMetrics`）
- [ ] **P1 [§1.2]** 全経路の UA をモダン Chrome UA へ統一（WS と REST を整合）
- [ ] **P2 [F8]** `AttachToSession` 切断再接続フレームを実装（`FeatureFlags.SydneyReconnect` を消費）
- [ ] **P2 [F3]** `StreamHub` エンドポイント切替スイッチを予約（`Chathub`→`StreamHub` / frontier `streamhub`）
- [ ] **P2 [F11]** agent skills シナリオ向けに `extraExtensionParameters["enabled-skills"]` 注入を実装
