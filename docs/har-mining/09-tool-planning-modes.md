# 09 ツール呼び出し 2 モード比較：router は実用可能、native は成立せず

本レポートは `toolPlanningMode` の 2 つの設定値における実測差異を記録したものです。結論はコードからの推測ではなく、2026-10-03〜10-06 にかけて 3 つの実エージェント（opencode / codex / claude-code）を用いて本番ゲートウェイ上で実施した E2E テストに基づいています。

## 結論

| モード | ツール呼び出し | ツールラウンド時の前置き発言 | 結論 |
|---|---|---|---|
| `router`（デフォルト） | 利用可能 | なし | **デフォルト維持** |
| `native` | 機能しない | あり | 本デプロイ環境では利用不可 |

## 実測データ

`native` モードでは 3 つのエージェントすべてでツール呼び出しが**完全に空**となり、モデルはツールが利用できないと明示的に返答しました：

```json
{"type":"event","t":11914,"event":{"type":"message.part.updated",
  "properties":{"part":{"type":"text",
    "text":"I can\u2019t call `get_weather` because that tool isn\u2019t available in this chat"}}}}
```

3 つのエージェントのセッションディレクトリに対象ファイルは一切生成されず、`trace.jsonl` 内の `tool_use` イベント数も 0 でした。

## 決定的な根拠

**1. M365 はクライアント側でインライン宣言した API プラグインを受理しない。**

ゲートウェイはクライアントツールを plugins として送信しています（`internal/chathub/tools.go:clientPlugins`）。3 パターンの実験を行いましたが、いずれも同じ「ツール不可」が返りました：

| 実験 | 変数 | 結果 |
|---|---|---|
| ベースライン | `{"Id":name,"Source":"API",...}` | ツール不可 |
| MCP プラグイン無効化 | インライン API プラグインのみ残し `mcp-gateway` を除去 | ツール不可 |
| HAR 観測フィールド追加 | `IsThirdPartyPluginSource` / `IsGraphConnectorPluginType` を追加 | ツール不可 |

これにより「フォーマット不正」や「MCP プラグインによる干渉」の可能性は排除され、上流自体がクライアント独自のカスタムプラグインを受け付けていないことが示されました。

**2. HAR 内にクライアント独自ツールが呼び出された実例が 1 件も存在しない。**

`02-hidden-endpoints.md` に記載された `TriggerPlugin` / `HintInvocation` / `ResumePluginAuth` 等のフレーム種別は `allowedMessageTypes` 列挙に由来するものであり、「出現し得る候補一覧」であって実際にキャプチャされたフレームではありません。6 つの HAR を全文検索しても `TriggerPlugin` のヒット数は **0 件** でした。

唯一実証されているプラグインは組み込みのものです：

```json
"plugins":[{"id":"BingWebSearch","source":"BuiltIn",
            "isThirdPartyPluginSource":false,"isGraphConnectorPluginType":false}]
```

これは **BuiltIn** であり、`Source:"API"` のクライアントプラグインは HAR に一度も出現していません。

**3. `clientPlugins` の `Source:"API"` 分岐にプロトコル上の裏付けがない。**

`docs/har-mining/01-ws-protocol-payload.md` §5.6 (F13) に記録されているプラグインのデフォルト値は `BingWebSearch` のみです。API ソース型プラグインのフィールド形式、コールバック方式、結果の書き戻しフォーマットはいずれも既存の HAR 証拠では空白のままです。

## なぜ `router` モードは動作するのか

`router` は上流からのツール呼び出し発行に依存しません。ゲートウェイ自身がルーティング用のモデル呼び出しを実行し、テキストからツール実行判断を解析して `tool_calls` をクライアントへ直接返却し、クライアント側で実行させます。閉ループが完全にローカル側で完結するため安定して動作します。

その代償として、このルーティング呼び出しはツール判断のみを出力し本文テキストを含みません。これが issue #102 で報告された「ツール実行ターンで何も発言しない」現象の原因でした。

### プロンプトで改善できるか

部分的には可能ですが、根本解決にはなりません。router モードのツールプロトコルプロンプトに「ツール呼び出しの前に一言意図を述べる」旨を追加したところ、モデルは実際に意図を出力するようになりました：

```
codex:    "I'll create `note.txt` in the current workspace, then list the directory to verify it."
claude-code: "現在の作業ディレクトリに `note.txt` を作成し、その後 `dir` を実行してファイルの存在を確認します。"
```

ただし以前はこの前置きテキストがフェンスバッファリング処理によって飲み込まれたり順序が乱れたりしており、それが issue #102 の真因でした（`a661371` / `6215351` で修正済み）。したがって「発言しないように見えた」のはプロンプトとフェンスバッファリングの 2 つの問題が重なっていたためであり、後者を修正して初めて前者の効果が現れました。

## コミュニティ向け案内

お使いの環境で `native` モードが機能しない（ツールが一切呼ばれずモデルが「ツール不可」と返答する）場合は、`router` へ戻してください：

```json
{ "toolPlanningMode": "router" }
```

または `POST /api/admin/settings` から変更できます。この設定は再起動不要でホットリロードされます。

`native` を実際に機能させるには、まず上流プロトコルの証拠を補完する必要があります：

1. カスタムツールの呼び出しに成功している実クライアントの HAR（`Source:"API"` プラグインの完全なライフサイクル：宣言 → 呼び出し → 引数増分 → 結果返却を採取できるもの）
2. または、ゲートウェイの MCP エンドポイントを M365 クラウドから到達可能なアドレスへ公開し、上流から実際にコールバックできるようにすること（現行ゲートウェイが通知する `http://<host>/v1/mcp/sse` はローカルアドレスであり、M365 サーバーから到達不可）

これら 2 点のいずれかが成立するまで、`native` は未検証の仮説パスにとどまります。

## 関連コード

- `internal/web/tool_planning.go` — モード選択
- `internal/web/server.go` — router 分岐（`planningMode == "router" && body.Stream`）、native 分岐（`buildAnswerRequest` で `req.Tools` を透過渡し）
- `internal/chathub/tools.go` — `clientPlugins`、plugins 送信
- `internal/chathub/tool_protocol.go` — フェンスプロトコルプロンプト
- `internal/web/fence_stream.go` — フェンスバッファリングと順序制御（issue #102 修正）

## 再現手順

`tests/agents/harness/` に実エージェント用ハーネスがあります：

```powershell
$env:M365_API_KEY = '<key>'

# 3 エージェント並列で同一プロンプトを実行
.\invoke.ps1 -Agent opencode,codex,claude-code -Prompt 'Create note.txt, run dir, then tell me what you did.'

# native に切り替えて再実行し、tool_use イベント数を比較
.\invoke.ps1 -Agent claude-code -Prompt 'Create note.txt and run dir'
```

各セッションディレクトリ内の `trace.jsonl` に全イベントとミリ秒タイムスタンプが記録されます。`api-key.txt` はリポジトリに含まれません（`.gitignore` 参照）。
