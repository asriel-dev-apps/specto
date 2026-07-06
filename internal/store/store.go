package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Repo struct {
	ID          int64
	Path        string
	GitHubOwner *string
	GitHubName  *string
}

type ReviewItem struct {
	ID            int64
	RepoID        int64
	RepoPath      string
	RepoName      string
	Kind          string
	Ref           string
	Title         string
	DiffHash      string
	SizeAdded     int
	SizeDeleted   int
	Agent         string
	CIState       string
	ReviewState   string
	PriorityScore float64
	UpdatedAt     int64
	SnoozedAt     *int64
	CommentCount  int
	DraftCount    int
	RiskSeverity  string
	RiskCount     int
}

type DB struct {
	sql *sql.DB
}

type Comment struct {
	ID     int64
	ItemID int64
	File   string
	Line   int
	Body   string
	State  string
}

var ErrNotFound = sql.ErrNoRows

type Risk struct {
	File      string `json:"file"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
	Severity  string `json:"severity"`
	Reason    string `json:"reason"`
}

type TestImpact struct {
	Affected        []string `json:"affected"`
	MissingCoverage []string `json:"missing_coverage"`
}

type Annotation struct {
	Risks         []Risk
	IntentSummary string
	TestImpact    TestImpact
	Model         string
	CreatedAt     int64
}

func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "specto", "specto.db"), nil
}

func OpenDefault() (*DB, error) {
	p, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	return Open(p)
}

func Open(path string) (*DB, error) {
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	raw.SetMaxOpenConns(1)
	db := &DB{sql: raw}
	if err := db.Init(context.Background()); err != nil {
		raw.Close()
		return nil, err
	}
	return db, nil
}

func OpenMemory(t time.Time) (*DB, error) {
	_ = t
	return Open(":memory:")
}

func (db *DB) Close() error {
	return db.sql.Close()
}

func (db *DB) Init(ctx context.Context) error {
	hasReviewItems, err := db.tableExists(ctx, "review_items")
	if err != nil {
		return err
	}
	_, err = db.sql.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS repos (
  id INTEGER PRIMARY KEY,
  path TEXT UNIQUE NOT NULL,
  github_owner TEXT, github_name TEXT
);

CREATE TABLE IF NOT EXISTS review_items (
  id INTEGER PRIMARY KEY,
  repo_id INTEGER NOT NULL REFERENCES repos(id),
  kind TEXT NOT NULL,
  ref TEXT NOT NULL,
  title TEXT,
  diff_hash TEXT,
  size_added INTEGER, size_deleted INTEGER,
  agent TEXT,
  ci_state TEXT, review_state TEXT,
  priority_score REAL,
  updated_at INTEGER NOT NULL,
  snoozed_at INTEGER,
  UNIQUE(repo_id, kind, ref)
);

CREATE TABLE IF NOT EXISTS annotations (
  diff_hash TEXT PRIMARY KEY,
  risks_json TEXT NOT NULL,
  intent_summary TEXT NOT NULL,
  test_impact_json TEXT NOT NULL,
  model TEXT, created_at INTEGER
);

CREATE TABLE IF NOT EXISTS comments (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES review_items(id),
  file TEXT, line INTEGER,
  body TEXT NOT NULL,
  state TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}
	if !hasReviewItems {
		_, err = db.sql.ExecContext(ctx, `PRAGMA user_version = 3`)
		return err
	}
	return db.migrate(ctx)
}

func (db *DB) UpsertRepo(ctx context.Context, path string, owner, name *string) (Repo, error) {
	_, err := db.sql.ExecContext(ctx, `
INSERT INTO repos(path, github_owner, github_name) VALUES(?, ?, ?)
ON CONFLICT(path) DO UPDATE SET github_owner=excluded.github_owner, github_name=excluded.github_name
`, path, owner, name)
	if err != nil {
		return Repo{}, err
	}
	return db.repoByPath(ctx, path)
}

func (db *DB) repoByPath(ctx context.Context, path string) (Repo, error) {
	var r Repo
	err := db.sql.QueryRowContext(ctx, `SELECT id, path, github_owner, github_name FROM repos WHERE path = ?`, path).
		Scan(&r.ID, &r.Path, &r.GitHubOwner, &r.GitHubName)
	return r, err
}

func (db *DB) ListRepos(ctx context.Context) ([]Repo, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id, path, github_owner, github_name FROM repos ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var repos []Repo
	for rows.Next() {
		var r Repo
		if err := rows.Scan(&r.ID, &r.Path, &r.GitHubOwner, &r.GitHubName); err != nil {
			return nil, err
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

func (db *DB) RemoveRepo(ctx context.Context, path string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM repos WHERE path = ?`, path).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE item_id IN (SELECT id FROM review_items WHERE repo_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM review_items WHERE repo_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM repos WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) UpsertReviewItem(ctx context.Context, item ReviewItem) (int64, error) {
	_, err := db.sql.ExecContext(ctx, `
INSERT INTO review_items(repo_id, kind, ref, title, diff_hash, size_added, size_deleted, agent, ci_state, review_state, priority_score, updated_at, snoozed_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(repo_id, kind, ref) DO UPDATE SET
  title=excluded.title,
  diff_hash=excluded.diff_hash,
  size_added=excluded.size_added,
  size_deleted=excluded.size_deleted,
  agent=excluded.agent,
  ci_state=excluded.ci_state,
  review_state=excluded.review_state,
  priority_score=excluded.priority_score,
  updated_at=excluded.updated_at,
  snoozed_at=CASE
    WHEN COALESCE(review_items.diff_hash, '') <> COALESCE(excluded.diff_hash, '') THEN NULL
    ELSE review_items.snoozed_at
  END
`, item.RepoID, item.Kind, item.Ref, item.Title, item.DiffHash, item.SizeAdded, item.SizeDeleted, nullString(item.Agent), nullString(item.CIState), nullString(item.ReviewState), item.PriorityScore, item.UpdatedAt, item.SnoozedAt)
	if err != nil {
		return 0, err
	}
	var id int64
	err = db.sql.QueryRowContext(ctx, `SELECT id FROM review_items WHERE repo_id = ? AND kind = ? AND ref = ?`, item.RepoID, item.Kind, item.Ref).Scan(&id)
	return id, err
}

func (db *DB) Queue(ctx context.Context) ([]ReviewItem, error) {
	rows, err := db.sql.QueryContext(ctx, `
SELECT ri.id, ri.repo_id, r.path, ri.kind, ri.ref, COALESCE(ri.title, ''), COALESCE(ri.diff_hash, ''),
       COALESCE(ri.size_added, 0), COALESCE(ri.size_deleted, 0), COALESCE(ri.agent, ''),
       COALESCE(ri.ci_state, ''), COALESCE(ri.review_state, ''), COALESCE(ri.priority_score, 0), ri.updated_at,
       ri.snoozed_at, COUNT(c.id), SUM(CASE WHEN c.state = 'draft' THEN 1 ELSE 0 END),
       COALESCE(a.risks_json, '')
FROM review_items ri
JOIN repos r ON r.id = ri.repo_id
LEFT JOIN comments c ON c.item_id = ri.id
LEFT JOIN annotations a ON a.diff_hash = ri.diff_hash
GROUP BY ri.id
ORDER BY (ri.snoozed_at IS NOT NULL) ASC, COALESCE(ri.priority_score, 0) DESC, ri.updated_at DESC, ri.id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []ReviewItem
	for rows.Next() {
		var it ReviewItem
		var snoozed sql.NullInt64
		var commentCount, draftCount sql.NullInt64
		var risksJSON string
		if err := rows.Scan(&it.ID, &it.RepoID, &it.RepoPath, &it.Kind, &it.Ref, &it.Title, &it.DiffHash, &it.SizeAdded, &it.SizeDeleted, &it.Agent, &it.CIState, &it.ReviewState, &it.PriorityScore, &it.UpdatedAt, &snoozed, &commentCount, &draftCount, &risksJSON); err != nil {
			return nil, err
		}
		if snoozed.Valid {
			it.SnoozedAt = &snoozed.Int64
		}
		it.CommentCount = int(commentCount.Int64)
		it.DraftCount = int(draftCount.Int64)
		it.RepoName = filepath.Base(it.RepoPath)
		it.RiskSeverity, it.RiskCount = riskSummary(risksJSON)
		items = append(items, it)
	}
	return items, rows.Err()
}

func (db *DB) DeleteMissingReviewItems(ctx context.Context, repoID int64, kind string, refs []string) error {
	if len(refs) == 0 {
		tx, err := db.sql.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE item_id IN (SELECT id FROM review_items WHERE repo_id = ? AND kind = ?)`, repoID, kind); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM review_items WHERE repo_id = ? AND kind = ?`, repoID, kind); err != nil {
			return err
		}
		return tx.Commit()
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	keep := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		keep[ref] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx, `SELECT ref FROM review_items WHERE repo_id = ? AND kind = ?`, repoID, kind)
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			rows.Close()
			return err
		}
		if _, ok := keep[ref]; !ok {
			stale = append(stale, ref)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, ref := range stale {
		if _, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE item_id IN (SELECT id FROM review_items WHERE repo_id = ? AND kind = ? AND ref = ?)`, repoID, kind, ref); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM review_items WHERE repo_id = ? AND kind = ? AND ref = ?`, repoID, kind, ref); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) ToggleSnooze(ctx context.Context, itemID int64, now int64) error {
	_, err := db.sql.ExecContext(ctx, `
UPDATE review_items
SET snoozed_at = CASE WHEN snoozed_at IS NULL THEN ? ELSE NULL END
WHERE id = ?
`, now, itemID)
	return err
}

func (db *DB) UpdateReviewState(ctx context.Context, itemID int64, state string) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE review_items SET review_state = ? WHERE id = ?`, state, itemID)
	return err
}

func (db *DB) UpdatePriorityScore(ctx context.Context, itemID int64, score float64) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE review_items SET priority_score = ? WHERE id = ?`, score, itemID)
	return err
}

func (db *DB) GetReviewItem(ctx context.Context, itemID int64) (ReviewItem, error) {
	rows, err := db.sql.QueryContext(ctx, `
SELECT ri.id, ri.repo_id, r.path, ri.kind, ri.ref, COALESCE(ri.title, ''), COALESCE(ri.diff_hash, ''),
       COALESCE(ri.size_added, 0), COALESCE(ri.size_deleted, 0), COALESCE(ri.agent, ''),
       COALESCE(ri.ci_state, ''), COALESCE(ri.review_state, ''), COALESCE(ri.priority_score, 0), ri.updated_at,
       ri.snoozed_at, 0, 0, COALESCE(a.risks_json, '')
FROM review_items ri
JOIN repos r ON r.id = ri.repo_id
LEFT JOIN annotations a ON a.diff_hash = ri.diff_hash
WHERE ri.id = ?
`, itemID)
	if err != nil {
		return ReviewItem{}, err
	}
	defer rows.Close()
	items, err := scanItems(rows)
	if err != nil {
		return ReviewItem{}, err
	}
	if len(items) == 0 {
		return ReviewItem{}, ErrNotFound
	}
	return items[0], nil
}

func (db *DB) CreateComment(ctx context.Context, itemID int64, file string, line int, body string) (int64, error) {
	res, err := db.sql.ExecContext(ctx, `
INSERT INTO comments(item_id, file, line, body, state) VALUES(?, ?, ?, ?, 'draft')
`, itemID, file, line, body)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (db *DB) DeleteComment(ctx context.Context, id int64) error {
	_, err := db.sql.ExecContext(ctx, `DELETE FROM comments WHERE id = ? AND state = 'draft'`, id)
	return err
}

func (db *DB) ListComments(ctx context.Context, itemID int64, state string) ([]Comment, error) {
	var rows *sql.Rows
	var err error
	if state == "" {
		rows, err = db.sql.QueryContext(ctx, `SELECT id, item_id, COALESCE(file, ''), COALESCE(line, 0), body, state FROM comments WHERE item_id = ? ORDER BY file, line, id`, itemID)
	} else {
		rows, err = db.sql.QueryContext(ctx, `SELECT id, item_id, COALESCE(file, ''), COALESCE(line, 0), body, state FROM comments WHERE item_id = ? AND state = ? ORDER BY file, line, id`, itemID, state)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var comments []Comment
	for rows.Next() {
		var c Comment
		if err := rows.Scan(&c.ID, &c.ItemID, &c.File, &c.Line, &c.Body, &c.State); err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	return comments, rows.Err()
}

func (db *DB) UpdateCommentState(ctx context.Context, itemID int64, from, to string) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE comments SET state = ? WHERE item_id = ? AND state = ?`, to, itemID, from)
	return err
}

func (db *DB) UpsertAnnotation(ctx context.Context, diffHash string, ann Annotation) error {
	risks, err := json.Marshal(ann.Risks)
	if err != nil {
		return err
	}
	impact, err := json.Marshal(ann.TestImpact)
	if err != nil {
		return err
	}
	_, err = db.sql.ExecContext(ctx, `
INSERT INTO annotations(diff_hash, risks_json, intent_summary, test_impact_json, model, created_at)
VALUES(?, ?, ?, ?, ?, ?)
ON CONFLICT(diff_hash) DO UPDATE SET
  risks_json=excluded.risks_json,
  intent_summary=excluded.intent_summary,
  test_impact_json=excluded.test_impact_json,
  model=excluded.model,
  created_at=excluded.created_at
`, diffHash, string(risks), ann.IntentSummary, string(impact), nullString(ann.Model), ann.CreatedAt)
	return err
}

func (db *DB) GetAnnotation(ctx context.Context, diffHash string) (Annotation, bool, error) {
	var risksJSON, impactJSON string
	var ann Annotation
	err := db.sql.QueryRowContext(ctx, `
SELECT risks_json, intent_summary, test_impact_json, COALESCE(model, ''), COALESCE(created_at, 0)
FROM annotations WHERE diff_hash = ?
`, diffHash).Scan(&risksJSON, &ann.IntentSummary, &impactJSON, &ann.Model, &ann.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Annotation{}, false, nil
	}
	if err != nil {
		return Annotation{}, false, err
	}
	if err := json.Unmarshal([]byte(risksJSON), &ann.Risks); err != nil {
		return Annotation{}, false, err
	}
	if err := json.Unmarshal([]byte(impactJSON), &ann.TestImpact); err != nil {
		return Annotation{}, false, err
	}
	return ann, true, nil
}

func (db *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := db.sql.ExecContext(ctx, `
INSERT INTO settings(key, value) VALUES(?, ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value
`, key, value)
	return err
}

func (db *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (db *DB) CountReviewItems(ctx context.Context) (int, error) {
	var n int
	err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_items`).Scan(&n)
	return n, err
}

func (db *DB) UserVersion(ctx context.Context) (int, error) {
	var v int
	err := db.sql.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v)
	return v, err
}

func (db *DB) HasColumn(ctx context.Context, table, column string) (bool, error) {
	rows, err := db.sql.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (db *DB) tableExists(ctx context.Context, table string) (bool, error) {
	var n int
	err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
	return n > 0, err
}

func (db *DB) migrate(ctx context.Context) error {
	v, err := db.UserVersion(ctx)
	if err != nil {
		return err
	}
	if v == 0 {
		v = 1
	}
	if v < 2 {
		ok, err := db.HasColumn(ctx, "review_items", "snoozed_at")
		if err != nil {
			return err
		}
		if !ok {
			if _, err := db.sql.ExecContext(ctx, `ALTER TABLE review_items ADD COLUMN snoozed_at INTEGER`); err != nil {
				return err
			}
		}
		if _, err := db.sql.ExecContext(ctx, `PRAGMA user_version = 2`); err != nil {
			return err
		}
		v = 2
	}
	if v < 3 {
		if _, err := db.sql.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
			return err
		}
		if _, err := db.sql.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
			return err
		}
	}
	return nil
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func scanItems(rows *sql.Rows) ([]ReviewItem, error) {
	var items []ReviewItem
	for rows.Next() {
		var it ReviewItem
		var snoozed sql.NullInt64
		var commentCount, draftCount sql.NullInt64
		var risksJSON string
		if err := rows.Scan(&it.ID, &it.RepoID, &it.RepoPath, &it.Kind, &it.Ref, &it.Title, &it.DiffHash, &it.SizeAdded, &it.SizeDeleted, &it.Agent, &it.CIState, &it.ReviewState, &it.PriorityScore, &it.UpdatedAt, &snoozed, &commentCount, &draftCount, &risksJSON); err != nil {
			return nil, err
		}
		if snoozed.Valid {
			it.SnoozedAt = &snoozed.Int64
		}
		it.CommentCount = int(commentCount.Int64)
		it.DraftCount = int(draftCount.Int64)
		it.RepoName = filepath.Base(it.RepoPath)
		it.RiskSeverity, it.RiskCount = riskSummary(risksJSON)
		items = append(items, it)
	}
	return items, rows.Err()
}

func riskSummary(raw string) (string, int) {
	if raw == "" {
		return "", 0
	}
	var risks []Risk
	if err := json.Unmarshal([]byte(raw), &risks); err != nil || len(risks) == 0 {
		return "", 0
	}
	best := ""
	for _, r := range risks {
		if severityRank(r.Severity) > severityRank(best) {
			best = r.Severity
		}
	}
	return best, len(risks)
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}
