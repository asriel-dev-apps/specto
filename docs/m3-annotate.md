# Specto M3 詳細設計 — AI注釈 + 優先度スコア

作成: 2026-07-07 ／ ステータス: 実装待ち（system-design.md の M3 に対応。BYOK直接呼び出しのみ、Specto Cloud は M5）

## スコープ

入れる:

- **AI注釈生成（F4）**: 対象 diff から構造化注釈 {risks, intent_summary, test_impact} を生成し、`annotations` テーブルにキャッシュ
- **注釈パネル**: Review ビューで `a` — 注釈がなければ生成して表示、あればパネルをトグル
- **ガター表示**: リスク該当 hunk 行に severity 色マーカー
- **優先度スコア**: リスク・CI・差分サイズ・経過時間の合成値でキューを並べ替え
- **初回同意ダイアログ**: コード外部送信の初回に送信先・保持ポリシーを明示し、承諾を永続化

入れない:

- マネージド注釈（APIキー不要のクラウド経由）・レビュー統計・設定同期 → M5
- Claude API 以外のプロバイダ実装（抽象化の口だけ用意し、実装は Claude のみ）

## 技術スタック（M2からの追加分）

- `github.com/anthropics/anthropic-sdk-go` v1.56.0（公式SDK。認証は `ANTHROPIC_API_KEY` 環境変数を SDK が自動解決）
- 依存はこのリスト以外に追加しないこと。go.mod / go.sum は準備済み（オフライン解決可能）

## DB マイグレーション

- **version 3（M3）**: `CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)` — 同意フラグ等のキー値保存

`annotations` テーブルは M1 で作成済みのスキーマをそのまま使用開始する。

## 主要ロジック

### annotate パッケージ（新規）

プロバイダ抽象:

```go
type Annotator interface {
    Annotate(ctx context.Context, req Request) (*Annotation, error)
}
// Request: diff本文、リポジトリ名、項目タイトル、切り詰めメタ
// Annotation: Risks []Risk{File, LineStart, LineEnd, Severity, Reason} /
//             IntentSummary string / TestImpact {Affected, MissingCoverage []string}
```

実装は `claudeAnnotator` のみ。テストは Annotator をモックする（UI側）か、`option.WithBaseURL` で httptest サーバーに向ける（クライアント側）。

### Claude API 呼び出し

- モデル: 既定 `claude-opus-4-8`。環境変数 `SPECTO_ANNOTATE_MODEL` で上書き可
- 非ストリーミング `client.Messages.New`、`MaxTokens: 4096`、`thinking` は指定しない
- **構造化出力**（`output_config.format` の json_schema、`additionalProperties: false`）で以下スキーマを強制:

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["risks", "intent_summary", "test_impact"],
  "properties": {
    "risks": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["file", "line_start", "line_end", "severity", "reason"],
        "properties": {
          "file": {"type": "string"},
          "line_start": {"type": "integer"},
          "line_end": {"type": "integer"},
          "severity": {"type": "string", "enum": ["critical", "high", "medium", "low"]},
          "reason": {"type": "string"}
        }
      }
    },
    "intent_summary": {"type": "string"},
    "test_impact": {
      "type": "object",
      "additionalProperties": false,
      "required": ["affected", "missing_coverage"],
      "properties": {
        "affected": {"type": "array", "items": {"type": "string"}},
        "missing_coverage": {"type": "array", "items": {"type": "string"}}
      }
    }
  }
}
```

- プロンプト（system）: 「あなたはコードレビューの事前注釈エンジン。diff を読み、(1) セキュリティ・互換性破壊・エラーハンドリング欠落等のリスク箇所、(2) 変更意図の3行要約（日本語）、(3) テスト影響（影響を受けるテスト・カバレッジ欠落）を JSON で返す」相当を英語で記述。user メッセージに diff 本文
- レスポンス処理: `stop_reason == "refusal"` は「注釈を生成できませんでした」として扱う（content を読む前に必ず判定）。`max_tokens` 到達はエラー扱い。JSON パース失敗・スキーマ不一致は **1回だけリトライ**、再失敗でエラーを statusbar へ
- エラー分類: `errors.As(err, *anthropic.Error)` で 401（キー無効）/ 429（レート制限）を判別し、専用メッセージを表示

### コスト制御（入力上限）

- diff 本文が **300KB** を超える場合、ファイル単位で大きい順に間引き、上限内に収める。間引いたファイルは `[omitted: path (+N/-M)]` の一覧としてプロンプト末尾に明示
- 1項目あたりの生成は同時に1つ（連打防止。生成中は statusbar にスピナー表示）

### キャッシュ

- キーは `diff_hash`（M1定義: diff本文のSHA-256）。`annotations` に model / created_at と共に保存
- rebase 等で diff_hash が変われば自然にキャッシュミス→再生成。既存の古い注釈行は残してよい（容量は問題にならない）

### 初回同意ダイアログ

- `a` を初めて押したとき（settings に `annotate_consent` が無いとき）にダイアログ表示:
  「diff の内容が Anthropic API に送信されます（保存されません/ゼロ保持ではない点は Anthropic のポリシーに従う）。続行しますか? y/n」
- y: `settings['annotate_consent']='yes'` を保存して生成続行。n: 何も送信せず閉じる
- `ANTHROPIC_API_KEY` 未設定時は同意より先に「APIキー未設定」を表示

### 優先度スコア（core/priority 新規 or inventory 内）

```
score = 40*risk + 20*ci + 25*size + 15*age   （0〜100）
  risk: 注釈の最大 severity — critical:1.0 / high:0.8 / medium:0.5 / low:0.2 / 注釈なし:0.4
  ci:   FAILURE:1.0 / PENDING:0.5 / なし:0.4 / SUCCESS:0.2
  size: min(1, log10(added+deleted+1)/4)
  age:  min(1, 経過時間[h]/48)
```

- inventory 更新時と注釈生成後に再計算し `review_items.priority_score` に保存
- キュー並び順を「snoozed が末尾 → priority_score 降順 → updated_at 降順」に変更
- Queue 行にスコアとリスク summary（最大 severity と件数）を表示

### 注釈パネル / ガター（ui + diffview）

- `a`: 注釈パネル（意図要約 / リスク一覧 / テスト影響）を Review ビュー右 or 下に表示。再度 `a` で閉じる
- リスクの `file` + `line_start..line_end` に該当する hunk 行のガターに severity 色マーカー（critical/high=赤系, medium=黄系, low=青系）
- 注釈済み項目は Queue 行にもリスク表示

## キーマップ（M3追加分）

| 画面 | キー | 動作 |
|---|---|---|
| Review | `a` | 注釈生成/パネルトグル |
| Queue | `a` | 選択項目の注釈を生成（開かずに事前生成） |

## テスト（必須ケース）

ネットワークは使わない。クライアント側テストは `option.WithBaseURL` で `httptest.Server` に向ける。UI側テストは Annotator インターフェースをモック。

1. annotate: リクエストが json_schema 付き構造化出力で構築され、正常レスポンスがパースされて Annotation になる（httptest）
2. annotate: 不正JSONレスポンスで1回リトライし、2回目も失敗したらエラーを返す（httptest、呼び出し回数を検証）
3. annotate: `diff_hash` がキャッシュ済みなら API を呼ばない（呼び出しカウンタ0）
4. annotate: 300KB 超の diff がファイル単位で切り詰められ、omitted 一覧がプロンプトに含まれる
5. store: annotations の upsert と、settings の読み書き（user_version 2→3 マイグレーション含む）
6. priority: スコア式のゴールデン（critical注釈が支配的 / CI FAILURE がブースト / 未注釈はニュートラル0.4 / snoozed は常に末尾）
7. ui: 初回 `a` で同意ダイアログ → n で送信ゼロ、y で settings 保存 + 生成実行（モックAnnotator）
8. ui: 注釈取得後にパネルが表示され、該当行のガターにマーカーが付く

## 受け入れ基準

- build / vet / test 全グリーン（M1/M2のテストも壊さない）
- `ANTHROPIC_API_KEY` を設定した実環境で、実 diff に対して `a` → 数秒で注釈パネルが表示される
- キーなし・オフラインでも従来機能はすべて動作し、`a` だけが明示的なエラーになる
- 同意前にコードが外部送信されないこと（テスト7で担保）

## コーディング方針（M1/M2と同じ + 追加）

- `stop_reason` の判定を content 読み出しより先に行う
- APIキーをログ・エラーメッセージに出さない
- コミットメッセージは `M3: <対象> — <要約>` 形式

## M4 への申し送り

- 注釈パネルのレイアウトは M4 のテーマ/side-by-side 導入時に崩れないよう、幅計算を viewport 共通ヘルパに寄せておく
- `SPECTO_ANNOTATE_MODEL` は M4 の設定ファイル（config.toml）にも載せる
