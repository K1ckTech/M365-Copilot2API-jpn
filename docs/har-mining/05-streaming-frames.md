# HAR リバースエンジニアリングレポート 05：SignalR ストリーミング応答フレーム構造とコンテンツ形態

> **本ドキュメントが答える問い**：サーバーからのストリーミング応答をどう読み取るべきか――903 フレームの WebSocket トラフィックにおける SignalR 種別分布と時系列法則、`writeAtCursor` と `snapshot` の冗長 2 チャネルの正しい消費方法、引用／サジェスト質問／画像生成の格納位置と出現タイミング、および `client.go` のストリーム解析ロジックにおける見落としフレーム種別一覧（G1〜G9）。
>
> データソース：ローカルキャプチャファイル `har1.har`〜`har6.har` のうち、ChatHub WebSocket `_webSocketMessages` を含むセッション計 **13 件**（`har1`×6、`har4`×7。`har2/3/5/6` の WS は Trouter / AugLoop / Designer であり ChatHub ではない）。
> 生 WS フレーム **903 フレーム** を `\x1e` で分割し **925 件の SignalR レコード** を取得。解析スクリプト：Python（中間成果物 `frames.jsonl`）。
> 本ドキュメントの全サンプルは匿名化済み（OID / TID / sessionId / messageId を短縮・置換）。

---

## 1. フレーム種別の全体分布と時系列

### 1.1 種別統計（925 レコード）

| SignalR type | 方向 | 件数 | 意味 | 備考 |
|---|---|---|---|---|
| ハンドシェイク（type なし） | 双方向 | 26 | `{"protocol":"json","version":1}` / `{}` ack | 13 セッション × 2 |
| 6 Ping | client→srv | 30 | ハートビート | ハンドシェイク直後に初回送信（+0.12 秒） |
| 6 Ping | srv→client | 16 | ハートビート | アイドル >15 秒時のみ出現 |
| 4 StreamInvocation | client→srv | 13 | 対話開始、target=`chat`、invocationId=`"0"` | 完了ターン 12 ＋ 再接続 1 |
| 1 Invocation target=`update` | srv→client | **792** | ストリーミング更新主チャネル | §2 参照 |
| 1 Invocation target=`Metrics` | client→srv | 24 | クライアントテレメトリ送信 | §2.5 参照 |
| 2 StreamItem | srv→client | **12** | ターンごとに厳密に 1 件、最終状態スナップショット | §2.4 参照 |
| 3 Completion | srv→client | **12** | ターンごとに厳密に 1 件、`{"type":3,"invocationId":"0"}` | error / result フィールドなし |

重要な結論：
- **`type=3` Completion は空殻**：`{"type":3,"invocationId":"0"}` のみで result/error を持たない。真の最終テキストは `type=2` の `item.result.message` にある。`type=3` をストリーム終了シグナルとして使うのは正しいが、本文抽出には使えない。
- **各ターンのフレーム順序は固定**：`handshake → ping → type4(chat) → [Progress → throttling → cursor+初回スナップショット → (delta ∥ snapshot)×N → isLastUpdate → patch(spokenText) → suggestion付与 → ReferencesListComplete] → type2(StreamItem) → type3`。
- 1 本の WS 接続で 1 ターンを処理し、マルチターン会話＝複数本の WS 接続（レポート 03 の結論と一致）。`har4#246` と `#546` は同一 `chatsessionid` を共有（画像生成後の再接続再開）しており、`#546` では `type=4` を送らない。

### 1.2 時系列間隔の法則

| セッション | レコード数 | 所要時間 | サーバー ping 数 | ping 間隔 | フレーム間 gap (max) |
|---|---|---|---|---|---|
| `har1#364` | 23 | 6s | 0 | - | 2.8s |
| `har1#650` | 30 | 58s | 3 | 15〜16s | 15.9s |
| `har1#976` | 212 | 31s | 2 | 15s ちょうど | 8.5s |
| `har4#201` | 100 | 22s | 1 | - | 5.4s |
| `har4#246` | 223 | **148s** (画像生成) | 6 | 15〜16.7s | 16.0s |

- クライアント ping：ハンドシェイク後約 0.1 秒で初回送信、以降ビジー・アイドル問わず **15 秒ごと**。
- サーバー ping：ストリーミングの空白が 15 秒を超えた場合（長時間の外部検索や画像生成など）のみ挿入され、間隔は同じく 15〜16 秒。
- **読み取りタイムアウト推奨値：45 秒以上**（ping 3 周期分）。現行実装の 90 秒は十分安全。
- 初回トークン遅延：`Metrics` テレメトリ上、`RequestSent→FirstTokenReceived` は約 0.9 秒（単純 QA）〜数十秒（検索＋画像生成）。

---

## 2. `type=1` `update` フレーム解剖

### 2.1 `arguments[0]` トップレベルフィールド全集（792 フレーム実測）

| フィールド | 出現フレーム数 | 型と意味 |
|---|---|---|
| `nonce` | 779 | Base64 ランダム文字列（`<NONCE_SAMPLE>` 等）、フレーム重複排除／リプレイ防止 |
| `messages` | 499 | メッセージ配列（スナップショットチャネル＋Progress＋Suggestion＋マーカーフレーム）、§2.2 参照 |
| `requestId` | 496 | ユーザーメッセージの `messageId`/`clientCorrelationId` と同値 |
| `writeAtCursor` | **274** | string、カーソル追記差分テキスト、§3 参照 |
| `references` | 274 | dict、`writeAtCursor` と同フレームに載る引用差分、§4 参照 |
| `cursor` | **12** | object、各ターンの初回テキストフレームで 1 回のみ、§3.1 参照 |
| `isLastUpdate` | 11 | bool=`true`、最終確定スナップショットマーカー |
| `patches` | 7 | JSON-Patch 配列、実測では `spokenText` のクリアのみ |
| `throttling` | 12 | object、ターン単位のクォータカウンタ、§5 参照 |
| `messageIdsToDelete` | 2 | string[]、クライアントへ一時メッセージ（画像生成 Progress カード）の削除を指示 |
| `conversationTransferToken` / `meteringInformation` / `suggestedResponses` | **0** | ⚠️ これら 3 フィールドは `update` 引数レベルには**一度も出現しない** |

### 2.2 `messages[].messageType` 列挙（受信方向）

サーバーが 903 フレーム中で実際に送信した `messageType` は **4 種類のみ**：

| `messageType` | 件数 | `contentOrigin` | 構造的特徴 |
|---|---|---|---|
| （省略＝Chat テキストストリーム） | 468 | `DeepLeo` | 累積スナップショットテキスト、§3.2 参照 |
| `Progress` | 20 | `EarlyProgress`(6) / `ImageGeneration`(6) / 空(8) | 進捗カード |
| `ReferencesListComplete` | 11 | 空 | 引用リスト完了マーカー、`text=""`、ボディなし |
| `Suggestion` | （独立メッセージ 69 件の contentOrigin） | `SuggestionsProviderService` | 提案質問、§4.3 参照 |

リクエスト側 `allowedMessageTypes`（`type=4` で宣言する全 30 種）：

```json
["Chat","Suggestion","InternalSearchQuery","Disengaged","InternalLoaderMessage",
 "Progress","GeneratedCode","RenderCardRequest","AdsQuery","SemanticSerp",
 "GenerateContentQuery","GenerateGraphicArt","SearchQuery","ConfirmationCard",
 "AuthError","DeveloperLogs","TriggerPlugin","HintInvocation","MemoryUpdate",
 "EndOfRequest","TriggerConfirmation","ResumeInvokeAction","ResumeUserInputRequest",
 "TriggerUserInputRequest","EscapeHatch","TriggerPluginAuth","ResumePluginAuth",
 "SideBySide","ReferencesListComplete","SwitchRespondingEndpoint"]
```

⚠️ **`InternalSearchQuery` / `GeneratedCode` / `RenderCardRequest` / `SearchQuery` / `Disengaged` 等 20 種以上の宣言タイプは 903 フレーム中に一度も出現していない**――これらはプロトコル予約枠である。M365 Copilot は検索クエリを `Progress.contentType="SearchResults"`（§2.3）に格納し、コード実行結果を本文 Markdown へ統合しており、旧 Sydney のように独立 `messageType` を送信しない。**旧 Sydney の `allowedMessageTypes` 処理テーブルをそのまま流用すべきではない。**

### 2.3 `Progress` のサブ形態（`contentType` 列挙）

| `contentType` | 件数 | `text` 例 | 主要追加フィールド |
|---|---|---|---|
| `EarlyProgress` | 18 | `"処理中…"` / `"詳細に分析中…"` / `"整理中…"` | `isExpanded=false`, `isPersisted`, `addToChainOfThought=false` |
| `SearchResults` | 4 | `"わかりました、'today world news…' を検索します..."` / `"検索中..."` | **`searchQueries: ["..."]`** ――検索意図はここに格納 |
| `image` | 8 | `"Loading image"` | `contentGenerationProgressList[]`、§4.2 参照 |
| `GraphicArt` | 8 | （同上、完了状態） | 同上 ＋ `ImageReferenceUrls` |

`Progress`/`EarlyProgress` サンプル（匿名化済み）：

```json
{"text":"処理中…","isExpanded":false,"isPersisted":true,"addToChainOfThought":false,
 "contentType":"EarlyProgress","author":"bot","createdAt":"2026-08-05T09:55:24.9Z",
 "timestamp":"…","messageId":"<MESSAGE_ID>","offense":"Unknown","contentOrigin":"EarlyProgress"}
```

`SearchResults` サンプル：

```json
{"text":"検索中...","isExpanded":false,"isPersisted":false,"addToChainOfThought":false,
 "contentType":"SearchResults","searchQueries":["AI news August 2026 OpenAI Anthropic Google"],
 "author":"bot","messageType":"Progress","messageId":"<MESSAGE_ID>","turnCount":2}
```

タイミング：`EarlyProgress` は `type=4` 後 **約 50ms** で到着する最速の生存シグナル、`SearchResults` はツール実行前に届く。

### 2.4 Chat デフォルト型メッセージ（`DeepLeo` スナップショット）全フィールド

468 件の `DeepLeo` メッセージのフィールド出現率：

```
text/author/responseIdentifier/createdAt/timestamp/messageId/offense/
adaptiveCards/sourceAttributions/contentOrigin  100%
references        97% (dict, 空あり)          spokenText   52%
scores            4.7% (isLastUpdate/final フレームのみ)   requestId/suggestedResponses  2.3% (終了付近フレーム)
```

要点：
- `responseIdentifier:"Default"` で固定。
- `adaptiveCards[0].body[0].text` は `text` と同一内容（描画用コピー）。`cursor` パスはここを指す。
- `sourceAttributions` は **常に `[]`**（Sydney の引用フィールドは M365 で廃止され、引用は `references` dict を使う、§4.1 参照）。
- `offense`：user メッセージでは `"None"`/`"Unknown"` が通常。異常値はコンテンツブロックシグナルとして活用可能（Go 実装で利用済み）。
- `author=user` のメッセージ（`type=2` エコー）には `entityAnnotationTypes:["People","File","Event","Email","TeamsMessage"]`、`inputMethod:"Keyboard"`、`turnCount:N`、`storageMessageId` が含まれる。

### 2.5 `target=Metrics`（client→srv、テレメトリ）

ブラウザが送信する 2 形態（本実装でも模倣しているがサーバーは検証・依存していない）：

```json
{"arguments":[{"Timestamps":{"ConnectionStart":"…","UserInputStart":"…",
  "ConnectionEstablished":"…","UserInputSubmit":"…","RequestSent":"…"}}],
 "target":"Metrics","type":1}
{"arguments":[{"Timestamps":{"FirstServiceResponseReceived":"…","FirstTokenReceived":"…",
  "LastTokenReceived":"…","SuggestionsReceived":"…"}}],"target":"Metrics","type":1}
```

`har4` では定量版として `ReceivedTokenMetrics{TokenCount,CharCount,TimeBetweenTokens{Mean,Median,Sd,Variance,Max,Min},AverageChunkSize}` と `RenderedChunkMetrics{ChunkCount,ChunkRateStatistics,BurstRate,StallRate}` も送信されている。純粋なテレメトリであり無視可能。

---

## 3. ★ `writeAtCursor` vs `snapshot` の 2 チャネル構造（核心的発見）

### 3.1 `cursor` フレーム（各ターン初回テキスト、カーソルアンカー設定）

```json
{"type":1,"target":"update","arguments":[{
  "cursor":{"j":"$['<BOT_MESSAGE_ID>'].adaptiveCards[0].body[0].text","p":-1},
  "messages":[{"text":"こんにちは","author":"bot","messageId":"<BOT_MESSAGE_ID>",
    "adaptiveCards":[{"type":"AdaptiveCard","version":"1.0",
      "body":[{"type":"TextBlock","text":"こんにちは","wrap":true}]}],
    "contentOrigin":"DeepLeo"}],
  "nonce":"<NONCE_SAMPLE>","requestId":"<REQ_ID_A>"}]}
```

- `cursor.j` ＝ JSONPath。**12 セッションすべて**で `$['<botMessageId>'].adaptiveCards[0].body[0].text` を指す。
- `cursor.p` ＝ 書き込みオフセット。**すべて `-1`（末尾追記）** であり、`p>=0` による途中挿入・書き換えは未観測。
- `cursor` フレーム自体も同時に初回スナップショット（最初のトークン）を運ぶ。

### 3.2 2 チャネルの意味論：補完的差分ではなく並列冗長ストリーム

`har4#246`（222 フレーム）のフレーム単位リプレイによる実証（文字長が単調増加）：

```
[022] CURSOR(p=-1) + snapshot len=1   '#'
[023] DELTA " 全機能テスト結果（"
[024] DELTA "簡易版）\n\n"
[025] snapshot len=18  '# 全機能テスト結果（簡易版）\n\n##'     ← 上記 2 件の delta を内包済み
[026] snapshot len=21 …                                       ← さらに単調増加
[044] DELTA "Google" + refs[1]
[048] snapshot len=251 …                                      ← 再度内包
…
```

統計検証（全 13 セッション）：

| セッション | snapshot フレーム数 | delta フレーム数 | スナップショット縮小 (shrink) 回数 |
|---|---|---|---|
| `har1#364` | 8 | 3 | 0 |
| `har1#976` | 91 | 105 | 0 |
| `har4#246` | 135 | 62 | 0 |
| その他 10 セッション | 3〜70 | 2〜25 | 0 |
| **合計** | **468** | **274** | **0** |

**結論（`emitSnapshot`/`finalizeText` の正当性を直接規定）：**

1. `messages[].text`（DeepLeo）は**累積全体スナップショット**であり、厳格な前方一致単調増加（巻き戻り 0 回）で、すべてのスナップショットがそれ以前の全 delta を包含している。
2. `writeAtCursor` は**末尾追記型 delta**（常に `p=-1`）であり、後続スナップショットと内容が重複する。
3. 両チャネルは同一テキストストリームの**冗長二重送信**（サーバーが描画層とテキスト層の双方へ配信）であり、**決して線形結合してはならない**（同じ文が二重出力される）。
4. delta は後続スナップショットで部分上書き／完全スキップされ得るため、**いかなる時点でも最新スナップショットが正**となる。
5. `isLastUpdate:true` フレーム ＝ 最終確定スナップショット（安全スコア `scores` 付き）、`type=2` の `item.result.message` ＝ 最終フォールバック（内容は同一）。
6. 末尾完全性：最後の delta の内容は必ず後続のどこかのスナップショットに含まれる（リプレイ検証済み ✓）。よって **snapshot チャネルのみでも文字欠損は起きないが、delta チャネルのみだと欠損が起きる**。

### 3.3 Go 実装（`client.go` `emitSnapshot` :581）への検証所見

現行実装の「前方一致なら末尾差分を送信、非前方一致かつ長い場合は破棄して `skippedSnapshots` をカウント、最終的に `finalizeText` で `type=2` `result.message` と突合する」戦略は、本プロトコルの実測挙動と**完全に整合している**：
- `cur="こんにちは"` のときに delta `"！"` が来ても非前方一致としてスキップされ、直後の snapshot `"こんにちは！お"` で補完されるため無欠損。
- `finalizeText` の 3 分岐（`streamed >= final` / `final` が `streamed` の前方一致 / 分岐時は `final` 採用）は §3.2 の全パターンを網羅。
- **唯一の理論上の隙間**：`isLastUpdate`/`type=2` 到達前に接続が切れた場合、直前に送った delta 末尾と最終テキストに微小な差異が残る可能性はあるが、現行の 90 秒タイムアウト＋`type=2` 補完により発生確率は極めて低い。

---

## 4. 引用／画像／サジェストの出現タイミングとフィールド

### 4.1 `references`（引用）――格納位置に注意！

**主たる格納場所は `update` 引数レベルの `references` ではなく `messages[].references` である**（直感と逆）：

| 格納箇所 | 形式 | 実測規模 |
|---|---|---|
| `update` 引数レベル `arg.references` | dict | 274 フレームに存在するが、うち **265 フレームは空 `{}`**、実エントリはわずか 10 件 |
| **DeepLeo メッセージレベル `msg.references`** | dict | **933 エントリ**（スナップショットごとに累積再送）、1 回の Web 検索ターンで重複除去後 6〜7 件 |
| `msg.sourceAttributions` | array | **常に `[]`（デッドフィールド）** |

キー形式：`"{label}-{8桁hex}"`（例：`1-d07884`、`5-5b3f35`）。ほかに `uncite-{hex}` キー（言及されたが正式引用されていないソース）がある。

値構造（匿名化済み）：

```json
{"targetLink":"https://example.com/article",
 "displayData":{"type":"text/json","renderType":"CITATION",
   "content":"{\"metadata\":{\"type\":\"Web\",\"referenceType\":0,\"referenceId\":\"turn2search2\","
            + "\"citationRefId\":\"turn2search2\",\"suppressCitation\":false,\"isExternal\":false},"
            + "\"label\":\"1\",\"providerDisplayName\":\"サイト名…\",\"Title\":\"タイトル…\","
            + "\"snippet\":\"要約…\",\"lastUpdatedDate\":\"2026-8-1 00:00:00\"}"}}
```

- `displayData.content` は**エスケープされた JSON 文字列**であり、Title / snippet / label を取り出すには二重パースが必要。
- `metadata.type` は実測では `"Web"` のみ（本 HAR 群に社内ファイル引用ターンなし。File 系引用も同構造の見込み）。
- **出現タイミング**：初回 DeepLeo スナップショットから空 dict が付くことがあり、初回検索完了後から実エントリが蓄積され、一部は `writeAtCursor` delta フレームの引数レベル `references` にも相乗りする（`variants` の `feature.enableDeltaStreamingForReferences` に対応）。最終全量は `isLastUpdate` スナップショットと `type=2` の双方に含まれる。
- `ReferencesListComplete` マーカーフレーム（ボディなし）が最後の引用直後に届くため、citations 確定シグナルとして使える。

### 4.2 画像生成（`GraphicArt`）のライフサイクル

すべて `update` ストリーム内で完結する（独立チャネルなし）。状態遷移：

```
t+4.9s   Progress(contentType=image, status=null, ImageReferenceUrls=[], pollUrl=P, fileToken=F)
t+26.4s  同一 message 更新: status=2, ImageReferenceUrls=[designer document.ashx URL]
t+27.6s  messageIdsToDelete=["<当該Progressメッセージid>"]   ← 一時カードの削除
t+30.8s  type=2 最終 item（GraphicArt メッセージが messages に格納）
```

`contentGenerationProgressList[0]` フィールド：

```json
{"contentType":"image","size":"Xlimage","orientation":"Landscape",
 "pollUrl":"<base64>",           // デコード: {"PollId":"<POLL_ID>","Intent":0,"FileToken":"<REDACTED_TOKEN>","SubIntent":null,"Handled":true,"InteractionId":null}
 "fileToken":"<IMAGE_FILE_TOKEN>",
 "ImageReferenceUrls":["https://designerapp.officeapps.live.com/designerapp/document.ashx?path=%2F…%2FDallEGeneratedImages%2Fdalle-….png&dcHint=JapanEast&speCId=…&fileToken=…"],
 "status":2}                      // null→2(Done)。中間状態(1=Generating)は本バッチ未観測
```

注意：**`imageUrl` / `imageLink` というリテラルフィールドは存在しない**（それは旧 Sydney の形式）。Go 側 `images.go` の汎用 URL 走査は `ImageReferenceUrls` を拾えるため互換性あり。

### 4.3 `suggestedResponses`（提案質問）――格納位置が同じく直感と逆

実測 **11 フレームすべてが bot の Chat メッセージ上のフィールドに格納**されており、引数レベルおよび `type=2` item レベルでは 0 回。ほかに独立した `messageType=Suggestion` メッセージ（`contentOrigin=SuggestionsProviderService`、69 件）がある。

- タイミング：**`isLastUpdate` の約 1.15 秒後、completion の約 0.6 秒前**に、単独の `update` フレームで完全な bot スナップショット＋`sugg[3]` を再配信。
- フィールド：`commandText == text`（クリック時にそのまま送信される文言）、`hiddenText:"DynamicTurnN"`、`suggestionCategory:"DynamicTurnN"`、`author:"user"`(!)、`messageType:"Suggestion"`、`contentOrigin:"SuggestionsProviderService"`。

```json
{"commandText":"ジョークを一つ話してもらえますか？","text":"ジョークを一つ話してもらえますか？","hiddenText":"DynamicTurnN",
 "suggestionCategory":"DynamicTurnN","author":"user","messageType":"Suggestion",
 "offense":"Unknown","contentOrigin":"SuggestionsProviderService","messageId":"<MSG_ID_SUGGESTION>"}
```

---

## 5. `throttling` フレーム完全構造とレート制限予測

### 5.1 2 つの格納場所・2 つの粒度

**① `update` 引数レベル（ターン初期、`type=4` 後約 300ms、12/12 ターンすべてに出現）――カウンタのみ：**

```json
{"throttling":{"maxNumUserMessagesInConversation":600,
               "numUserMessagesInConversation":1,
               "numLongDocSummaryUserMessagesInConversation":0}}
```

**② `type=2` `item.throttling`（ターン終了状態、12/12）――カウンタ ＋ `metering` クォータ表：**

```json
{"maxNumUserMessagesInConversation":600,
 "numUserMessagesInConversation":1,
 "numLongDocSummaryUserMessagesInConversation":0,
 "metering":{
   "LLMOnly":{"remainingAllowance":100},
   "ImageGeneration":{"remainingAllowance":100},
   "GraphicArt":{"remainingAllowance":0},
   "CodeInterpreter":{"remainingAllowance":0},
   "FileReference":{"remainingAllowance":3},
   "WXPAgentMode":{"remainingAllowance":7},
   "...":{"remainingAllowance":0}}}
```

### 5.2 `metering` 能力一覧（2 アカウント実測の和集合、26 項目）

| 能力 | アカウント A (`har1`, Starter/Dogfood) | アカウント B (`har4`, Starter) | 推定される意味 |
|---|---|---|---|
| `LLMOnly` | 100 | 100 | 純粋な LLM 対話クォータ（中核枠） |
| `ImageGeneration` | 100 | 100 | 画像生成回数 |
| `VisualCreator` / `GraphicArt` | 0 | 0 | ビジュアル制作（AAD アカウントで無効、レポート 02 の `ErrorDisallowedAADUser` と整合） |
| `FileReference` | 3 | 3 | ファイル参照 |
| `WXPAgentMode` | 7 | 7 | Agent モードアクション数 |
| `ArtifactGeneration` | — (キーなし) | 3 | アーティファクト生成 |
| `ReasoningModelTurnUsage` | — | 10 | 推論モデルターン数 |
| `ClaudeOpusQuery` | — | **100** | Claude Opus 直接クエリ総枠 |
| `ClaudeOpusQuery75` | — | 75 | サブプール |
| `ClaudeOpusQueryDaily` | — | 40 | 日次クォータ |
| `ClaudeOpusQueryDev` / `HourlyDev` | — | 5 / 2 | 開発段階ロールアウト枠 |
| `ClaudeOpusQueryC1/C2/DailyC1/C2` | — | 0 | 予備プール（未有効化） |
| `CodeInterpreter` / `DeepResearch` / `CopilotTuning` / `DeepWork` / `NotebookCowork` / `ImageAnalysis` / `TenantDataAccess` / `PersonalDataAccess` / `CostQuota` | 0 | 0 | 未付与機能 |

⚠️ 調査メモにあった `conversations`/`precision`/`userSlots` フィールドは**本プロトコルには存在しない**――それらは Bing Chat / Sydney 時代の throttling 構造であり、M365 ChatHub の実体は上記の通りである。

### 5.3 レート制限の事前予測方法

1. **`metering.remainingAllowance==0` の項目 ＝ ハード無効化された機能**（一時的制限ではない）：`GraphicArt`/`VisualCreator=0` であれば画像生成拒否を事前予測できるため試行リクエストを省ける。レポート 02 の Designer 403 指紋と二重の事前チェックになる。
2. **残量はターン単位で配信**：毎回の会話終了時の `type=2` で全表が更新されるため、2API 側でアカウント別のクォータ水位をキャッシュし、`ImageGeneration`/`LLMOnly` が 0 に近づいたら能動的に縮退／アカウント切替できる（上流が HTTP 429 を返さず本文に制限文言を書くため `rateLimited` ヒューリスティックが必要だった背景）。
3. `numUserMessagesInConversation`/`maxNum`(600) は**単一会話内**のターン数のみ反映し、別会話には影響しない。
4. `ClaudeOpusQuery` 系（アカウント B）の存在により、**同一テナント内でもアカウントごとに能力マトリクスが異なる**ことが証明された。metering 表をアカウント能力指紋としてルーティング（Opus 系リクエストを `ClaudeOpusQuery` 残枠ありのアカウントへ振り分け）に活用できる。

---

## 6. `internal/chathub/client.go` との照合：見落としフレーム種別・フィールド一覧

正しく処理済み（HAR で検証完了）：`normalize` の kind 分類（ping/update/result/error/complete）、`emitSnapshot` 前方一致突合、`writeAtCursor` 追記、`patches`→`spokenText`、引数レベル `references`、`offense`/`scores`、`type=2` の `storageMessageId`/`throttling`/`result.message` フォールバック、`finalizeText` 3 分岐、`images.go` の汎用 URL 抽出（`ImageReferenceUrls` 網羅）、`Metrics` 返信。

**見落とし／乖離（影響度順）：**

| # | 問題 | 証拠 | 影響 |
|---|---|---|---|
| G1 | **`conversationTransferToken` の読み取り階層誤り**：`client.go:766` が `update` 引数から読んでいるが、12/12 ターンすべて **`type=2` `item`** にのみ存在 | §2.1 表：引数レベルは 0 回 | `Result.ConversationTransferToken` が常に空。このトークン（base64 `{"type":"FullConversation","conversationId":…}`）は会話移行／継続に利用される見込み |
| G2 | **`suggestedResponses` の読み取り階層誤り**：`client.go:772/:888` が引数レベルと item レベルを探しているが、11/11 フレームすべて **bot メッセージのフィールド** `msg.suggestedResponses` に格納 | §4.3 | 提案質問が一切取得できない（独立 `Suggestion` メッセージ経路も `classifyUpdateMessages` でフィルタされ `suggestions` に入らない） |
| G3 | **メッセージレベル `references` 未解析**：`client.go:812` は引数レベルのみ解析（全体で実引用 10 件のみ）。**933 件の引用はすべて `msg.references`** | §4.1 | Web 検索ターンの citations がほぼ全欠損。DeepLeo メッセージ処理分岐に `m["references"]` のマージ（キー単位で重複排除蓄積）を追加する必要あり |
| G4 | `ReferencesListComplete` マーカーフレーム未消費 | §4.1 | citations 確定／早期 finalize シグナルとして使えるが、未対応の悪影響は小 |
| G5 | `type=2` `item` の `defaultChatName`（会話タイトル＝初回質問）、`firstNewMessageIndex`、`telemetry.startTime`、`result.serviceVersion` 未収集 | §2.4 サンプル | `defaultChatName` は OpenAI API の会話タイトル／命名にそのまま活用可能 |
| G6 | `messageIdsToDelete` 未処理 | §4.2 | UI 層のクリーンアップ専用のため API 用途では無害 |
| G7 | `cursor` フィールド未読（追記決め打ち） | §3.1 | 現状 12/12 が `p=-1` で前提成立。将来 `p>=0`（途中書換）が出た場合に静かに壊れるため防御ログ追加を推奨 |
| G8 | `isLastUpdate` を finalize 前置シグナルに使っていない（`type=2` 待ち） | §3.2 | 動作は正しいが suggestion フレーム後の `type=2` まで約 0.6 秒余計に待機。`isLastUpdate` で早期ストリーム終了可能 |
| G9 | `searchQueries` は `SemanticEvents` で抽出済み（`events.go:22`）✓ だが `contentType=="Code"/"ToolCall"` 分岐は本プロトコルで**一度も出現しない**デッドコード（無害） | §2.3 | — |

**修正優先度：G1 / G2 / G3 が P1**（機能的データ欠損）、G5 が P2、残りは P3。

---

## 7. 付録：完全 1 ターンのフレーム単位リプレイ（`har1#364`、匿名化済み）

```
+   0.12s send ping
+   2.95s send type4 chat(invocationId=0, optionsSets×33, allowedMessageTypes×30)
+   3.26s recv update MSG Progress/EarlyProgress len=5 '処理中…'
+   3.31s recv update THROTTLE msgs=1/600                    ← カウンタフレーム
+   3.86s recv update CURSOR(p=-1) + MSG DeepLeo len=2 'こん' cards[1]
+   3.89s recv update DELTA 'にちは！'
+   3.90s recv update MSG DeepLeo len=6 'こんにちは！お' spoken[3]
+   3.95s recv update DELTA '会いできて嬉しいです。'
+   3.95s recv update MSG DeepLeo len=18 '…何かお手伝い'
+   3.96s recv update DELTA 'できることはありますか？'
+   3.97s recv update MSG DeepLeo len=30 '…🙂' spoken[11]
+   4.11s recv update isLAST MSG len=30 + scores(BotOffense 4.7e-13, dea_violation 5.6e-09)
+   4.11s recv update PATCH replace /<mid>/spokenText ← ""
+   5.26s recv update MSG DeepLeo len=30 + suggestedResponses[3]   ← サジェスト付与
+   5.27s recv update MSG ReferencesListComplete
+   5.90s recv TYPE2 item{conversationId, conversationExpiryTime(+6h), conversationTransferToken,
                          defaultChatName='こんにちは', firstNewMessageIndex=1, messages[user+bot],
                          requestId, result{Success,message=<全文>,serviceVersion}, telemetry,
                          throttling{600カウンタ + metering15項目}, turnState:'Completed'}
+   5.90s recv TYPE3 {"invocationId":"0"}                    ← 空殻、ストリーム終端子
```

## 8. 付録：解析手法の補足

- 解析：`_webSocketMessages[].data` を `\x1e` で SignalR レコードへ分割して JSON パース。ChatHub セッションは URL に `/m365Copilot/Chathub/` を含むことで判別。
- 単調性検証：各 `(session, messageId)` ごとに DeepLeo `text` 長の推移を追跡し、13 セッションで縮小 0 回を確認。
- 2 チャネル重複検証：任意の delta 部分文字列が後続のいずれかの snapshot に必ず含まれることを 3 セッションのリプレイ抽検で確認 ✓。
- 中間成果物 `frames.jsonl` は一時ディレクトリに保存（リポジトリ未登録）。本ドキュメントの全数値は `har1`〜`har6` から再現可能。

---

## 実装チェックリスト

> 本レポートの `client.go` ストリーム解析向け修正項目まとめ（G1〜G9）。詳細は §6 参照。

- [ ] **P1 G1** `conversationTransferToken` を `type=2` `item` 層から読み取る（`update` 引数レベルは 12/12 ターンで空）
- [ ] **P1 G2** `suggestedResponses` を bot メッセージフィールド `msg.suggestedResponses` から読み取る（11/11 フレームでメッセージ側に格納）
- [ ] **P1 G3** DeepLeo メッセージレベルの `msg.references` を解析しキー単位で重複排除蓄積（933 件の実引用がここ、引数レベルは 10 件のみ）
- [ ] **P3 G4** `ReferencesListComplete` マーカーフレームを citations 確定／早期 finalize シグナルとして活用
- [ ] **P2 G5** `type=2` `item` の `defaultChatName`（会話タイトルに転用可）／`firstNewMessageIndex`／`telemetry.startTime`／`result.serviceVersion` を収集
- [ ] **P3 G6** `messageIdsToDelete` 処理（UI クリーンアップ専用のため API 用途では無害）
- [ ] **P3 G7** `cursor.p != -1` 時の防御ログ追加（現状「常に末尾追記」の前提は 12/12 で成立）
- [ ] **P3 G8** `isLastUpdate:true` を finalize 前置シグナルにして早期ストリーム終了（約 0.6 秒短縮）
- [x] 変更不要を確認済み：`emitSnapshot` 前方一致突合／`finalizeText` 3 分岐／`writeAtCursor` 追記／`patches`→`spokenText`／`Metrics` 返信／`images.go` 汎用 URL 抽出
