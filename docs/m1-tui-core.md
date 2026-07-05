# Metsuke M1 詳細設計 — TUIコア（inventory + Queue + Review）

作成: 2026-07-05 ／ ステータス: 実装待ち（system-design.md の M1 に対応）

## スコープ

入れる:

- **リポジトリ登録CLI**: `metsuke repo add <path>` / `metsuke repo list` / `metsuke repo remove <path>`。SQLiteに保存。`github_owner/github_name` は `origin` リモートURLから自動導出（導出できなければNULL＝ローカルのみ）
- **inventory**: 各repoの worktree 列挙 + 差分サイズ算出、GitHub オープンPR取得 → `review_items` へ upsert
- **Queue ビュー**: worktree/PR統合一覧。列 = kind・リポ名・タイトル(ブランチ/PR番号)・±行数・CI状態・経過時間・agent。`updated_at` 降順（優先度スコアはM3）
- **Review ビュー**: unified diff 表示、hunk/ファイル単位ナビゲーション、シンタックスハイライト、ファイル単位の折りたたみ
- **起動フロー**: SQLiteの前回状態を即描画 → バックグラウンドで inventory 更新 → 完了時にキュー再描画（statusbarに更新状態表示）

入れない（先送り先を明記）:

- レビュー送信・マージ・エージェント差し戻し・インラインコメント → M2
- fsnotify による worktree 監視（M1は起動時 + `r` キーの手動リフレッシュのみ） → M2
- skip の永続化（M1ではセッション内で末尾に回すだけ） → M2
- AI注釈・優先度スコア → M3
- side-by-side・テーマ・キーマップ設定・Settings TUI（M1はCLIサブコマンドで代替） → M4

## 技術スタック（バージョンは下限固定）

- Go 1.25 / **CGO_ENABLED=0**（単一バイナリ・クロスコンパイル要件）
- TUI: `charm.land/bubbletea/v2` v2.0.8 / `charm.land/bubbles/v2` v2.1.1 / `charm.land/lipgloss/v2` v2.0.5
  - v1（github.com/charmbracelet/…無印）は使わない。v2で廃止済みの HighPerformanceRendering も使わない
- diffパース: `github.com/bluekeyes/go-gitdiff` v0.8.1
- ハイライト: `github.com/alecthomas/chroma/v2` v2.27.0（v3はalphaのため不採用）
- SQLite: `modernc.org/sqlite`（純Go。mattn/go-sqlite3 は cgo のため不採用）
- GitHub: `github.com/cli/go-gh/v2` v2.13.0 — `api.DefaultGraphQLClient()` / `api.DefaultRESTClient()` が gh CLI の認証・ホスト設定を自動再利用する（`gh auth token` の shell out は書かない）
- git 操作はすべて `git` CLI のサブプロセス実行（go-git 等のライブラリ内蔵は禁止）
- CLI引数処理は標準ライブラリのみ（cobra 等は追加しない）

依存はこのリスト以外に追加しないこと。

## パッケージ構成

```
metsuke/
├── cmd/metsuke/main.go      # エントリポイント、repo サブコマンド分岐
├── internal/
│   ├── store/               # SQLite: スキーマ作成、repos/review_items の CRUD
│   ├── gitx/                # git CLI ラッパ: worktree列挙、merge-base、diff、numstat
│   ├── ghx/                 # go-gh: PR一覧(GraphQL)、PR diff取得(REST)
│   ├── inventory/           # gitx + ghx → review_items へ統合 upsert
│   ├── diffview/            # go-gitdiff パース、行分類、chroma/lipgloss レンダリング
│   └── ui/                  # bubbletea: appモデル、queue/reviewビュー、keymap、styles
└── docs/
```

## データモデル

system-design.md のSQLiteスキーマをそのまま実装する（`annotations` / `comments` テーブルもスキーマだけ作成し、M1では未使用）。

- DBパス: `~/.local/share/metsuke/metsuke.db`（ディレクトリは初回起動時に作成）
- `review_items.review_state`: PR は GitHub の `reviewDecision` 由来、worktree 項目は `open` 固定

## 主要ロジック

### worktree 項目（gitx）

1. 各repoで `git worktree list --porcelain` を実行。linked worktree はすべて対象、primary worktree は dirty（`git status --porcelain` が非空）の場合のみ対象
2. デフォルトブランチ解決: `origin/HEAD` の指す先 → なければ `main` → `master` の順でフォールバック
3. base = `git merge-base HEAD <default-branch>`（worktree 内で実行）
4. diff 本文 = `git diff <base>`（worktree 内で実行。未コミット変更を含む）。サイズは `git diff --numstat <base>` の集計
5. `diff_hash` = diff 本文の SHA-256。`title` はブランチ名
6. agent 検出（緩い扱い）: ブランチ名 prefix が `claude/` → `claude-code`、`codex/` → `codex`、それ以外は NULL

### PR 項目（ghx）

- GraphQL で open PR を一括取得: number / title / author / updatedAt / additions / deletions / headRefOid / isDraft / reviewDecision / statusCheckRollup の state
- `ci_state` は statusCheckRollup から SUCCESS / FAILURE / PENDING / なし に正規化
- PR の diff 本文は Review ビューを開いたときに REST（`Accept: application/vnd.github.diff`）で遅延取得し、`headRefOid` をキーにローカルキャッシュ

### inventory

- 起動時と `r` キーで実行。repo ごとに worktree 側と PR 側を並行取得し、`UNIQUE(repo_id, kind, ref)` で upsert、消えた項目は削除
- **GitHub 取得失敗（オフライン・未認証含む）でも worktree 側だけで動作すること**。エラーは statusbar に表示して続行

### Review ビュー描画（diffview + ui）

- go-gitdiff でファイル/hunk に分割し、hunk 単位でレンダリング結果を文字列キャッシュ
- viewport（bubbles/v2）には可視範囲の再構成文字列のみ渡す。1万行 diff で引っかからないこと
- chroma ハイライトは表示中ファイルの言語のみ遅延適用（拡張子から lexer 解決、失敗時はプレーン表示）
- キーマップ: `j/k` hunk移動、`J/K` ファイル移動、`g/G` 先頭/末尾、`za` ファイル折りたたみ、`esc`/`q` でQueueへ戻る
- Queue 側: `j/k` 移動、`enter` で開く、`s` で末尾へ、`r` リフレッシュ、`q` 終了

### bubbletea 作法

- goroutine から UI への通知は必ず `tea.Cmd` / `tea.Msg` 経由。UI 外から model を触らない
- `WindowSizeMsg` 受信で viewport を遅延初期化

## テスト（必須ケース）

実装前にテストを書く箇所を決め、以下を必ずカバーする。LLM・ネットワークは使わない（ghx はインターフェースでモック）。gitx のテストは `t.TempDir()` に git コマンドで fixture リポジトリを構築する。

1. gitx: fixture（init→commit→`worktree add`→変更）で、clean な primary が除外され linked worktree が列挙される
2. gitx: merge-base 差分の numstat 集計（added/deleted）が期待値に一致する
3. gitx: dirty な primary worktree が一覧に含まれる
4. gitx: ブランチ名 `claude/foo` / `codex/bar` / `feature/baz` から agent が `claude-code` / `codex` / NULL に解決される
5. diffview: 固定 unified diff のパース結果（ファイル数・hunk数・追加/削除行分類）が期待値に一致する（ゴールデン）
6. diffview: 合成した1万行 diff のフルレンダリングが1秒以内に完了する
7. store: `review_items` の upsert が UNIQUE(repo_id, kind, ref) で冪等（2回実行で行数が増えない）
8. store: キュー取得が updated_at 降順で返る
9. inventory: ghx モックで worktree + PR が統合されること、GitHub エラー時に worktree 分のみで成功すること
10. ui: キーイベント列で Queue →(enter)→ Review →(esc)→ Queue と遷移する
11. ui: `s` で選択項目が末尾へ移動する

## 受け入れ基準

- `CGO_ENABLED=0 go build ./...` / `go vet ./...` / `go test ./...` がすべてグリーン
- 実リポジトリで `metsuke repo add <path>` → `metsuke` 起動 → worktree 項目が Queue に表示され、Review で diff が読める
- `gh auth login` 済み環境で PR が Queue に並ぶ。オフラインでも worktree 側は全機能動作
- 起動は SQLite キャッシュの即描画が先行し、ネットワーク取得を待たない

## コーディング方針（sekisho 踏襲）

- 小さいモジュールに分割し、過剰な抽象化をしない（インターフェースはテストでモックが必要な境界＝ghx のみ）
- コメントはコードから読み取れない制約の説明のみ
- エラーは握りつぶさず statusbar へ。ネットワーク失敗で TUI がクラッシュしないこと
- コミットメッセージは `M1: <対象> — <要約>` 形式、本文に実装要素を箇条書き

## M2 への申し送り

- skip の永続化（`review_items` に snooze カラム追加）
- fsnotify による worktree 変化検知と自動リフレッシュ
- PR ポーリングの ETag / If-None-Modified 対応
- コメント draft（`comments` テーブルは作成済み）とエージェント差し戻し
