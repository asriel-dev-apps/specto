# Specto

> The review command center for the agent era.

並列AIエージェント時代のレビュー管制塔TUI。ローカル git worktree の差分と GitHub のオープンPRを単一のレビューキューに統合し、トリアージ→レビューをターミナル内で完結させる。

名前はラテン語 spectō（注視する・検分する。inspect / spectator の語源）に由来。生成物を検分する道具そのもの。姉妹プロダクト [Sekisho（関所）](../sekisho) と世界観を共有する。

## ステータス

M1（TUIコア: inventory + Queue / Review ビュー、読み取り専用）実装済み。M2（アクション一式）は未着手。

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
