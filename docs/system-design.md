# Metsuke システム設計書

作成: 2026-07-05 ／ ステータス: ドラフト（product-spec.md に対応）

## 技術選定

- **言語/TUI**: Go + Bubble Tea (+ lipgloss / bubbles)
  - 理由: 単一バイナリ配布、起動速度・入力レイテンシ要件（<150ms）を満たす、TUIエコシステムが最も厚い。将来 wish で `ssh metsuke.dev` デモ配信も可能（マーケティング資産）
  - 代替: Rust + ratatui（性能は上だが開発速度で Go を優先。ホットパスで問題が出た箇所のみ再検討）
- **ローカル状態**: SQLite（単一ファイル、`~/.local/share/metsuke/`）
- **git操作**: `git` CLI のサブプロセス実行（worktree/diff/merge は git 本体に委譲し互換性問題を回避。ライブラリ内蔵はしない）
- **GitHub**: GraphQL API（PRキュー一括取得、ETag/If-None-Modifiedでポーリング節約）。認証は `gh auth token` を再利用し、無ければ device flow
- **LLM**: プロバイダ抽象化レイヤー（Claude API 既定 / OpenAI / ローカル / 無効）。Pro はクラウド経由のマネージド呼び出し、BYOK は直接呼び出し

## 全体構成

```
┌──────────────────────────── metsuke (単一バイナリ) ────────────────────────────┐
│  ui/        Bubble Tea ビュー: Queue / Review / Detail / Settings              │
│  core/      inventory: worktree列挙 + PR取得 → 統合キュー (SQLite)             │
│             priority: 優先度スコア合成 (リスク/サイズ/経過時間/CI)             │
│  review/    diff parser (hunk分割), renderer, comment store                   │
│  annotate/  LLM client, プロンプト, 構造化出力検証, diff-hashキャッシュ        │
│  actions/   GitHub review submit / merge, agent feedback writer               │
│  watch/     fsnotify (worktree変化), PRポーリング                             │
└────────────────────────────────────────────────────────────────────────────────┘
                     │ (Pro のみ, オプトイン)
              [Metsuke Cloud]  マネージドAI注釈プロキシ / 設定同期 / レビュー統計
```

クラウドは薄いプロキシ+集計のみ。コード本文はAI注釈の推論時にのみ通過し、保存しない（この不保存をプライバシーポリシーの中心に置く）。

## データモデル（SQLite）

```sql
CREATE TABLE repos (
  id INTEGER PRIMARY KEY,
  path TEXT UNIQUE NOT NULL,          -- ローカルクローンのルート
  github_owner TEXT, github_name TEXT -- NULL可（ローカルのみのリポジトリ）
);

CREATE TABLE review_items (
  id INTEGER PRIMARY KEY,
  repo_id INTEGER NOT NULL REFERENCES repos(id),
  kind TEXT NOT NULL,                 -- 'worktree' | 'pr'
  ref TEXT NOT NULL,                  -- worktreeパス or PR番号
  title TEXT,
  diff_hash TEXT,                     -- 注釈キャッシュのキー
  size_added INTEGER, size_deleted INTEGER,
  agent TEXT,                         -- 'claude-code' | 'codex' | NULL（検出できた場合）
  ci_state TEXT, review_state TEXT,   -- open/approved/changes_requested/merged/dismissed
  priority_score REAL,
  updated_at INTEGER NOT NULL,
  UNIQUE(repo_id, kind, ref)
);

CREATE TABLE annotations (
  diff_hash TEXT PRIMARY KEY,
  risks_json TEXT NOT NULL,           -- [{file, line_start, line_end, severity, reason}]
  intent_summary TEXT NOT NULL,
  test_impact_json TEXT NOT NULL,     -- {affected: [...], missing_coverage: [...]}
  model TEXT, created_at INTEGER
);

CREATE TABLE comments (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES review_items(id),
  file TEXT, line INTEGER,
  body TEXT NOT NULL,
  state TEXT NOT NULL                 -- 'draft' | 'submitted' | 'fed_back'
);
```

## 主要フロー

### 起動〜トリアージ
1. `metsuke` 起動 → SQLiteから前回状態を即描画（体感ゼロ起動）
2. 並行で inventory 更新: 各repoの `git worktree list --porcelain` + `git diff --stat` / GitHub GraphQL でPR一覧
3. priority で並べ替えて Queue ビュー更新。注釈済み項目はリスクsummaryを行内表示

### レビュー
1. 項目選択 → diff を hunk 分割してレンダリング。`j/k` hunk移動、`J/K` ファイル移動、`v` side-by-side、`za` 折りたたみ
2. 注釈があれば該当 hunk に severity 色のガター表示。`a` で注釈パネル（意図要約/リスク/テスト影響）
3. `c` でインラインコメント（draft保存）

### アクション
- PR項目: `R` でレビュー送信（approve / request-changes / comment）、`M` でマージ（確認ダイアログ）
- worktree項目: `F` で**エージェント差し戻し** — draftコメントを `.metsuke/feedback.md` に構造化出力:
  ```markdown
  # Review feedback (metsuke)
  ## src/foo.ts:42-58
  この分岐は X の場合に未処理。テスト追加も必要。
  ```
  Claude Code / Codex にそのままプロンプトとして渡せる形式。将来 hooks 連携で自動注入
- `S` でスキップ（優先度を下げて後回し）

### AI注釈（F4）
1. 対象diffを hunk 単位に分割、大きい場合はファイル単位に段階化（コスト制御。1差分あたりの入力上限を設ける）
2. 構造化出力（JSON Schema強制）で {risks, intent_summary, test_impact} を取得。検証失敗はリトライ1回
3. `diff_hash` でキャッシュ。rebase等で差分が変わったら再生成
4. 呼び出し経路: Pro=Metsuke Cloud経由（APIキー不要・クレジット消費）、BYOK=ローカルから直接

## セキュリティ / プライバシー

- GitHubトークンは gh CLI に委譲（自前保存しない）。BYOK キーはOSキーチェーン
- コードの外部送信は F4 実行時のみ。初回実行時に送信先とデータ保持ポリシーを明示するダイアログ
- Metsuke Cloud はコード本文・差分を永続化しない（注釈結果とメタデータのみ）

## MVPマイルストーン

- **M1**: inventory + Queue + Review ビュー（読み取り専用、AIなし）。自分の並列worktree環境でドッグフーディング開始
- **M2**: アクション一式（GitHubレビュー投稿・マージ・エージェント差し戻し）
- **M3**: AI注釈（BYOK直接呼び出しのみ）+ 優先度スコア
- **M4**: 磨き込み（速度計測・キーマップ設定・テーマ）→ OSS公開 + Show HN
- **M5**（KPI達成後）: Metsuke Cloud（マネージド注釈・統計・同期）= Pro 課金開始

M1〜M4 で4〜6週想定。課金インフラは KPI 通過後にしか作らない（先に配布とコミュニティ）。

## テスト方針

- core/review: 固定リポジトリfixtureに対するゴールデンテスト（worktree列挙・hunk分割・優先度）
- annotate: スキーマ検証・キャッシュ・コスト上限のユニットテスト。LLM応答はモック
- ui: Bubble Tea の update関数をイベント列で駆動する状態遷移テスト（キーマップ・画面遷移）
- E2E: テスト用GitHubリポジトリに対する gh モック層経由のシナリオテスト

## 未決事項（実装前に決める）

1. エージェント検出の方法（worktreeブランチ名規約 / Claude Code hooks / プロセス検出のどこまでやるか）— M1では「検出できたら表示」の緩い扱い
2. Metsuke Cloud の基盤（Workers+D1 が個人的推奨だが M5 時点で再評価）
3. side-by-side レンダリングの実装コスト（M1では unified のみでも可）
