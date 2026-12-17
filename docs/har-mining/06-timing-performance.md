# HAR リバースエンジニアリングレポート 06：リクエスト時系列・遅延・接続管理

> **本ドキュメントが答える問い**：1 回のチャットで遅延がどこに費やされているか――13 回の対話における段階別時系列分布（ブラウザ vs Go 実測ベースライン）、「ユーザーの入力時間で接続確立コストを隠蔽する」核心的法則、WS 接続ライフサイクルと HTTP/2 接続再利用プロファイル、さらに `connpool` のデッドコードバグ発見の経緯と 6 項目の最適化施策。
>
> データソース：ローカルキャプチャファイル `har1.har`〜`har6.har`（Chrome エクスポート、計 2,225 エントリ、ChatHub チャット 13 回、WebSocket 15 本：ChatHub 11 本 ＋ Trouter v4 ×2 ＋ designerapp ×2）。
> 解析手法：Python で `startedDateTime` / `time` / `timings` / `_webSocketMessages.time`（epoch 秒）/ `_connectionId` / `_priority` / `_resourceType` / `_initiator`、および chat payload 結合フレーム内の **Metrics.Timestamps**（ブラウザ自身が報告する 5 つのタイムスタンプであり、本レポート最強の一次証拠）を解析。
> 対照群：本プロジェクトの `dev_stderr2~7.log` に含まれる 26 件の `chathub timing` ログ。

---

## 1. 1 回の完全なチャットにおけるクリティカルパス時系列（ブラウザ、n=13）

### 1.1 ブラウザ側の各フェーズ分布（ミリ秒）

| フェーズ | n | min | P50 | P90 | max | 出典 |
|---|---|---|---|---|---|---|
| `ConnectionStart` → `ConnectionEstablished`（WS 接続＋TLS＋101＋SignalR ハンドシェイク） | 12 | 672 | **2,235** | 11,365 | 19,025 | Metrics フレーム |
| ユーザー入力ウィンドウ `UserInputStart` → `Submit`（接続コストを隠蔽可能な時間予算） | 12 | ~500 | ~1,700 | — | 49,000 | Metrics フレーム |
| `UserInputSubmit` → `RequestSent`（送信処理遅延） | 12 | **1** | **146** | 2,618 | 13,348 | Metrics フレーム |
| chat フレーム送信 → 最初の update フレーム（初回トークン） | 12 | 168 | **450** | 2,303 | 3,930 | WS フレーム時系列 |
| chat フレーム送信 → ストリーム完了（type-2/3） | 11 | 2,949 | 8,567 | 22,563 | 30,416 | WS フレーム時系列 |
| WS 確立 → chat フレーム送信（アイドル待機、事前接続の先行時間を含む） | 12 | 2 | 1,459 | 14,000 | 49,457 | フレーム時系列 |

個別サンプル内訳（WS 開始からの相対時刻、ms）：

```
har1#364  hs=342   hs→pay=2832  pay→1stUpd=310  pay→done=2949
har1#590  hs=4693  hs→pay=2     pay→1stUpd=2489 pay→done=20262
har1#650  hs=314   hs→pay=49457 pay→1stUpd=168  pay→done=8107
har1#789  hs=404   hs→pay=1607  pay→1stUpd=182  pay→done=5019
har1#873  hs=408   hs→pay=13086 pay→1stUpd=189  pay→done=4695
har1#976  hs=408   hs→pay=8461  pay→1stUpd=176  pay→done=22563
har4#4    hs=1808  hs→pay=5     pay→1stUpd=449  pay→done=3993
har4#163  hs=1348  hs→pay=4     pay→1stUpd=451  pay→done=30416
har4#194  hs=4742  hs→pay=2     pay→1stUpd=625  pay→done=10309
har4#201  hs=12398 hs→pay=3     pay→1stUpd=3930 pay→done=16025
har4#211  hs=2535  hs→pay=11399 pay→1stUpd=537  pay→done=8567
har4#246  hs=2335  hs→pay=2     pay→1stUpd=527  pay→done=N/A(長対話により途中切断)
```

### 1.2 `Metrics.Timestamps` 生データ（ブラウザ自己申告、12 組抜粋）

```json
har1#364 {"ConnectionStart":"09:55:20.611","UserInputStart":"09:55:20.909","ConnectionEstablished":"09:55:21.376","UserInputSubmit":"09:55:24.052","RequestSent":"09:55:24.205"}
har1#590 {"ConnectionStart":"09:55:38.713","UserInputStart":"09:55:38.741","UserInputSubmit":"09:55:40.957","ConnectionEstablished":"09:55:43.763","RequestSent":"09:55:43.764"}
har1#650 {...,"ConnectionStart→Established":672ms,"Submit→RequestSent":232ms}
har4#201 {"ConnectionStart":"14:26:56.464","ConnectionEstablished":"14:27:15.489"(19025ms!),"UserInputSubmit":"14:27:04.155","RequestSent":"14:27:15.490"}
```

**核心的法則：`UserInputStart ≈ ConnectionStart`（12/12 サンプル、偏差 −250ms〜+4.8s）。**
ユーザーが入力欄にフォーカスした／1 文字目を打ち込んだ瞬間に、フロントエンドは即座に ChatHub WS 接続を開始しています。
タイピング時間（P50 ≒ 1.7 秒）が 672ms〜19 秒の接続確立コストを完全に覆い隠します。
接続が温まっている場合は `Submit→RequestSent` がわずか 1〜260ms であるのに対し、冷えている場合（`har4#201` では接続確立 19 秒が入力完了より遅れた）はユーザー体感 13.3 秒になります。
つまり **ブラウザの初回トークン遅延のばらつきは、ほぼ 100% 推論ではなく接続確立タイミングによって決まっています。**

### 1.3 ページ単位のタイムライン（har1、ページ t0=09:55:05.799）

| t(ms) | イベント |
|---|---|
| 0 | `GET /chat` document（657ms、VeryHigh、h2）。HTML 内に `preconnect×1` ＋ `dns-prefetch×2` ＋ `preload×23` |
| ~1300 | `onContentLoad` |
| 7057–8844 | ログインチェーン `savedusers` → `Me.srf`（SSO サイレント更新） |
| 15486 | ChatHub WS#364 が SignalR ハンドシェイクフレームを送信（ダイヤル開始 ≒ 15259） |
| 21298–22833 | `POST login.microsoftonline.com/oauth2/v2.0/token` を 3 回実行（wait 150–224ms） |
| 17859 | chat フレーム送信（ユーザーは 24.052 に送信操作） |
| 20807 | 最初の update フレーム受信 |
| 23367 | ストリーム完了 |

トークン取得は初回チャット前に接続確立と並列して完了します。トークン POST の wait は P50 ≒ 550ms（n=21、範囲 150〜1,470ms、コールドスタート時は `connect` にさらに 40〜2,015ms 加算、接続再利用時は `-1`）。

## 2. WS 接続ライフサイクル

### 2.1 ターンごとに新規接続し、ターンをまたいで再利用しない

13 回のチャット ＝ 13 本の独立した ChatHub WS（har1 で 6 本 ＋ har4 で 7 本）。同一の `ConversationId`（har4 `<CONVERSATION_ID_B>` の 7 ターン、har1 `<CONVERSATION_ID_A1>` の 4 ターン）であっても毎回新しい WS を張っています。古い接続はストリーム終了後も即座には閉じず、**2.5〜50.2 秒間アイドル維持**され（`idle_tail` = WS 総時間 − ストリーム完了時刻、`har1#650` では 50,187ms）、その間は双方向で type-6 ping（約 15〜30 秒間隔）を交わしてページ GC や画面遷移まで維持されます。
結論：毎回新規接続するのはページライフサイクル都合の設計でありプロトコル制約ではありません。**サーバー側は長時間のアイドル接続を許容しています。**

### 2.2 `ConnectionId` の割り当て方式：ネゴシエーション手順なし

ChatHub は Trouter v4 と異なり、**negotiate / `ConnectionId` 払い出しの往復がありません**：

```
f0 send {"protocol":"json","version":1}␞        ← t0
r1 recv {}␞                                     ← t0+RTT（「バインド完了」の唯一の確認）
f2 send {"type":6}␞                             ← ACK 後 0–1ms
f3 send {chat payload / AttachToSession}␞       ← ACK 後 1–5ms（ウォーム時）または数万 ms（事前接続で入力待ち）
```

識別情報はすべて URL に含まれており（`/{oid}@{tid}?chatsessionid&clientrequestid&ConversationId…`）、101 プロトコル切替 ＋ `{}` ハンドシェイク ACK でバインドが完了します。独立した negotiate があるのは Trouter v4（`go.trouter.teams.microsoft.com`、har1#263、生存 200.4 秒）のみです。

### 2.3 `AttachToSession` 再接続（har4#546）

- 発生条件：ページリロード後に同一セッションを再開。前の WS #246 が rel=301,678ms で終了し、#546 が rel=304,331ms で開始（間隔 2.65 秒）、`ConversationId` は同一の `<CONVERSATION_ID_B>`。
- 所要時間内訳：dial → ハンドシェイク ACK が **1,402ms**、ACK → `AttachToSession` フレーム送信までわずか **1ms**。その後 recv は 3 フレームのみで update なし、4.57 秒後にクローズ。これはサーバー側のセッション状態（継続コンテキスト）を復元するだけで、会話履歴の再送は行いません。
- 本プロジェクトへの価値：ストリーム切断時の再接続に `AttachToSession` を使えば、ターン全体のリトライを回避できます（§5-O4 参照）。

## 3. HTTP/2 多重化と HPACK

| host | リクエスト数 | 接続数 | 単一接続ピーク | プロトコル分布 | ピーク同時実行 |
|---|---|---|---|---|---|
| `res.public.onecdn.static.microsoft` | 426 (har1) | 6 | **233 req/conn** | h3 400 / h2 26 | 高（静的並列） |
| `m365.cloud.microsoft` | 53 (har4) | 2 | **49 req/conn** | h2 | 2–4 |
| `substrate.office.com` | 38 (har1) | **2**（18+8） | 18 req/conn | **h3 26** / HTTP1.1 6 | 3 |
| `browser.events.data.microsoft.com` | 30–33 | 1–3 | 31 req/conn | h2 | — |
| `login.microsoftonline.com` | 4–7 | — | — | HTTP/1.1 | — |

- substrate REST は高度に再利用されており、har1 の全 API をわずか 2 接続で処理し、その **68% が QUIC/h3** を使用。一方 WS 自体は依然として HTTP/1.1 over TCP（status=101、RFC 8441 の h2-WS は未使用）。
- ヘッダー圧縮：substrate REST は 1 リクエスト平均 **25 ヘッダー／約 1,157B** であり、同一接続上で `origin`/`referer`/`user-agent`/`accept` 等が 1 バイト違わず繰り返されます。HPACK 動的テーブルによりインデックス参照のみで送信されるため（HAR から動的テーブル状態は直接観測できないため推定）、等価ヘッダーオーバーヘッドは 60% 以上削減されていると考えられます（`authorization bearer` はトークンごとに異なるためリテラル送信）。Go 側への示唆：同一ホスト向けの `UploadFile`/search 系 REST で単一の `Transport` を再利用すれば同等の効果が得られます。

## 4. リソース優先度とウォームアップ戦略

### 4.1 優先度プロファイル（Chrome `_priority`）

- **VeryHigh**：document、全 CSS、ログインフォント `segoeui` woff2、`copilot-thinking` アニメーション JSON（思考アニメーションが重要リソースとしてプリフェッチされ、har4 で 5 回ヒット）。
- **High**：全 API fetch/XHR――substrate `search/api`（入力補完、165〜396ms/回）、ecs 設定、`clients.config`、さらにテレメトリ `events.data` も High。
- **Low**：onecdn の JS チャンク（har1 で 393 件が Low）、`content.lifecycle.office.net`（23 件が Low）。
- 法則：**API は一律 High、JS チャンクは一律 Low**。初期描画よりもデータチャネルを優先しています。

### 4.2 事前接続ディレクティブ（参考にできるウォームアップ対象一覧）

`m365.cloud.microsoft/chat` ドキュメントの `<head>`：

```
preconnect×1   → https://substrate.office.com              ← コア API ドメイン
dns-prefetch×2 → https://login.microsoftonline.com          ← トークンドメイン
                 https://res.public.onecdn.static.microsoft ← CDN ドメイン
preload×23     → 主要 CSS / フォント
```

`login.live.com` ログインページにも `preconnect×5` ＋ `dns-prefetch×6`（`acctcdn.msauth.net`、`logincdn.msauth.net`、`ms-sso.copilot.microsoft.com` 等の認証 CDN）があります。

効果の実証：substrate 初回 REST（`search/api` #361、rel=15,029ms）は `connect=-1`（`preconnect` で既に接続済み）、トークン取得も 2 回目以降は `dns=-1, connect=-1` となっています。

## 5. 本プロジェクトの `connpool`/`client.go` との比較：ギャップと実行可能な最適化リスト

### 5.1 本プロジェクトの実測ベースライン（`dev_stderr*.log`、n=26）

| フェーズ（Go ログ基準） | min | P50 | P90 | P95 | max |
|---|---|---|---|---|---|
| `ws_dial_ms`（TCP＋TLS＋101） | 525 | **638** | 1,020 | 1,526 | 1,930 |
| `handshake_ms`（dial 起点、SignalR ハンドシェイク含む） | 636 | **773** | 1,433 | 1,818 | 2,107 |
| `first_delta_ms`（payload → 初回 delta） | 860 | **1,362** | 3,075 | 3,538 | 3,815 |
| `completion_frame_ms` | 3,359 | 6,775 | 11,288 | 12,874 | 19,300 |

26 件中 26 件すべてのログが `reused=false` であり、「warmed connection」は 1 件もありません――**コネクションプールは一度もヒットしていません。**

### 5.2 P0 級バグの発見：コネクションプールがデッドコード化している

`internal/chathub/client.go:454` の `returnConn := false` 以降、ファイル全体の **26 箇所の代入がすべて `= false` であり、`true` に設定する箇所が 1 箇所も存在しません**（`client.go:454–1005`）。そのため `defer` 内の `c.Pool.Return(...)` 分岐（`client.go:456`）は永久に到達不能となり、毎ターン `conn.Close()` されています。結果として `Take` するプールは常に空 → 必ずコールドダイヤルとなり、`Take` ヒット後にのみ起動する `Warm`（`client.go:399–409`）も連動して無効化されています。これはログの 26/26 コールドスタートと完全に一致します。ブラウザ対照ではアイドル接続が 50 秒生存しており（§2.1）、サーバーは長期アイドルを明確にサポートしているにもかかわらず、本実装では接続を 1 回ごとに使い捨てています。

### 5.3 最適化リスト（期待効果順、すべてデータ根拠付き）

| # | 施策 | 期待効果（根拠） |
|---|---|---|
| O1 | **`returnConn` バグの修正**：正常終了前に接続をプールへ返却し、読み取りポンプ（ping 応答）を維持する。ウォームリクエストは dial＋handshake を完全スキップ | **773ms（P50）〜1,818ms（P95）** を削減（現行総遅延の約 20%）。ブラウザで 50 秒アイドルの生存を実証済み（§2.1）であり、GC 2 分 TTL も十分安全 |
| O2 | **アカウント単位の能動的ウォームアップ**：トークン更新成功／ヘルスチェック通過時に即座にバックグラウンドで `Warm` する（現状は完了後のみトリガーされるため初回は必ずコールド）。ブラウザの `UserInputStart` 即時ダイヤルに相当（§1.2、12/12） | 初回リクエストで **約 773ms** 短縮し、P95 ロングテール（遅い接続確立 1.9〜19 秒、§1.2 har4#201）をユーザー可視パスから排除 |
| O3 | **`Warm` スロットルの緩和**：`connpool.go:81–86` ではプール内に 30 秒未満の接続が 1 本あるだけでウォームアップ全体をスキップしている。`maxPoolPerKey` の不足分を補充する方式へ改め、`Warm` 成功ログにキーを出力してヒット率を可視化する（現状 0%） | マルチアカウント並行環境で O1/O2 が確実に機能することを保証 |
| O4 | **切断再接続を `AttachToSession` に変更**：上流切断時は新規 WS 後にまず `AttachToSession` でセッション継続を試みてから全体リトライを判断する。`har4#546` 参照：ハンドシェイク 1,402ms＋attach 1ms でコンテキスト再送不要 | ターン全体リトライのコストを P50 **6,775ms** → 約 1.4 秒へ短縮し、重複課金／レート制限露出を回避 |
| O5 | **REST 接続再利用の確認**：substrate REST は平均 25 ヘッダー／1,157B であり、ブラウザは h2＋h3 の 2 接続で全 API を捌いている（§3）。`outbound.HTTPClient` で keep-alive が無効化されていないこと、`UploadFile` と WS が DNS/TLS ウォームパスを共有していることを確認 | 画像シナリオでチャットを直列ブロックする `UploadFile`（`client.go:466–471`）の接続往復 40〜2,015ms を削減 |
| O6 | **初回 delta ギャップの原因再測定**：ブラウザの payload→初回 update が P50 **450ms** なのに対し本実装は **1,362ms**（3 倍）。payload サイズは同水準（3.6KB vs 3.5KB）、`streamingMode` も同一であり、差の主因はネットワーク経路（プロキシ／TLS セッション再利用なし）。O1/O2 導入後にウォーム接続上で `first_delta_ms` を再測定し、残る差を真の推論待ち時間として切り分ける | 最適化の上限を明確化し、サーバー側の遅延と誤認するのを防ぐ |

採用しないブラウザ挙動：ターンごとの WS 新規作成（ページライフサイクル制約によるもので本プロジェクトとは逆方向）、h3 REST（Go `net/http` にネイティブ h3 クライアントがなく効果も非主要 REST に限定）。

## 6. データファイル

- 解析成果物（一時ディレクトリ）：`chats2.json`（WS 一覧＋13 回のチャット時系列）、`frame_samples.json`（各接続の先頭 4 フレーム）、`http_report.json`（ホスト／トークン統計）
- 主要証拠の位置：Metrics フレーム ＝ 各 HAR の chat send f3 末尾 `"Timestamps"` フィールド、`AttachToSession` ＝ `har4#546` f3、`preconnect` ＝ `m365.cloud.microsoft/chat` document HTML の `<head>`

---

## 実装チェックリスト

> 本レポートのパフォーマンス最適化施策まとめ（O1〜O6、期待効果順）。詳細な根拠は §5.2〜5.3 を参照。

- [ ] **O1（P0）** `returnConn` デッドコードバグを修正：正常終了前に接続をプールへ返却し読み取りポンプを維持（期待効果：P50 773ms / P95 1,818ms 短縮）
- [ ] **O2** アカウント単位の能動的ウォームアップ：トークン更新成功／ヘルスチェック通過時に即バックグラウンド `Warm` を実行し、初回および遅延接続ロングテールをユーザー経路外へ移動
- [ ] **O3** `Warm` スロットルの緩和：全体スキップをやめ `maxPoolPerKey` の不足分を補充し、Warm ログにキーを含めてヒット率を観測可能にする（現状 0%）
- [ ] **O4** 切断再接続で `AttachToSession` を用いてセッション継続を試行してからターン全体リトライを判定（コスト P50 6,775ms → 約 1.4 秒）
- [ ] **O5** REST keep-alive 再利用の点検：`outbound.HTTPClient` の keep-alive 有効化および `UploadFile` と WS の DNS/TLS ウォームパス共有を確認
- [ ] **O6** O1/O2 適用後にウォーム接続で `first_delta_ms` を再計測（ブラウザ P50 450ms vs 本実装 1,362ms）し、残差を真の推論待ちとして切り分け
