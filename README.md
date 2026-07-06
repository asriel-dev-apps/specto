# Specto

> The review command center for the agent era.

並列AIエージェント時代のレビュー管制塔TUI。ローカル git worktree の差分と GitHub のオープンPRを単一のレビューキューに統合し、トリアージ→レビューをターミナル内で完結させる。

名前はラテン語 spectō（注視する・検分する。inspect / spectator の語源）に由来。生成物を検分する道具そのもの。姉妹プロダクト [Sekisho（関所）](../sekisho) と世界観を共有する。

## ステータス

M1〜M4 実装済み。M5（Specto Cloud / Pro 課金 / 配布パイプライン）は未着手。

- M1: inventory + Queue / Review ビュー
- M2: コメント・レビュー投稿・マージ・feedback・snooze・watch/poll
- M3: AI注釈（BYOK直接呼び出し）+ 優先度スコア
- M4: side-by-side表示・config.toml・dark/lightテーマ・profile/version・OSS公開準備

- [docs/product-spec.md](docs/product-spec.md) — プロダクト仕様
- [docs/system-design.md](docs/system-design.md) — システム設計・マイルストーン
- [docs/m1-tui-core.md](docs/m1-tui-core.md) — M1 詳細設計
- [docs/m2-actions.md](docs/m2-actions.md) — M2 詳細設計
- [docs/m3-annotate.md](docs/m3-annotate.md) — M3 詳細設計
- [docs/m4-polish.md](docs/m4-polish.md) — M4 詳細設計

## 構成

```
cmd/specto/        エントリポイント、repo サブコマンド
internal/store/     SQLite（repos / review_items）
internal/gitx/      git CLI ラッパ（worktree 列挙・diff）
internal/ghx/       GitHub（go-gh 経由の PR 一覧・diff 取得）
internal/inventory/ worktree + PR → 統合キュー
internal/diffview/  diff パース・レンダリング（go-gitdiff + chroma）
internal/config/    config.toml 読み込み（keymap / theme / annotate_model）
internal/actions/   review submit / merge / feedback writer
internal/watch/     fsnotify worktree watcher
internal/ui/        bubbletea v2（Queue / Review ビュー）
```

## 開発

```sh
CGO_ENABLED=0 go build ./...
go vet ./...
go test ./...
```

## 手動確認

```sh
go build -o specto ./cmd/specto
./specto repo add ~/path/to/repo   # リポジトリ登録（SQLiteに保存）
./specto repo list
./specto                           # TUI起動: j/k 移動、enter でレビュー、r 更新、q 終了
./specto --version
./specto --profile                 # 終了時に first paint を stderr に出力
```

GitHub PR をキューに出すには `gh auth login` 済みであること（認証は gh CLI を再利用）。オフラインでも worktree 側は全機能動作する。

Review / action checks:

```sh
# Review view
v       # unified / side-by-side 切替
c       # draft comment input; Enter saves, Esc cancels
C       # draft comment panel; j/k select, x deletes
R       # PR item: approve / request-changes / comment review submit
M       # PR item: merge confirmation, y executes, n cancels
F       # worktree item: write .specto/feedback.md
a       # AI annotation panel/generation; first run shows consent dialog
s       # Queue: persistent snooze toggle
r       # Queue: refresh
```

実PR確認: PR項目を開いて `c` でコメントを作成し、`R` で approve / request-changes / comment を送ると GitHub 上にレビューが作成される。`M` → `y` で `merge_method=merge` のマージを実行する。

worktree確認: worktree項目を開いて `c` でコメントを作成し、`F` で `.specto/feedback.md` を生成する。

AI注釈確認: `ANTHROPIC_API_KEY` を設定し、`a` → 初回同意 `y` で注釈を生成する。モデルは `SPECTO_ANNOTATE_MODEL` が最優先で、未指定時は config.toml の `annotate_model`、さらに未指定なら `claude-opus-4-8`。

設定例（`~/.config/specto/config.toml`）:

```toml
theme = "dark"             # "dark" | "light"
annotate_model = ""        # 空なら claude-opus-4-8。SPECTO_ANNOTATE_MODEL が優先

[keys]
quit = "q"
refresh = "r"
open = "enter"
snooze = "s"
annotate = "a"
comment = "c"
review = "R"
merge = "M"
feedback = "F"
side_by_side = "v"
```
