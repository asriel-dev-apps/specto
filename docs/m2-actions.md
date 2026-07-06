# Specto M2 詳細設計 — アクション一式

作成: 2026-07-07 ／ ステータス: 実装待ち（system-design.md の M2 に対応。m1-tui-core.md の「M2への申し送り」を含む）

## スコープ

入れる:

- **インラインコメント**: Review ビューで現在の hunk 行に draft コメントを作成・削除（`comments` テーブルを使用開始）
- **GitHubレビュー投稿**: draft コメントを添えて approve / request-changes / comment を投稿
- **マージ**: PR 項目のマージ（確認ダイアログ付き）
- **エージェント差し戻し**: worktree 項目の draft コメントを `.specto/feedback.md` に構造化出力
- **skip の永続化**: `s` のスヌーズを DB に保存（M1はセッション内のみだった）
- **fsnotify 監視**: 登録リポジトリの worktree 変化を検知して自動リフレッシュ
- **PR 定期ポーリング**: 60秒間隔の自動更新

入れない:

- AI注釈・優先度スコア → M3
- side-by-side・設定ファイル・テーマ → M4
- ETag / If-None-Modified（GitHub GraphQL API が ETag 非対応のため定期ポーリングで代替。REST移行時に再検討）— 原設計からの逸脱として明記

## 技術スタック（M1からの追加分）

- `github.com/fsnotify/fsnotify` v1.10.1（worktree 監視）
- 他は M1 と同一。**依存はこのリスト以外に追加しないこと**。go.mod / go.sum は準備済み（オフライン解決可能）

## DB マイグレーション

`PRAGMA user_version` で管理する。現行スキーマ = version 1。起動時に version を確認し、順に適用:

- **version 2（M2）**: `ALTER TABLE review_items ADD COLUMN snoozed_at INTEGER`（NULL可）

マイグレーションは冪等で、既存データを保持すること。

## 主要ロジック

### インラインコメント（ui + store）

- Review ビューで `c`: 現在カーソルがある hunk の新側行番号を対象に、1行テキスト入力（bubbles textinput）をフッタ領域に表示。Enter で `comments` に draft 保存（file, line, body, state='draft'）、esc でキャンセル
- `C`: 現在の項目の draft コメント一覧パネルをトグル。パネル内 `j/k` 移動、`x` で選択コメント削除、esc で閉じる
- Queue / Review の行内に draft コメント数を表示（例: `💬2` 相当のプレーン表記 `c:2`）

### GitHubレビュー投稿（actions + ghx）

- PR 項目の Review ビューで `R`: approve / request-changes / comment の3択メニュー → 任意の本文入力（省略可、request-changes は本文必須）→ 送信
- REST: `POST repos/{owner}/{repo}/pulls/{number}/reviews`
  - body: `{event: "APPROVE"|"REQUEST_CHANGES"|"COMMENT", body: string, comments: [{path, line, side: "RIGHT"}...]}`
  - draft コメントを comments 配列に載せる。行が diff に含まれない場合の 422 はエラーとして statusbar に表示（コメントは draft のまま残す）
- 成功時: 該当コメントを state='submitted' に更新、`review_state` を更新、statusbar に結果表示
- worktree 項目では `R` は無効（statusbar に「PR項目のみ」と表示）

### マージ（actions + ghx）

- PR 項目で `M`: 確認ダイアログ（`merge PR #N? y/n`）→ y で `PUT repos/{owner}/{repo}/pulls/{number}/merge`（body: `{merge_method: "merge"}`）
- 405（not mergeable）/ 409（head changed）等はレスポンスの message を statusbar に表示
- 成功時: review_state='merged' に更新し、次回リフレッシュでキューから消える

### エージェント差し戻し（actions）

- worktree 項目で `F`: draft コメントを対象 worktree ルートの `.specto/feedback.md` に書き出す。フォーマット（system-design.md 準拠）:

  ```markdown
  # Review feedback (specto)

  ## src/foo.ts:42
  この分岐は X の場合に未処理。テスト追加も必要。

  ## src/bar.ts:10
  命名が仕様と不一致。
  ```

  - ファイル別にグループ化し、ファイルパス昇順 → 行番号昇順で出力。既存ファイルは上書き
- 成功時: コメントを state='fed_back' に更新、statusbar にパスを表示
- PR 項目では `F` は無効

### skip 永続化（store + ui）

- `s` で `snoozed_at = 現在時刻` を保存。キュー並び順: snoozed_at IS NULL が先、その中で updated_at 降順。snoozed 項目は末尾に置き、行を淡色表示
- 項目の `diff_hash` が変化したら snoozed_at を NULL に戻す（inventory の upsert 時）
- snoozed 項目で再度 `s` → snooze 解除

### fsnotify 監視（watch/ 新パッケージ）

- 登録リポジトリの各 worktree ルートを再帰なしで監視（ルート直下 + `git status` に効く範囲で十分。実装は worktree ルートと `.git` の変化を対象とし、`.git/index` の変更で発火）
- イベントは 500ms デバウンスし、該当 repo のみ inventory 更新 → `tea.Msg` でキュー再描画
- 監視失敗（fd上限等）は statusbar に表示して継続（TUIを殺さない）

### PR 定期ポーリング（ui）

- `tea.Tick` で60秒ごとに inventory の GitHub 側のみ更新。interval はテストから注入可能にする
- 手動 `r` は従来どおり全体更新

## キーマップ（M2追加分）

| 画面 | キー | 動作 |
|---|---|---|
| Review | `c` | カーソル行にdraftコメント作成 |
| Review | `C` | draftコメント一覧パネル |
| Review (PR) | `R` | レビュー投稿（approve/request-changes/comment） |
| Review (PR) | `M` | マージ（確認ダイアログ） |
| Review (worktree) | `F` | feedback.md 書き出し |
| Queue | `s` | snooze トグル（永続化） |

## テスト（必須ケース）

ネットワーク・LLMは使わない。GitHub REST は ghx のインターフェースをモック。fsnotify は `t.TempDir()` の実ファイル変更で検証。

1. store: user_version 1→2 マイグレーションが既存 review_items の行を保持したまま snoozed_at 列を追加する
2. store: snooze した項目がキュー末尾に並び、diff_hash 変化で snooze が解除される
3. store: comments の作成・削除・state 遷移（draft→submitted / draft→fed_back）
4. actions: feedback.md の出力がゴールデン一致（ファイル別グループ・パス昇順・行昇順）
5. actions: レビュー投稿のペイロードが正しい（event 値のマッピング、draft コメントが path/line/side 付きで comments[] に入る）— REST モックで検証
6. actions: マージが正しい PUT を発行し、405/409 エラー時に message が表面化してコメントが draft のまま残る — REST モック
7. ui: `c` → 入力 → Enter で draft が作成され、esc でキャンセルされる
8. ui: worktree 項目で `R`/`M` が無効、PR 項目で `F` が無効（それぞれ statusbar メッセージ）
9. ui: `M` の確認ダイアログで y が実行・n が中止になる
10. watch: ファイル変更イベントがデバウンス後に1回だけリフレッシュ Msg を発行する
11. ui: 注入した短い interval でポーリング tick が inventory 更新を呼ぶ

## 受け入れ基準

- `CGO_ENABLED=0 go build ./...` / `go vet ./...` / `go test ./...` がすべてグリーン（M1のテストも壊さない）
- 実PRに対して R → GitHub 上にレビューが付く、M → マージされる（手動確認手順を README に追記）
- worktree 項目で F → `.specto/feedback.md` が生成され、Claude Code にそのまま貼れる
- オフラインでも worktree 側（コメント・feedback・snooze・監視）は全機能動作

## コーディング方針（M1と同じ + 追加）

- 小さいモジュール分割・過剰抽象化禁止・コメントはコードから読めない制約のみ
- 破壊的アクション（マージ・レビュー投稿）は必ず確認ステップを挟む
- コミットメッセージは `M2: <対象> — <要約>` 形式

## M3 への申し送り

- `annotations` テーブルは未使用のまま（M3で使用開始）
- 優先度スコア導入時、snooze の並び順ルール（snoozed が常に末尾）は維持すること
