# HAR リバースエンジニアリングレポート 04：一時セッション（`disableMemory`）とパーソナライズ・メモリシステム

> **本ドキュメントが答える問い**：一時セッションは実際に何を変えているのか――通常セッションとの WS URL / payload / REST / Cookie 4 層での逐一比較、パーソナライズの 3 層スイッチモデル（テナント／ユーザー／セッション）、`CustomInstructions` CRUD 全フローと system prompt 注入機構、および API 層で一時セッションとメモリ管理エンドポイントを公開するための完全設計案。
>
> データソース：`har4.har`（68MB、2026-08-23、一時セッションシナリオ、ChatHub 接続 7 回）、`har6.har`（1.1MB、2026-08-23、パーソナライズ設定パネル全操作）。`har1.har`（2026-08-05、通常セッション）および `har2/3/5` と交差検証。
> テナント：`<TENANT_ID>`、ユーザー OID `<USER_B_OID>`（`user-b@example.com`）、`licenseType=Starter`。

---

## 1. 一時セッションと通常セッションの逐一比較

### 1.1 WS URL パラメータの差異――唯一のスイッチは `disableMemory=1`

**証拠 A（`har4` entry[4]/[163]/[194]/[201]/[211]/[246]/[546]、全 7 本の ChatHub 接続）**：

```
wss://substrate.office.com/m365Copilot/Chathub/{OID}@{TID}?
  chatsessionid=<REQ_ID_1>            ← ターンごとの新規接続で新 UUID に更新
  &XRoutingParameterSessionKey=同上
  &clientrequestid=同上                ← 3 者は常に一致
  &X-SessionId=<SESSION_ID_B>         ← ブラウザセッション単位、7 接続で不変
  &ConversationId=<CONVERSATION_ID_B> ← 一時セッション全体で同一値を再利用
  &disableMemory=1                    ← ★ 通常セッションには一切存在しないパラメータ
  &access_token=<REDACTED_TOKEN>      ← Bearer JWT を URL クエリに直置き（aud=sydney）
  &variants=EnableMcpServerWidgets,...(68 項目)
  &source="officeweb"                 ← リテラル二重引用符付き
  &product=Office&agentHost=Bizchat.FullScreen&licenseType=Starter&isEdu=false
  &agent=web&scenario=OfficeWebIncludedCopilot
```

**証拠 B（`har1` entry[364]/[590]/[650]/[789]/[873]/[976]、通常セッション 6 本の接続）**：クエリに `disableMemory` が **存在しない**。2 つの会話でそれぞれ `ConvId` `<CONVERSATION_ID_A1>` と `<CONVERSATION_ID_A2>` を使用。`har1` の `chatsessionid` にはハイフンなし hex（`<SESSION_ID_A_HEX>`）と標準 UUID の 2 形態が見られ、サーバー側は `chatsessionid` 形式に厳格な検証をかけていないことが分かる。

| パラメータ | har4 一時セッション | har1 通常セッション |
|---|---|---|
| `disableMemory` | **1** | 送信しない |
| `ConversationId` | 7 接続で同一値を再利用 | 会話ごとに 1 値 |
| `chatsessionid` / `clientrequestid` / `XRoutingParameterSessionKey` | 接続ごとに新 UUID、3 者一致 | 同左（まれに hex 形式） |
| `X-SessionId` | 接続をまたいで固定 | 接続をまたいで固定 |
| `access_token` | URL クエリで送信 | 同左 |
| その他全パラメータ | 一致（`variants`/`source` の引用符含む） | 一致 |

### 1.2 WS chat payload の差異――**差異ゼロ**

`har1` entry[364] と `har4` entry[4] の最初の `{"target":"chat","type":4}` フレーム（SignalR 複数フレーム連結のため `raw_decode` で先頭フレームを抽出）を構造 diff した結果：

- `optionsSets` の双方向差集合は空で、33 項目が完全一致。**両側とも `update_memory_plugin` と `add_custom_instructions` を含んでいる**――つまり一時セッションの payload 側でもメモリ機能はそのまま宣言されており、URL 層の `disableMemory` によってサーバー側が実行をスキップしている。
- トップレベルキー、`message` キーの双方向差集合もすべて空。
- 共通の必須ポイント（再現に必要）：`streamingMode:"ConciseWithPadding"`、`tone:"Magic"`、`plugins:[{"Id":"BingWebSearch","Source":"BuiltIn"}]`、`allowedMessageTypes` に `MemoryUpdate`/`HintInvocation` 等 31 種、`isStartOfSession:false`（初回ターンも false）、`invocationId:"0"`、`disconnectBehavior:"continue"`、二重 `clientInfo`（外側＋`message` 内側）。

### 1.3 `ConversationId` の再利用パターン

**証拠（`har4` 7 接続タイムライン）**：

```
entry[  4] t=14:25:35 csid=<REQ_ID_1> conv=<CONVERSATION_ID_B> chats=1 isStartOfSession=[False]
entry[163] t=14:25:50 csid=<REQ_ID_2> conv=<CONVERSATION_ID_B> chats=1
entry[194] t=14:26:39 csid=<REQ_ID_3> conv=<CONVERSATION_ID_B> chats=1
entry[201] t=14:27:03 csid=<REQ_ID_4> conv=<CONVERSATION_ID_B> chats=1
entry[211] t=14:27:35 csid=<REQ_ID_5> conv=<CONVERSATION_ID_B> chats=1
entry[246] t=14:28:03 csid=<REQ_ID_RECONNECT> conv=<CONVERSATION_ID_B> chats=1 msgs=222
entry[546] t=14:30:35 csid=<REQ_ID_RECONNECT> conv=<CONVERSATION_ID_B> chats=0 msgs=7   ← 切断再接続、csid 再利用、メッセージ未送信
```

法則：
1. **1 ターンの質問 ＝ 新規 WS 接続 1 本**（1 本の長時間接続で複数ターン行わない）。1 接続につき chat 送信は 1 回、`invocationId` は常に `"0"`。
2. **`ConversationId` はクライアント生成でターン間再利用**（「一時セッション」全体が 1 つの ConvId に対応）。独立した「セッション作成」REST 呼び出しは存在しない。
3. 切断再接続時は `chatsessionid` を再利用（entry[246]/[546] が同一 `csid`）。
4. サーバー側は回答完了後に SignalR Close フレーム `{"type":3,"invocationId":"0"}` を送って当該ターンを終了する（entry[246] 末尾の S→C 実測）。

### 1.4 Cookie / Header の差異――Cookie なし

`har1` と `har4` の ChatHub ハンドシェイクヘッダーを比較すると、`origin=https://m365.cloud.microsoft`、`sec-websocket-version=13` 等で一致し、**双方とも Cookie ヘッダーは一切なし**（認証は 100% クエリの `access_token` に依存）。差分は UA バージョン（Chrome 139 vs 151）と `accept-language` 重み順の環境ノイズのみ。

### 1.5 REST 挙動の差異――一時セッションはパーソナライズ API に一切触れない

`har4` 全 560 エントリをスキャンしたところ、`PersonalizationUserFlags` / `CustomInstructions` / `/puds/` の呼び出し数は **0 件**。フロントエンドは一時セッションに入るとパーソナライズ設定の読み書きを一切行わず、メモリ遮断は完全にサーバー側の WS 層で処理される。

### 1.6 サーバー応答ストリームの検証

`har4` の全 S→C フレームで `MemoryUpdate` / `memory` / `CustomInstruction` / `personaliz` のキーワードヒットは **0 件**（対照群 `har1` も 0 件のため、メモリ書き込み自体は通常の雑談では発火しにくい低頻度イベントだが、`allowedMessageTypes` 宣言からチャネルの存在自体は裏付けられる）。1.1 の URL スイッチと合わせ、`disableMemory=1` 時はサーバーが既存メモリ／カスタム指示を system context に注入せず、`MemoryUpdate` 書き込みフレームも発行しないことが確認できる。

---

## 2. `PersonalizationUserFlags` API 完全解析

出典：`har6` entry[8]（GET）、entry[10]/[11]/[21]/[22]（POST ×4）。

### 2.1 GET 読み取り

```
GET https://substrate.office.com/m365Copilot/PersonalizationUserFlags?variants=feature.EnablePersonalization
Headers:
  x-routingparameter-sessionkey: {OID}
  x-anchormailbox: Oid:{OID}@{TID}
  x-scenario: OfficeWebIncludedCopilot
  x-clientrequestid: {32桁hexランダム}
  content-type: application/json
  Referer: https://m365.cloud.microsoft/
  （Authorization / Cookie なし――ブラウザ側では Service Worker がトークンを注入、
   HAR レスポンスメタデータ _fetchedViaServiceWorker:true で裏付け済み。Go 再現時は Bearer を明示付与する必要あり）
```

レスポンス 200：

```json
{
  "isMemoryEnabled": false,
  "isCustomInstructionEnabled": true,
  "isPersonalizationEnabledByTenant": true,
  "isInsightsFromConversationHistoryEnabled": false,
  "isM365GraphContentEnabled": false,
  "result": {"value": "Success", "renewCert": false, "serviceVersion": "1.0.03520.49037"}
}
```

フラグの意味：
| フラグ | 意味 | 証拠 |
|---|---|---|
| `isMemoryEnabled` | メモリ機能のマスタースイッチ（読み書き両方） | POST 切替前後のテレメトリイベント `MemorySwitchOn`/`MemorySwitchOff`（`har6` events） |
| `isCustomInstructionEnabled` | カスタム指示のマスタースイッチ | テレメトリ `CustomInstructionToggleOn/Off` が POST body と 1 対 1 対応 |
| `isPersonalizationEnabledByTenant` | テナント管理者レベルのパーソナライズ許可（読み取り専用、POST 不可） | GET が true で `isMemoryEnabled=false` を返却。ユーザー側スイッチはこの制約下で機能 |
| `isInsightsFromConversationHistoryEnabled` | 会話履歴からインサイトを抽出する（「インサイト」系パーソナライズ） | フラグ名＋デフォルト false |
| `isM365GraphContentEnabled` | M365 Graph コンテンツ（メール・文書等）をパーソナライズに使用許可 | フラグ名＋デフォルト false |

### 2.2 POST 部分更新

リクエストボディには**変更したい単一フィールドのみ**を含める（PATCH 意味論だがメソッドは POST）：

```
POST /m365Copilot/PersonalizationUserFlags?variants=feature.EnablePersonalization
{"isMemoryEnabled":true}             → 200 {"result":{"value":"Success","message":"Successfully updated personalization user flags.","renewCert":false,"serviceVersion":"1.0.03520.49037"}}
{"isMemoryEnabled":false}            → 200 同上
{"isCustomInstructionEnabled":false} → 200 同上
{"isCustomInstructionEnabled":true}  → 200 同上
```

### 2.3 `disableMemory` との関係

3 層モデル：
1. **テナント層**：`isPersonalizationEnabledByTenant=true` がパーソナライズ利用を許可。
2. **ユーザー層**：`isMemoryEnabled` がサーバー側で当該ユーザーの長期メモリを維持・適用するかを決定（全通常セッションに影響）。
3. **セッション層**：WS URL の `disableMemory=1` による単一セッション単位の遮断。最優先であり、永続フラグには一切影響しない（`har4` で REST 呼び出しゼロが証拠）。

`variants` には `feature.EnablePersonalization` と `agt_researcheragent_enableMemoryRead` が同時に含まれている（`har4` URL にも付与）ことから、`variants` はフロントエンドの機能宣言に過ぎず、実際のゲートは上記 3 層スイッチである。

---

## 3. `CustomInstructions` API 全フロー（CRUD）

出典：`har6` entry[23]/[27]（GET 空一覧）、entry[29]（POST 作成）、entry[30]/[32]（GET 読み戻し）、entry[33]（DELETE）、entry[35]（GET 削除確認）。

### 3.1 データ構造

```json
{"instructions":[{
  "id": "<MAILBOX_ITEM_ID>",
  "instruction": "<指示本文>",
  "displayName": "",
  "useCase": "Copilot Custom Instruction"
}],"result":{"value":"Success","renewCert":false,"serviceVersion":"1.0.03520.49037"}}
```

`id` は base64 エンコードされた **Exchange メールボックス `ItemId`**（`AAMkAG` プレフィックス。デコードするとメールボックス GUID とフォルダ／メッセージ階層が現れる）→ カスタム指示は独立 DB ではなくユーザーのメールボックスに永続化されている。

### 3.2 作成（POST）

```
POST /m365Copilot/CustomInstructions?variants=feature.EnablePersonalization
{"instruction":"You are an AI assistant accessed via an API... Today's Yap score is: {Yap-Score}. # Valid channels: analysis, commentary, final...",
 "userAssignedName":"Global Instruction",
 "useCase":"GenericChat"}
→ 200:
{"id":"<MAILBOX_ITEM_ID>",
 "conversationId":"<SERVER_CORRELATION_ID>",   ← サーバー内部相関 ID（チャット会話ではない）
 "requestId":"<CLIENT_REQUEST_ID_HEX>",         ← x-clientrequestid をそのまま返却
 "telemetry":{"startTime":"2026-08-23T14:24:44.7799456Z"},
 "result":{"value":"Success","serviceVersion":"1.0.03520.49037"}}
```

注意：作成時は `useCase` に `"GenericChat"`、名称フィールドに `userAssignedName` を送信するが、読み戻し時は `useCase` が `"Copilot Custom Instruction"`、名称フィールドが `displayName`（値は空文字）になる――**`userAssignedName` はサーバー側で永続化されていない**（少なくとも Starter ライセンス環境では）。

### 3.3 注入メカニズム

WS chat payload の `optionsSets` には固定で `add_custom_instructions` が含まれる（`har1`/`har4` 双方にあり、§1.2 参照）。`isCustomInstructionEnabled=true` かつ WS に `disableMemory=1` が付いていない場合、サーバーが自動的に `instructions` 配列の内容を当該ターンの system context へ連結する（クライアント側が payload で指示文を送る必要も手段もない）。これが「任意の system prompt を M365 Copilot へ注入する」公式チャネルであり、**`POST CustomInstructions` 後は `DELETE` するまで後続の全通常セッションに適用される**。

### 3.4 削除（DELETE）

```
DELETE /m365Copilot/CustomInstructions/<MAILBOX_ITEM_ID>?variants=feature.EnablePersonalization
→ 204 No Content
```

`ItemId` はパスセグメントとして直接連結される（ブラウザ実測では未エスケープ生文字列を送信。Go 側では `url.PathEscape` で `/` `+` 互換を確保することを推奨）。削除後の GET は `{"instructions":[],...}` を返す。

---

## 4. `puds/v1/me/settings/copilot` 設定解析

出典：`har6` entry[14]/[17]。

```
PATCH https://substrate.office.com/puds/v1/me/settings/copilot
{"isWebSearchInWebEnabled":false}  → 204 No Content
                                   Resp ETag: W/"AAAc9aBx3k+wn0daN3l/NgAAEoR4/A=="
{"isWebSearchInWebEnabled":true}   → 204 No Content
```

- PUDS = Personal User Data & Settings（プラットフォーム統一ユーザー設定ストア）。`copilot` はその設定バッグの 1 つで、緩やかなスキーマを持ち、PATCH は変更キーのみ送信して `204`＋新 ETag を返す（楽観ロックには `If-Match` が使えるが、本キャプチャではクライアント未送信）。
- `isWebSearchInWebEnabled`：Web 環境における Copilot の Web 検索プラグインを制御。オフにするとテレメトリ `WebPluginToggleOff` と UI 表示 `WebSearchDisabledBannerRendered` が発火し、WS payload の `BingWebSearch` プラグインの実行有無に作用する。
- 既知の設定項目まとめ（今回実証したのは 1 項目のみ。バッグは任意拡張キーに対応するが、音声・視覚権限等は今回トラフィックに未出現のため推測しない）。

### 付録：テレメトリイベント名一覧（`eventScope=Personalization`）

`har6` の `m365.cloud.microsoft/events` POST ボディからフロントエンドイベント一覧を抽出済み（挙動整合・監視に活用可能）：

```
MemorySwitchOn / MemorySwitchOff            → POST PersonalizationUserFlags {isMemoryEnabled}
CustomInstructionToggleOn/Off               → POST PersonalizationUserFlags {isCustomInstructionEnabled}
CustomInstructionsRendered / ...SelectionButtonClicked / CustomInstructionSave
CopilotPersonalization(x10) / SettingsTabRendered / PersonalizationTabRendered
CopilotPudsSettings                         → PATCH puds {isWebSearchInWebEnabled}
WebPluginToggleOn/Off / WebSearchDisabledBannerRendered / WebSearchDisclaimerRendered
```

なお、`search/api/v1/userconfig`（`har6` entry[3]、`har1`/`har3` にもあり）はボディ `{"RequestedConfigTypes":["ContentSources"],"Scenario":{"Name":"officeweb"}}` で検索の `ContentSources` 設定を返すものであり、メモリシステムではなく検索プラグイン設定に属する。

---

## 5. M365-Copilot2API 向け機能設計案：一時セッション＋メモリ管理

現状：`internal/chathub/client.go:1045` の `BuildWSURLWithOptions(..., disableMemory bool)` は既に `disableMemory=1` の付与に対応している（`client.go:1069-1071`）が、API 層へ未公開であり、パーソナライズ用のプロキシエンドポイントも未実装。

### 5.1 `/v1/chat/completions` の拡張

```jsonc
POST /v1/chat/completions
{
  "model": "gpt-5.6-reasoning",
  "messages": [...],
  "metadata": {
    "copilot_temp_session": true      // ★ 新規：true なら BuildWSURLWithOptions に disableMemory=true を渡す
  }
}
// 互換チャネル（3 択のうち 1 つを実装、metadata を推奨）：
// 1) model エイリアス: "gpt-5.6-reasoning-temp" → resolver が -temp 接尾辞を剥がして disableMemory を有効化
// 2) ヘッダー:        X-Copilot-Temp-Session: 1
```

実測に準拠した意味論：temp セッションでは使い捨ての `ConversationId`（クライアント生成 UUID）を使用し、リクエスト終了時に永続保存しない（または `ephemeral` フラグを付けてクリーンアップ対象にする）。既存の永続会話の `ConvId` を決して再利用しないことで、一時コンテキストによる永続会話ツリーの汚染を防ぐ。

### 5.2 新規メモリ管理エンドポイント（substrate へのリバースプロキシ）

```
GET    /v1/memory/flags                 → GET  PersonalizationUserFlags（JSON をそのまま透過）
PATCH  /v1/memory/flags                 → POST PersonalizationUserFlags（body をそのまま転送、部分更新に自然対応）
GET    /v1/memory/instructions          → GET  CustomInstructions
PUT    /v1/memory/instructions          → POST CustomInstructions
         body: {"instruction": "...", "useCase": "GenericChat"}
DELETE /v1/memory/instructions/{id}     → DELETE CustomInstructions/{PathEscape(id)}
PATCH  /v1/memory/settings              → PATCH puds/v1/me/settings/copilot
         body: {"isWebSearchInWebEnabled": false}
```

認証は既存の API キー体系を踏襲し、管理系操作は admin キー限定とすることを推奨（`internal/web/admin_security.go` の既存パターンに整合）。

### 5.3 Go 実装上の要点

1. **認証ヘッダー**：ブラウザは Service Worker 経由でトークンを注入するため HAR 上に `Authorization` ヘッダーが現れない（`_fetchedViaServiceWorker:true` が証拠）。Go 直結時は必ず `Authorization: Bearer <acc.AccessToken>` を明示付与し、scope に `sydney.readwrite` / `M365Chat.Read` が含まれることを保証する。
2. **必須ヘッダー**：`x-anchormailbox: Oid:{OID}@{TID}`、`x-routingparameter-sessionkey: {OID}`、`x-scenario: OfficeWebIncludedCopilot`、`x-clientrequestid: {32hex}`、`content-type: application/json`。anchor mailbox が欠けるとルーティングで拒否される可能性がある。
3. **DELETE `ItemId`**：base64 に `/` `+` `=` を含むため `url.PathEscape` を用いて大文字小文字を保持する（`QueryEscape` は使用しない）。
4. **flags キャッシュ**：GET flags の結果はアカウント単位で約 60 秒キャッシュする。一時セッション制御は WS URL 側で完結し flags と分離されているため、chat 経路で毎回問い合わせる必要はない。
5. **system prompt 注入経路**：OpenAI 互換層の system message 反映方法は 2 通りある。(a) 当該ターン限り → 先頭 user テキストへ連結または per-request `optionsSets`（専用フィールド未観測でリスク高）、(b) 永続反映（実測で確実）→ `PUT /v1/memory/instructions` 書き込み後にサーバーが自動注入。(b) を推奨し、グローバルな副作用がある旨をドキュメントに明記する。
6. **セッション終了処理**：サーバーは毎ターン `{"type":3}` Close フレームで終了するため、`type:3` を受信したら接続を閉じて新規接続へ切り替える。同一接続で `invocationId>0` の 2 発目の chat を送ってはならない（キャプチャ上フロントエンドは一切行わない）。
7. **puds ETag**：204 レスポンスに弱 ETag が返るため、更新競合を検出したい場合は PATCH に `If-Match` を付与できる（任意拡張）。

### 5.4 リスク上の注意

- `CustomInstructions` は実際の M365 アカウントのメールボックスに書き込まれるため、マルチテナントでアカウントプールを共有している環境では相互汚染が起きる。instructions CRUD は必ず `account_id` 単位に紐付け、UI 上でも警告を表示すること。
- `isPersonalizationEnabledByTenant=false` のテナントでは flags POST が拒否される可能性がある（本キャプチャでは未検証）。`Success` 以外の `result` はそのままエラーとして透過返却すること。

---

## 付録：証拠インデックス

| 結論 | 箇所 |
|---|---|
| 全 7 接続で `disableMemory=1` | `har4` entry[4,163,194,201,211,246,546] `request.url` |
| 通常セッションに `disableMemory` なし | `har1` entry[364,590,650,789,873,976] |
| payload 差異ゼロ（`optionsSets` 33 件共通） | `har1` e364 vs `har4` e4 先頭 `target:chat` フレーム `raw_decode` diff |
| `ConvId` 再利用／1 ターン 1 接続／`type:3` 終端 | `har4` 接続タイムライン＋entry[246] 末尾フレーム |
| flags GET 5 フィールド応答 | `har6` entry[8] `response.content.text` |
| flags POST 部分更新 ×4 | `har6` entry[10,11,21,22] `postData.text` |
| instructions 空→作成→取得→削除→空確認 | `har6` entry[23,29,30,33,35] |
| POST body 3 フィールド／`userAssignedName` 非永続 | `har6` entry[29] vs entry[30] |
| puds PATCH ＋ 弱 ETag | `har6` entry[14,17] `response.headers.etag` |
| SW トークン注入（`Authorization` ヘッダーなし） | `har6` entry[8,14] headers ＋ `_fetchedViaServiceWorker` |
| テレメトリイベント名全集 | `har6` `m365.cloud.microsoft/events` entry[24,28] 等 |
| 一時セッションでパーソナライズ REST ゼロ | `har4` 全 URL スキャン 0 hits |

---

## 実装チェックリスト

> 本レポートの機能設計と実装要点まとめ。詳細は §5 参照。

- [ ] `/v1/chat/completions` で `metadata.copilot_temp_session=true` に対応 → `BuildWSURLWithOptions` へ `disableMemory=true` を渡す（互換チャネルは metadata / model `-temp` 接尾辞 / `X-Copilot-Temp-Session` ヘッダーから選択、metadata 推奨）
- [ ] temp セッションは使い捨てのクライアント生成 `ConversationId` を用い、終了時に永続保存しない（または `ephemeral` フラグで回収対象化）
- [ ] substrate をリバースプロキシするメモリ管理エンドポイントを追加：`GET`/`PATCH /v1/memory/flags`、`GET`/`PUT`/`DELETE /v1/memory/instructions`、`PATCH /v1/memory/settings`
- [ ] Go 直結の必須ヘッダーを付与：`Authorization: Bearer` ＋ `x-anchormailbox` ＋ `x-routingparameter-sessionkey` ＋ `x-scenario` ＋ `x-clientrequestid`
- [ ] `DELETE CustomInstructions` の `ItemId` には `url.PathEscape` を使用（`/` `+` を保持、`QueryEscape` 禁止）
- [ ] GET flags 結果をアカウント単位で約 60 秒キャッシュ（一時性は WS URL で独立制御）
- [ ] system prompt 注入は永続 instructions チャネルを推奨し、グローバル副作用をドキュメントに明記
- [ ] SignalR `type:3` Close フレーム受信時に接続を閉じて新規接続へ切り替え（同一接続で `invocationId>0` の 2 回目 chat を送らない）
- [ ] instructions CRUD を `account_id` 単位にバインドし、共有アカウントプールでの相互汚染防止と UI 警告を実装
- [ ] flags POST で `Success` 以外の `result` をそのままエラー透過（`isPersonalizationEnabledByTenant=false` 分岐は未実測）
