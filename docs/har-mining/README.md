# HAR リバースエンジニアリング調査レポート（匿名化済み）

本ディレクトリには 9 件の解析レポートを収録しています。レポート 01〜08 は本番トラフィックのパケットキャプチャ（HAR）に基づく M365 Copilot Web のリバースエンジニアリング結果であり、データソースは 2026-08-05〜2026-08-23 に記録した 6 件の HAR ファイル（約 2,225 エントリ、903 フレームの ChatHub WebSocket メッセージ）です。通常チャット、一時セッション、パーソナライズ設定、画像生成、クォータ制限到達などのシナリオを網羅しています。レポート 09 は HAR ベースではなく、本番ゲートウェイ上で 3 つの実エージェント（opencode / codex / claude-code）を用いて実測したものであり、ツール呼び出しの 2 モード間の実用性差異を記録しています。

すべてのレポートは匿名化処理済みです。アカウントメールアドレス、OID/TID、セッションおよび会話 ID、`access_token`/JWT、`fileToken`、デバイス指紋などは一律プレースホルダーに置換しています（対応表は末尾を参照）。エンドポイント URL、パラメータ名、JSON 構造、時系列データ、フレーム種別および技術的結論はそのまま保持しています。

## レポート一覧

| # | ファイル | 一言サマリー | 主な関連コード |
|---|---|---|---|
| 01 | [01-ws-protocol-payload.md](01-ws-protocol-payload.md) | ChatHub WS アップグレードパラメータ全表 ＋ `BuildWSURL` JS 復元 ＋ `chatPayload` フィールド単位 diff、P0〜P2 の改善提案 13 件 | `internal/chathub/client.go` |
| 02 | [02-hidden-endpoints.md](02-hidden-endpoints.md) | substrate / graph / designer の 3 ドメイン全業務エンドポイント列挙（P0〜P2 計 30 件の価値分類）、画像生成の完全呼び出しチェーンを含む | `client.go`、`internal/web/images.go` |
| 03 | [03-auth-trouter.md](03-auth-trouter.md) | OAuth broker / FOCI / トークン更新の実測法則 ＋ Trouter v4 プロトコル、`auth` モジュール改善リスト 10 件 | `internal/auth/*`、`pkce_auth_gateway.py` |
| 04 | [04-memory-personalization.md](04-memory-personalization.md) | 一時セッション唯一のスイッチ `disableMemory` の実証 ＋ パーソナライズ 3 層スイッチモデル ＋ メモリ管理 API 設計案 | `client.go`（`disableMemory`）、`internal/web/server.go` |
| 05 | [05-streaming-frames.md](05-streaming-frames.md) | 903 フレームのストリーミング応答解剖：snapshot/delta 冗長 2 チャネルの意味論 ＋ 引用の格納位置 ＋ G1〜G9 見落としフレーム一覧 | `client.go`（`emitSnapshot`/`finalizeText`）、`events.go` |
| 06 | [06-timing-performance.md](06-timing-performance.md) | 13 回のチャットにおける段階別遅延ベースライン ＋ `connpool` デッドコードバグの発見 ＋ パフォーマンス最適化 6 件 | `internal/chathub/connpool.go` |
| 07 | [07-errors-risk.md](07-errors-risk.md) | リスク制御の 3 段階モデル（metering ソフト拒否 → 機能終了コード → ハード BAN）＋ エラーコード全貌 ＋ アカウント健全性の予兆指標 | `internal/web/errors.go`、`agent_ledger.go` |
| 08 | [08-telemetry-fingerprint.md](08-telemetry-fingerprint.md) | テレメトリ 3 系統ストリーム／指紋チェーン／variants 動的派生 ＋ Go クライアント擬似度スコアカード ＋ 最小限の擬似度向上リスト | `client.go`（`variants`）、`plugins.go` |
| 09 | [09-tool-planning-modes.md](09-tool-planning-modes.md) | ツール呼び出し `router`/`native` 2 モードの実測比較：`router` は実用可、`native` は上流がクライアントプラグインを受理しないため利用不可 | `tool_planning.go`、`tools.go` |

## 推奨される読み進め方

依存関係に沿った推奨順は **01 → 05 → 04 → 03 → 02 → 06 → 07 → 08** です：
まず「どう接続し何を送るか」（01）、次に「どう応答を読むか」（05）、続いてセッションモデル（04）、ログイン状態維持（03）、周辺エンドポイント全体像（02）、性能（06）、リスク制御（07）、最後に擬似度対策（08、前述の全結論に依存）の順に読むと理解しやすくなります。

目的別のショートカット：

- チャット主経路の疎通のみ知りたい場合：01 → 05
- 認証／アカウントプール運用：03 → 07
- 擬似度向上・検知対策：08 → 07 → 01 §2
- 機能拡張ポイント（画像生成／メモリ／アップロード）：02 → 04

## コードベースとの対応

- `internal/chathub/client.go` — WS 主経路の中核：`BuildWSURLWithOptions` / `chatPayload` / `Metrics` / `emitSnapshot` / `finalizeText`。01 / 04 / 05 / 07 / 08 の 5 レポートの直接的な照合対象
- `internal/chathub/connpool.go` — コネクションプール。レポート 06 で `returnConn` デッドコードバグを発見し修正案を提示
- `internal/chathub/events.go`、`images.go` — ストリーム内イベント抽出および画像生成 URL の取得（05）
- `internal/auth/config.go`、`cache.go`、`token.go` — OAuth スコープ選択、トークンキャッシュおよびリフレッシュ（03）
- `pkce_auth_gateway.py`（リポジトリルート）— PKCE ログインゲートウェイ（03 §5、07 §5.2）
- `internal/web/errors.go`、`agent_ledger.go` — フェイルオーバーおよびアカウント台帳。レポート 07 の `ParseMetering` の実装箇所
- `internal/web/plugins.go`、`m365cloud.go`、`server.go` — UA およびクライアント指紋のハードコード箇所（08）

## 匿名化プレースホルダー一覧

| プレースホルダー | 意味 |
|---|---|
| `<USER_A_OID>` / `<USER_B_OID>` | キャプチャに使用した 2 アカウントのユーザー OID |
| `<TENANT_ID>` | 両アカウントが共有するテナント ID |
| `<SESSION_ID_A>` / `<SESSION_ID_B>` | ページレベルの `X-SessionId`（アカウント A/B それぞれ 1 つ）。`_HEX` サフィックスはハイフン除去形式 |
| `<CONVERSATION_ID_A1>` / `<CONVERSATION_ID_A2>` / `<CONVERSATION_ID_B>` | クライアント側で生成し再利用した `ConversationId` |
| `<REQ_ID_1>` 〜 `<REQ_ID_5>`、`<REQ_ID_RECONNECT>` | リクエストレベルの `chatsessionid`（4 値一体）。`RECONNECT` は切断再接続時に再利用したもの |
| `<REDACTED_TOKEN>` | `access_token`/JWT/`fileToken` 等の認証情報文字列（長さなどのメタ情報は本文に保持） |
| `<MAILBOX_ITEM_ID>` | `CustomInstructions` の Exchange メールボックス `ItemId` 主キー |
| `<TOKEN_PREFIX>` | Designer `fileToken` デコード構造内の `TokenPrefix` GUID |
| その他の `<...>` | 各レポート内で単発出現するメッセージ ID、ポーリング ID、デバイス指紋、ハッシュなど |

補足：本文中に匿名化せず残している GUID は、Microsoft 公開のファーストパーティアプリ ID（M365 Copilot Web の client id `c0ab8ce9-…`、M365 ポータル SPA `4765445b-…`、Graph リソース `00000003-0000-c000-…` など）であり、公開定数であって特定のアカウントやテナントの識別情報ではありません。
