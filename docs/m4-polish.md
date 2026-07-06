# Specto M4 詳細設計 — 磨き込み（OSS公開準備）

作成: 2026-07-07 ／ ステータス: 実装待ち（system-design.md の M4 に対応。公開作業そのもの＝Show HN 投稿等はコード外のため対象外）

## スコープ

入れる:

- **side-by-side 表示**: Review ビューで `v` トグル（unified ⇔ side-by-side）
- **設定ファイル**: `~/.config/specto/config.toml` — キーマップ上書き・テーマ選択・注釈モデル
- **テーマ**: dark / light の2種（既定 dark）
- **起動時間計測**: `--profile` フラグで起動→初回描画の所要時間を stderr に出力
- **`--version`**: ビルド時埋め込みバージョンの表示
- **LICENSE**: MIT（Copyright (c) 2026 asriel-dev-apps）
- **README 更新**: ステータスを M4 完了に、手動確認手順に M2/M3 のアクション・注釈を追記

入れない:

- キーマップの网羅的カスタマイズ（上書き可能なのは主要操作のみ、下表）
- カラースキームの自由定義（テーマは2種のプリセットのみ）
- goreleaser / CI / Homebrew tap（sekisho に前例なし。公開判断と合わせてコード外で対応）

## 技術スタック（M3からの追加分）

- `github.com/BurntSushi/toml` v1.6.0（設定ファイル）
- 依存はこのリスト以外に追加しないこと。go.mod / go.sum は準備済み（オフライン解決可能）

## 主要ロジック

### 設定ファイル（config パッケージ新規）

- パス: `~/.config/specto/config.toml`。存在しなければ全デフォルトで起動（ファイルは作らない）
- パースエラーは起動を止めず、stderr に警告して既定値で継続
- 形式:

```toml
theme = "dark"            # "dark" | "light"
annotate_model = ""        # 空なら claude-opus-4-8。SPECTO_ANNOTATE_MODEL が優先

[keys]                     # 上書き可能なキーは以下のみ。値は単一キー文字列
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

- 不明なテーマ名・不明な `[keys]` エントリは警告して無視。同一キーへの重複割り当ては警告して該当上書きを無視
- 優先順位: 環境変数 > config.toml > 既定値（annotate_model に適用）

### テーマ（ui/styles）

- 既存のスタイル定数を `Theme` 構造体（背景に依存しない前景色パレット: 追加行/削除行/コンテキスト/severity 3色/選択行/statusbar）に集約
- dark: 現行配色を踏襲。light: 明背景端末で読める配色
- 起動時に config から選択。実行中の切替は不要

### side-by-side（diffview）

- hunk 内の行を old/new の2カラムにペアリング:
  - context 行 → 両側に同内容
  - 連続する削除N行+追加M行のブロック → 行位置で対にし、余りは片側空白
- 各カラム幅 = (画面幅 - セパレータ) / 2。長い行はカラム幅で切り詰め（`…` 付与）
- `v` でトグル。スクロール位置は hunk 単位で維持（同じ hunk の先頭に合わせる）
- ハイライト・ガター・折りたたみ（`za`）は両モードで機能すること

### 起動時間計測

- `specto --profile`: TUI 起動から最初の `View()` 描画完了までの時間を計測し、終了時に stderr へ `first paint: XXms` を出力
- 受け入れ基準の 150ms 判定は手動計測（テストでの時間 assert はしない）

### --version

- `var version = "dev"` をルートに置き、`go build -ldflags "-X main.version=vX.Y.Z"` で埋め込み。`specto --version` で表示

### LICENSE / README

- LICENSE: MIT 全文、`Copyright (c) 2026 asriel-dev-apps`
- README: ステータス節を更新（M1〜M4 実装済み / M5 未着手）、手動確認節に R/M/F/a の手順と config.toml の例を追記

## テスト（必須ケース）

1. config: `[keys]` の上書きがデフォルトにマージされる。不明キー名・重複割り当ては警告して無視される
2. config: theme="light" が反映され、未指定・不正値は dark にフォールバックする
3. config: ファイル不存在で全デフォルト起動、パースエラーで警告+デフォルト継続
4. diffview: side-by-side の行ペアリングがゴールデン一致（context / 削除のみ / 追加のみ / 削除+追加ブロック / 余り行）
5. diffview: side-by-side でも折りたたみとガターマーカーが機能する
6. ui: `v` で unified ⇔ side-by-side が切り替わり、現在の hunk 位置が維持される
7. version: `--version` がビルド変数の値を出力する

## 受け入れ基準

- build / vet / test 全グリーン（M1〜M3のテストも壊さない）
- `--profile` の実測で first paint < 150ms（キャッシュ済みDB・10リポジトリ登録状態）
- 1万行 diff の side-by-side 表示でスクロールが引っかからない（テスト4のレンダリング時間も1秒以内目安）
- LICENSE がリポジトリルートに存在し、README が現状を正しく説明している

## コーディング方針（M1〜M3と同じ）

- コミットメッセージは `M4: <対象> — <要約>` 形式

## M5 への申し送り（未着手のまま残すもの）

- Specto Cloud（マネージド注釈プロキシ・レビュー統計・設定同期）と Pro 課金 — KPI（★1,000 / WAU 200 / 転換3%）通過後に設計
- 配布パイプライン（goreleaser / Homebrew tap / GitHub Actions）— 公開判断と同時に
