# M365-Copilot2API パフォーマンス監査レポート

> 監査日：2026-08-07
> 監査方式：読み取り専用コードレビュー。修正ステータスはコミット `b428075` 時点（第 1 弾クイックウィン修正）。

## Top1. リクエストごとに 5〜7 回の同期的な全体ディスク書き込みとグローバルロック保持（一部修正済み）

- **箇所**：`internal/auth/keys.go:117`、`internal/web/session_resolver.go:234/268/428`、`internal/web/conversation_manager.go:114`、`internal/web/usage.go:83`、`internal/web/sessions.go:144/158`
- **問題**：リクエストごとに JSON ストレージファイルの全体 marshal とディスク書き込みを複数回実行しており、それらがすべてグローバルロックのクリティカルセクション内で発生している。ディスク遅延がそのままリクエスト経路に直列化され、スループットが頭打ちになり、複数キー間でも互いに足を引っ張り合う。
- **修正状況**：`internal/auth/cache.go`、`session_resolver.go`、`conversation_manager.go`、`sessions.go`、`keys.go`、`settings.go`、`deployments.go`、`admin_security.go` は一時ファイル＋rename によるアトミック書き込み（`internal/web/atomicfile.go`）へ変更済みで、途中破損は防止された。ただし「ロック内でのディスク書き込み」自体（パフォーマンス問題）は未解決であり、今後 `LastUsedAt` をメモリ更新のみにして非同期バッチ永続化へ移行する必要がある。

## Top2. debug ミドルウェアによるチャンクごとのコピーと全体 unmarshal

- **箇所**：`internal/web/debug.go:169-190`（`captureWriter` のチャンクごとのコピー）、`debug.go:162-168`、`redactBody` の全体 `json.Unmarshal`
- **問題**：debug を有効にするとすべての `/v1/*` リクエストで全文をバッファリングし全体 JSON パースを行い、さらにストリーミング時はチャンクごとにコピーが発生するため、CPU とメモリのオーバーヘッドが大きい。
- **修正状況**：未修正（第 1 弾の範囲外）。推奨対策：debug のデフォルト無効化、キャプチャバイト数の上限設定、再帰的な機密マスク処理、ログローテーション。

## Top3. ストリーミング文字列結合の O(n²)（修正済み）

- **箇所**：`internal/chathub/client.go` の旧 `streamedText += d` による逐次文字列結合
- **問題**：delta ごとに文字列全体を再確保するため、長文応答時に O(n²) のコピーが発生する。
- **修正状況**：`strings.Builder`（`streamed`）に変更済み。`emitDelta`/`emitSnapshot` ともに Builder を使用し、`streamed.String()` はスナップショット比較時のみ呼び出すように改善された。

## Top4. WS 読み取りループのブロッキングウィンドウ

- **箇所**：`internal/chathub/client.go` のトップレベルループで `ReadMessage` が最大 90 秒ブロックし、ctx のキャンセルチェックがループ先頭でしか行われない
- **問題**：`ReadMessage` のブロック中は ctx キャンセルに応答できず、終了までに最大 90 秒（read deadline）遅延する。
- **修正状況**：未修正。推奨対策：読み取り goroutine＋`select` への分離、または `SetReadDeadline` と ctx の連動。

## Top5. sessionResolver ミス時の全件 Jaccard 比較

- **箇所**：`internal/web/session_resolver.go` のフォールバック類似度スキャン（ロック内で履歴全体を逐次 tokenize）
- **問題**：コンテキストが完全一致しなかった場合に全セッションに対して Jaccard 類似度を計算しており、ロック内で O(セッション数 × 履歴メッセージ数) のコストがかかる。
- **修正状況**：一部緩和済み。`maxSessions` 上限（デフォルト 1000、LRU 追い出し、`Resolve`/`Bind` 時に `evictLocked` を実行）を追加し、フォールバックスキャンの規模を制限した。ただし IP 指紋によるバケット分割インデックスの提案は未実装。

## 修正優先度（第 1 弾完了項目にチェック）

1. [x] アトミック書き込み（M2、Top1 サブ項目）
2. [x] ストリーミング結合 O(n²) の解消（Top3）
3. [x] sessionResolver の件数上限追加（Top5 の緩和）
4. [ ] ロック内のディスク書き込みをクリティカルセクション外へ移動（Top1 本体）
5. [ ] debug ミドルウェアのオーバーヘッド削減（Top2）
6. [ ] WS 読み取りと ctx の連動（Top4）
