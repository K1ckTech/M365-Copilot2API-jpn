# M365-Copilot2API 堅牢性／ロバスト性監査レポート

- 監査日：2026-08-07
- 監査対象：`D:\M365-Copilot2API`（M365 Copilot オープンソース API ゲートウェイ、Go）
- 監査範囲：`internal/chathub`、`internal/web`、`internal/auth`、`internal/outbound`、`internal/mcp`、`cmd/server`
- 監査方式：読み取り専用。全コード行精読 ＋ `go build` / `go vet` / `go test` 実測 ＋ 静的並行性解析
- ツールチェーン：`D:\Go\bin\go.exe`（go1.23.0 windows/amd64）

## 1. 実測検証の結論（事実ベース）

| チェック項目 | 結果 |
|---|---|
| `go build ./...` | すべて成功 |
| `go vet ./...` | ロックコピー警告 2 件のみ（L6 参照）。`mcp` パッケージはテストのコンパイル失敗により vet がスキップ |
| `go test ./internal/chathub` | すべて ok |
| `go test ./internal/auth` | すべて ok |
| `go test ./internal/outbound` | すべて ok |
| `go test ./internal/web` | **4 件のテストが失敗**（H1、L2 参照） |
| `go test ./internal/mcp` | **コンパイル失敗**：`client_test.go:26:12: undefined: StartStdio` |
| `go test -race` | **実行不可**：ローカルに gcc/cgo がなく `C compiler "gcc" not found` が発生。本レポートのデータ競合指摘はすべて静的解析による判定であり race 検出の実証は未実施。gcc のある CI 環境での補完実行を推奨 |

`web` パッケージの失敗テスト（再現済み・安定して失敗）：
- `TestCompletionGuardRejectsPendingAndUnsupportedSuccess`、`TestCompletionGuardRejectsUnsupportedSuccess` — コード内に以前から存在するロジックバグであることを確認（H1 参照）
- `TestNamedToolChoiceModeIsStable`、`TestModelToolRouterPromptMarksCompletedResults` — ツールルーターのプロンプトとテスト期待値の不一致。リファクタリングによるデグレードの疑い（L2 参照）

---

## 2. 重大／高リスク

### H1. 完了性ガードの機能不全：未完了のツール呼び出しが無条件に通過する

- **発見内容**：`completionEvidenceAllows()` は「Pending（結果未返却のツール呼び出し）が存在する」場合、失敗キーワードの検出、成功根拠の欠如、さらには応答に「完了しました／デプロイ済み」といった根拠なき主張が含まれるケースを含め、すべての分岐で `true` を返している。中心分岐 `agent_ledger.go:203-211` の `len(l.Pending) > 0` ブロック内で `if hasFailure { return true }`、`if !unsupportedSuccess.MatchString(answer) { return true }`、フォールバック `return true` となっており、3 分岐すべてが常に真でガードが形骸化している。
- **発生条件**：`tool_calls` を含むが対応する `tool` 結果が欠けたリクエストをクライアントが送信した場合、またはモデルがツール実行結果なしに「デプロイ成功／完了」と回答した場合。
- **影響**：実際には実行されていないツール操作をゲートウェイが「成功済み」としてクライアントへ返してしまう。このガードが本来防ぐべき境界外コマンド確認の攻撃面となり、事実誤認や指示偽装につながる。
- **修正案**：Pending が空であり、かつ以下のいずれかを満たす場合のみ `true` を返す：(1) 根拠のある完了証跡が存在する、(2) 応答に明確な「確認できない」旨の表現が含まれる。Pending が空でない場合は一律 `false` を返す。
- **該当箇所**：`internal/web/agent_ledger.go:190-222`（中核ロジック 203-211）、`internal/web/agent_ledger_test.go`（対応テスト）

### H2. SSE 長時間接続の書き込み経路にバックプレッシャーとキャンセルがない：クライアント切断後も goroutine と上流 WebSocket が残留する

- **発見内容**：すべてのストリーミング書き込みが `fmt.Fprintf(w, ...)` ＋ `Flush()` で実装されており、戻り値の error が破棄されている。また `main.go:34` でストリーミング対応のため `http.Server.WriteTimeout` が 0 に設定されている。これにより切断済み・停滞したクライアントへの書き込みが**無期限にブロック**し得るうえ、`r.Context().Done()` のチェックも一切ない。
- **発生条件**：SSE クライアントがストリーム途中で切断するか、読み取りを停止（ハーフクローズや TCP 受信バッファ満杯）したタイミングでデータ送信が発生した場合。
- **影響**：書き込みブロックにより `onDelta` コールバックが停止 → ChatHub 読み取りループが停止 → handler が終了できず `defer conn.Close()`（`chathub/client.go:179`）が実行されない。**異常クライアント 1 件につき goroutine 1 つ＋上流 WebSocket 1 本が宙吊り**となる。高負荷時に fd やメモリを枯渇させ、さらに全体に recover がない（L1 参照）ため任意の箇所での panic でプロセス全体がクラッシュする。
- **修正案**：(1) 毎回の書き込み前後で `r.Context().Done()` を確認し終了していれば即リターン；(2) SSE 接続に個別の書き込みタイムアウト／ハートビート切断機構を設け `WriteTimeout: 0` の無制限ウィンドウを相殺；(3) 書き込みエラー時は即座に handler を中断。
- **該当箇所**：`internal/web/server.go:952-970`、`internal/web/server.go:1134-1147`、`internal/web/tool_response.go:85-89`、`internal/web/protocol_handlers.go:59-64`、`cmd/server/main.go:28-36`

### H3. 添付ファイルアップロードに個数・総量上限がない：1 リクエストで GB 級のメモリ消費および任意 URL へのサーバー側リクエスト（SSRF）が可能

- **発見内容**：
  - `uploadAttachments()` は `type=image` かつ `data:` 以外の添付ごとに**リモート URL から 1 件ずつダウンロード**し（`chathub/client.go:429-447`、1 枚上限 10MiB）、base64 エンコード（約 1.37 倍）後に multipart 全体と併せてメモリに常駐させる（`client.go:460-466`）。1 枚あたりピーク約 25MiB を消費し、かつ直列処理される。
  - 添付個数に上限がない：`server.go:817` で messages から抽出した画像（`internal/web/multimodal.go:20-73`）とリクエスト付属の `attachments` 配列のいずれも `len()` 制限がない。
  - `/api/chat`（`server.go:616`）と `/api/chat/stream`（`stream.go:20`）には `http.MaxBytesReader` すらない。10MiB の body 上限（`server.go:776-777`）は JSON 本体しか制約せず、data URL 以外のリモートダウンロード総量を防げない。
  - URL をそのまま `http.NewRequestWithContext` の GET に渡しており（`client.go:430-434`）、スキーム制限もないため SSRF の攻撃面となる。
- **発生条件**：API キーを持つ呼び出し元が数十件の画像 URL 添付や、内部ネットワーク向け URL を送信した場合。
- **影響**：数十枚 × 25MiB ≒ 1 リクエストで GB 近いメモリ消費となり、少数の同時リクエストで OOM に陥る。また任意の URL にサーバー側からアクセスさせることで内部サービスの探索が可能。
- **修正案**：(1) 添付総数（例：10 件以下）と 1 枚あたり・合計バイト数の上限を設定；(2) URL スキームを http/https に限定しダウンロードタイムアウトを設ける；(3) `/api/*` 全体に `http.MaxBytesReader` を適用。
- **該当箇所**：`internal/chathub/client.go:421-545`（429-447 リモートダウンロード、460-466 メモリ multipart）、`internal/web/server.go:616`、`internal/web/stream.go:20`、`internal/web/multimodal.go:20-73`、`internal/web/server.go:776-777`

### H4. トークン期限切れ直前の同時リフレッシュによる「サンダリングハード」：リフレッシュトークンのローテーションで大量の 502 と誤った期限切れマークが発生

- **発見内容**：`Store.EnsureValid()`（`internal/auth/cache.go:203-251`）はトークン期限間際に**アカウント単位の singleflight マージを行っていない**。同時リクエストが各自 `Refresh()`（`cache.go:224`）を呼んでリフレッシュトークンを交換しようとするが、AAD のリフレッシュトークンは 1 回しか交換できないため、失敗したリクエストがアカウントを `expired` としてディスクに保存してしまう（`cache.go:226-236`）。
- **発生条件**：アカウントのトークンが 30 秒の事前更新ウィンドウに入った瞬間に複数の同時リクエストが到着した場合。
- **影響**：同時リフレッシュのうち 1 件のみ成功し、残りは `invalid_grant` → `502` となる。しかも失敗側がアカウントを `expired` で永続化してしまう。高負荷時に周期的な大量 502 が発生する。
- **修正案**：(1) アカウント ID ごとに進行中のリフレッシュをマージ（`sync.Map`＋共有結果チャネルまたは条件変数）；(2) リフレッシュ失敗時は即座に `expired` を書き込まず、短いリトライまたは既存の有効トークンを再利用する。
- **該当箇所**：`internal/auth/cache.go:203-251`

---

## 3. 中リスク

### M1. mcp パッケージのデータ競合と goroutine リーク（現在は未マウントのデッドコードだが、有効化すると即発生）

- **発見内容**：`internal/mcp` の `HandleSSE`/`HandleMessage`/`NewClient`/`ToolCallQueue` はどこからも呼ばれていない（`internal/web` 全体で `mcp/` 参照なし、コメント記載の `/v1/mcp/*` も未登録）。ただしパッケージ内には以下の問題がある：
  - `sess.provider` の書き込み（`mcp/server.go:226-268`）と読み取り（`mcp/server.go:194-199`）に同期がなくデータ競合。
  - `readSSE` goroutine 終了時に `c.connected = false` を直接書き込んでおり（`mcp/client.go:116`）、`Connect()`（`client.go:94`）や `Close()`（`client.go:253-256`）とロック外で競合。また `Close()` はフラグを立てるだけで **`bufio.Scanner` で `body` を読み取りブロック中の goroutine を中断できず**（`client.go:114-132`）、HTTP 接続にも全体タイムアウトがないため接続が永久リークする。
  - `ToolCallQueue.Dequeue`（`mcp/queue.go:58-76`）がロック保持中に無名 goroutine で `q.cond.Wait()` を実行している。`ctx.Done()` が先に到達すると `defer q.mu.Unlock()` が**すでにアンロック済みのミューテックスを再 Unlock して panic（"sync: unlock of unlocked mutex"）**を起こし、待機 goroutine も永久に宙吊りとなる。
- **発生条件**：`/v1/mcp/*` をマウントして MCP クライアントを接続した後、切断や ctx キャンセルなどの通常操作で発生。
- **影響**：プロセス全体の panic、接続および goroutine の累積リーク。
- **修正案**：(1) 有効化前に provider をロックまたはアトミックポインタで保護；(2) `readSSE` を外部からクローズ可能な読み取りへ改修（`http.Client.CloseIdleConnections` または context 対応 body）；(3) `Dequeue` を標準的なロック保持下の `cond.Wait` パターンに書き換え、goroutine 内での `Wait` を禁止。
- **該当箇所**：`internal/mcp/server.go:108-153`（未登録マウント点）、`internal/mcp/server.go:194-199` vs `226-268`、`internal/mcp/client.go:114-132`、`internal/mcp/client.go:250-258`、`internal/mcp/queue.go:58-76`

### M2. すべての永続ストアが非アトミックな「直接上書き書き込み」を採用

- **発見内容**：全ストアの保存処理が `os.WriteFile` で対象ファイルを直接上書きしており、一時ファイル＋`os.Rename` によるアトミック置換を行っていない。
- **発生条件**：書き込み途中でプロセスが強制終了（`kill -9`）・クラッシュした場合、またはディスク容量不足・電源断。
- **影響**：`accounts.json` / `sessions.json` / `api-keys.json` 等が途中で破損し、次回起動時に `json.Unmarshal` の失敗が静かに無視され（一部ストアは空オブジェクトを返す）、アカウントプール・セッション・API キーがすべて消失して再ログインが必要になる。
- **修正案**：「一時ファイル書き込み＋rename」のアトミック永続化ヘルパーに統一する。
- **該当箇所**：`internal/auth/cache.go:96-101`、`internal/web/sessions.go:41-45`、`internal/web/sessions.go:118-122`、`internal/web/session_resolver.go:96-102`、`internal/web/conversation_manager.go:94-101`、`internal/web/keys.go:44-53`、`internal/web/debug.go:95`

### M3. ロック内でのディスク I/O：同時リクエストがディスク遅延で直列化される

- **発見内容**：複数のグローバルロック／エントリロックのクリティカルセクション内でファイル全体のディスク書き込みを直接実行している。
- **発生条件**：高並行リクエストが同一アカウント／セッションへ集中した場合や、ディスク遅延が上昇した場合。
- **影響**：ディスク遅延がリクエスト経路に直接直列化されてスループットが張り付き、複数ストアのロック待ちが重なって全体レイテンシが悪化する。
- **修正案**：永続化をクリティカルセクション外へ逃がす（メモリ更新を即返却し、バックグラウンドでバッチ／定期 flush するか、エントリ別ファイル化）。
- **該当箇所**：`internal/web/session_resolver.go:234`、`268`、`311`、`428`、`463`（`saveLocked`）、`internal/web/conversation_manager.go:114`、`218`、`internal/web/sessions.go:144`、`internal/web/keys.go:125`

### M4. sessionResolver に容量上限がなく、フォールバック時に全件類似度スキャンを実行

- **発見内容**：`sessionResolver.sessions` は 2 時間の TTL による失効のみで**件数上限がない**（`session_resolver.go:118-125`）。`Resolve` で完全一致しなかった場合、ロックを保持したまま**全セッション**に対して履歴全体を逐次 tokenize して Jaccard 類似度を計算する（`session_resolver.go:165-187`、`289-324`）。
- **発生条件**：長期稼働により数百〜数千件のセッションが蓄積した状態での曖昧コンテキストリクエスト。
- **影響**：非ストリーミングリクエストごとに O(セッション数 × 履歴メッセージ数) の CPU 走査＋巨大ファイル書き込みが発生し、CPU 型 DoS の要因となる。
- **修正案**：(1) セッション件数および総バイト数に上限を設ける；(2) `ipFingerprint` と完全一致指紋でバケット索引を作成し、同一バケット内のみで類似度計算を行う。
- **該当箇所**：`internal/web/session_resolver.go:118-125`、`165-187`、`289-324`

### M5. conversationCleanup がロックなしで connectionManager ポインタを差し替えている

- **発見内容**：`conversations.go:49` で `s.connectionManager = openConversationManager()` によりフィールドポインタを直接上書きしているが、並行リクエスト側が同じフィールドをロックなしで読み書きしている（例：`server.go:1319`）。
- **発生条件**：設定変更による再構築と並行リクエストのアクセスが重なった場合。
- **影響**：実際のデータ競合（ポインタ書き込みと並行読み取り）が発生し、まれに中途半端な状態を読み取る可能性がある。
- **修正案**：`atomic.Value` を使うか、初期化後にポインタを差し替えない設計に変更する。
- **該当箇所**：`internal/web/conversations.go:49`、`internal/web/server.go:1319`

### M6. `/v1/*` debug ミドルウェアがリクエスト／レスポンス全文を記録：マスク不十分かつログが無制限に増大

- **発見内容**：debug ミドルウェアはすべての `/v1/` リクエストの全文（最大 10MiB）をバッファリングして永続化する（`debug.go:169-189`）。`redactBody`（`debug.go:46-59`）は**トップレベル**の `api_key/access_token/authorization` のみを置換するため、レスポンスボディやツール引数、`data:` URL などネストされた機密情報がそのまま保存される。またログファイル（デフォルト `debug-logs.jsonl`）は `O_APPEND` で際限なく追記される（`debug.go:95-99`）。
- **発生条件**：debug を有効にして `/v1/*` トラフィックが発生した場合。
- **影響**：機密情報（トークン参照、会話本文、ツール機密値）の永続的な漏洩と、ディスク容量枯渇。
- **修正案**：(1) デフォルト無効化；(2) キャプチャバイト数の上限設定；(3) 再帰的ディープマスク；(4) ログローテーション（直近 N 件のみ保持）。
- **該当箇所**：`internal/web/debug.go:46-59`、`95-99`、`169-189`

### M7. graceful shutdown が未実装

- **発見内容**：`cmd/server/main.go:28-36` で `log.Fatal(server.ListenAndServe())` を直接呼んでおり、`Shutdown` やシグナルハンドリングがない。`StartAutoCleanup`（`auto_cleanup.go:47-52`）も無限の `for + sleep` で停止チャネルを持たない。
- **発生条件**：Ctrl+C、デプロイ時の再起動、プロセス終了全般。
- **影響**：すべての長時間接続が強制切断され、書き込み中ファイルの破損（M2 と相乗）や浮遊 goroutine が生じる。
- **修正案**：`signal.NotifyContext` ＋ `srv.Shutdown(ctx)` の導入、およびクリーンアップループへの停止シグナル追加。
- **該当箇所**：`cmd/server/main.go:28-36`、`internal/web/auto_cleanup.go:47-52`

---

## 4. 低リスク／参考指摘

### L1. コードベース全体に recover が一切ない
- **発見内容**：リポジトリ全体で `panic(`/`recover()` の記述がない。handler 内の予期せぬ panic（例：`protocol_handlers.go:106` の `tc["index"].(float64)` のような型アサーションが上流フィールド欠損で失敗した場合）がプロセス全体を即座にクラッシュさせ、全接続が切断される。
- **修正案**：`http.ServeMux` の外側に recover ミドルウェアを配置し、500 応答へ変換してスタックトレースをログ記録する。
- **該当箇所**：コードベース全体。典型的な高リスク箇所は `internal/web/protocol_handlers.go:106`、`internal/web/server.go` の全 handler

### L2. ツールルーターのプロンプトデグレード：テスト 2 件が安定して失敗
- **発見内容**：`TestNamedToolChoiceModeIsStable` と `TestModelToolRouterPromptMarksCompletedResults` が失敗しており、`model_tool_router` が生成するプロンプトとテスト期待値が食い違っている。
- **影響**：テストの陳腐化か機能デグレードかの確認が必要。デグレードであればツールルーティング品質が低下する。
- **修正案**：テスト期待値と `model_tool_router.go` の実出力を照合し、正とすべき仕様を確定して統一する。
- **該当箇所**：`internal/web/model_tool_router.go` と対応テスト

### L3. settings / deployments シングルトンの無ロック初期化
- **発見内容**：`settings.go:104-114`、`deployments.go:43-58` のグローバルシングルトンは「初回同時アクセス」時に理論上のデータ競合がある。現行本番経路は起動時にシングルスレッドで初期化されるため実害は回避されている。
- **修正案**：`sync.Once` またはパッケージ初期化へ変更する。
- **該当箇所**：`internal/web/settings.go:104-114`、`internal/web/deployments.go:43-58`

### L4. Cloudflare デプロイ要求で `http.DefaultClient` を直接使用
- **発見内容**：`deployments.go:170`、`186` が外部デプロイ API 呼び出しに `http.DefaultClient` をそのまま使っており、タイムアウトも専用 Transport もない。
- **修正案**：タイムアウトと接続プール上限を設定した専用クライアントに置き換える。
- **該当箇所**：`internal/web/deployments.go:170`、`186`

### L5. `ValidateSettings` のエラーが破棄されている
- **発見内容**：`settings.go:112` で `_ = validateSettings(s.v)` となっており、ディスク上の設定が不正でも静かにデフォルト値へフォールバックしてしまい運用者が気づけない。
- **修正案**：起動時に明確な警告ログを出すか、起動を拒否する。
- **該当箇所**：`internal/web/settings.go:112`

### L6. `GetStats` が「ロックを含む構造体の値コピー」を返している（`go vet` で警告済み）
- **発見内容**：`go vet` が `return copies lock value` を報告している。`cache_stats.go:85`、`conversations.go:105` で `sync.Mutex` を含む構造体を値返ししている。
- **影響**：コピーされたロックは元のロックと別物になるため、呼び出し側がロック操作すると「ロックしたつもりが保護されていない」状態になる。現行の呼び出し側はフィールド読み取りのみのため実害は小さい。
- **修正案**：ポインタを返すか、値コピー時にミューテックスを含まないスナップショット構造体を返す。
- **該当箇所**：`internal/web/cache_stats.go:82-86`、`internal/web/conversations.go:102-105`

---

## 修正状況（2026-08-07 第 2 弾修正後）

- **[修正済み] H4（トークンリフレッシュのサンダリングハード）**：`internal/auth/cache.go` の `refreshInflight` でアカウント単位の singleflight マージを実装し、失敗時に即座に `expired` を永続化しないように改善（待機側は共有チャネルでブロック）。
- **[修正済み] H2（SSE 書き込みバックプレッシャー／宙吊り）**：`writeSSE`/`sseWriteFrame`/`sseDataRaw`/`sseSafeRaw`（`stream.go`/`protocol_response.go`）へ統一し、全ストリーミング書き込み経路で書き込み前の `r.Context().Err()` チェック・書き込み後のエラーチェックと handler 中断を実施。毎回 30 秒の write deadline を設定（`WriteTimeout: 0` を補完）。`server.go` の `emitText`/`writeChunk`/`connected`/`DONE`/エラーフレームすべてを安全書き込みに移行。
- **[修正済み] H3（添付ファイル）**：SSRF 検証（`chathub/ssrf.go`）＋ `maxAttachments = 10` ＋ `/api/chat`、`/api/chat/stream` の 10MiB body 制限を追加。
- **[修正済み] M1（mcp 競合／リーク）**：provider へのロック追加、`Dequeue` のポーリング化、stdlib インターフェース化、`Close`/`setConnected` のアトミック化。
- **[修正済み] M2（アトミック書き込み）**：`internal/web/atomicfile.go` の一時ファイル＋rename を導入し、auth cache / sessions / session_resolver / conversation_manager / keys / debug すべてに適用。
- **[修正済み] M3（ロック内ディスク書き込み）**：`internal/web/persist.go` のスロットル永続化（`markDirty`/`flushPending`/`flushNowBlocking`）を導入し、apiKeys / sessionResolver / conversationManager / sessionStores / usageLog すべてを登録。usageLog は順序保持バッチ追記に対応。
- **[修正済み] M4（sessionResolver フォールバックスキャン）**：`maxSessions` 1000 の LRU 上限＋`evictLocked` を追加。
- **[修正済み] M5（conversationCleanup の無ロック差し替え）**：`conversations.go` をロック内の `SetMode()` に変更し、manager ポインタの差し替えを廃止。
- **[修正済み] M6（debug ミドルウェア）**：再帰的ディープマスク（16 種の機密キー）、リクエストキャプチャ上限 256KiB、メモリ上 500 件のリングバッファ化。
- **[修正済み] M7（graceful shutdown 未実装）**：`main.go` に `signal.NotifyContext` ＋ `srv.Shutdown` ＋ `StopPersistLoop` ＋ `StartAutoCleanup` 停止チャネルを追加。
- **[修正済み] L1（recover なし）**：`internal/web/recover.go` に `recoverPanics` ミドルウェア＋ストリーミングヘッダー追跡を追加。
- **[修正済み] L2（ツールルータープロンプトのデグレード）**：`model_tool_router.go` の MODE 大文字化＋マルチターン完了証跡制約を修正し、失敗 2 件を含む `web` 全テストが通過。
- **[修正済み] L3（シングルトン無ロック初期化）**：`openDeployments`/`openSettingsStore` を `sync.OnceValue` に変更。
- **[修正済み] L4（DefaultClient）**：30 秒タイムアウト付きの専用 `deploymentHTTPClient` に 3 箇所すべてを置換。
- **[修正済み] L5（ValidateSettings エラー破棄）**：起動時バリデーション失敗をログ出力するように変更。
- **[修正済み] L6（GetStats のロックコピー）**：`cache_stats.go` が不変スナップショットを返すように修正し、`go vet` の lock copy 警告を解消。

**検証クローズの注意（継続事項）**：ローカル環境に gcc がないため `go test -race` は未実行。gcc を備えた CI 環境で `CGO_ENABLED=1 go test -race ./internal/...` を補完実行することを推奨。

## 優先対応順と今後の推奨事項

「可用性 × 発生確率 × 修正コスト」に基づく総合優先度：

1. **H4** トークン同時リフレッシュのサンダリングハード（周期的な大量 502、修正が小さく効果が最大）
2. **H2** SSE 書き込み経路の宙吊り（接続／goroutine リーク、書き込みタイムアウトと ctx チェックが必要）
3. **H3** 添付メモリ／SSRF 増幅（セキュリティ＋OOM の攻撃面、変更は `uploadAttachments` と入口制限に集中）
4. **H1** ツール完了ガード不全（既存テストで再現済み、明確な受け入れ基準あり）
5. **M2** 非アトミック永続化（ファイル破損 1 回で状態消失）

**検証クローズの注意**：ローカルに C コンパイラがなく `go test -race` を実行できていないため、すべてのデータ競合（H4、M1、M3、M5、L3）は静的判定である。gcc のある CI／コンテナ環境で以下を実行することを推奨する：
```
CGO_ENABLED=1 go test -race ./internal/...
```
また事前に `internal/mcp/client_test.go:26` の `StartStdio` 未定義コンパイルエラーを修正し、`mcp` パッケージをテスト可能な状態にしておくこと。
