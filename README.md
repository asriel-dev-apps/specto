# Specto

> The review command center for the agent era.

並列AIエージェント時代のレビュー管制塔TUI。ローカル git worktree の差分と GitHub のオープンPRを単一のレビューキューに統合し、トリアージ→レビューをターミナル内で完結させる。

名前はラテン語 spectō（注視する・検分する。inspect / spectator の語源）に由来。生成物を検分する道具そのもの。姉妹プロダクト [Sekisho（関所）](../sekisho) と世界観を共有する。

## ステータス

M1（TUIコア: inventory + Queue / Review ビュー、読み取り専用）と M2（コメント・レビュー投稿・マージ・feedback・snooze・watch/poll）実装済み。

- [docs/product-spec.md](docs/product-spec.md) — プロダクト仕様
- [docs/system-design.md](docs/system-design.md) — システム設計・マイルストーン
- [docs/m1-tui-core.md](docs/m1-tui-core.md) — M1 詳細設計

## 構成

```
cmd/specto/        エントリポイント、repo サブコマンド
internal/store/     SQLite（repos / review_items）
internal/gitx/      git CLI ラッパ（worktree 列挙・diff）
internal/ghx/       GitHub（go-gh 経由の PR 一覧・diff 取得）
internal/inventory/ worktree + PR → 統合キュー
internal/diffview/  diff パース・レンダリング（go-gitdiff + chroma）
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
```

GitHub PR をキューに出すには `gh auth login` 済みであること（認証は gh CLI を再利用）。オフラインでも worktree 側は全機能動作する。

M2 action checks:

```sh
# Review view
c       # draft comment input; Enter saves, Esc cancels
C       # draft comment panel; j/k select, x deletes
R       # PR item: approve / request-changes / comment review submit
M       # PR item: merge confirmation, y executes, n cancels
F       # worktree item: write .specto/feedback.md
s       # Queue: persistent snooze toggle
```

実PR確認: PR項目を開いて `c` でコメントを作成し、`R` で approve / request-changes / comment を送ると GitHub 上にレビューが作成される。`M` → `y` で `merge_method=merge` のマージを実行する。
