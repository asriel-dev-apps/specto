package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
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
}

type DB struct {
	sql *sql.DB
}

func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "metsuke", "metsuke.db"), nil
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
	_, err := db.sql.ExecContext(ctx, `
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
`)
	return err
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
INSERT INTO review_items(repo_id, kind, ref, title, diff_hash, size_added, size_deleted, agent, ci_state, review_state, priority_score, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(repo_id, kind, ref) DO UPDATE SET
  title=excluded.title,
  diff_hash=excluded.diff_hash,
  size_added=excluded.size_added,
  size_deleted=excluded.size_deleted,
  agent=excluded.agent,
  ci_state=excluded.ci_state,
  review_state=excluded.review_state,
  priority_score=excluded.priority_score,
  updated_at=excluded.updated_at
`, item.RepoID, item.Kind, item.Ref, item.Title, item.DiffHash, item.SizeAdded, item.SizeDeleted, nullString(item.Agent), nullString(item.CIState), nullString(item.ReviewState), item.PriorityScore, item.UpdatedAt)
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
       COALESCE(ri.ci_state, ''), COALESCE(ri.review_state, ''), COALESCE(ri.priority_score, 0), ri.updated_at
FROM review_items ri
JOIN repos r ON r.id = ri.repo_id
ORDER BY ri.updated_at DESC, ri.id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []ReviewItem
	for rows.Next() {
		var it ReviewItem
		if err := rows.Scan(&it.ID, &it.RepoID, &it.RepoPath, &it.Kind, &it.Ref, &it.Title, &it.DiffHash, &it.SizeAdded, &it.SizeDeleted, &it.Agent, &it.CIState, &it.ReviewState, &it.PriorityScore, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.RepoName = filepath.Base(it.RepoPath)
		items = append(items, it)
	}
	return items, rows.Err()
}

func (db *DB) DeleteMissingReviewItems(ctx context.Context, repoID int64, kind string, refs []string) error {
	if len(refs) == 0 {
		_, err := db.sql.ExecContext(ctx, `DELETE FROM review_items WHERE repo_id = ? AND kind = ?`, repoID, kind)
		return err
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM review_items WHERE repo_id = ? AND kind = ? AND ref = ?`, repoID, kind, ref); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) CountReviewItems(ctx context.Context) (int, error) {
	var n int
	err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_items`).Scan(&n)
	return n, err
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
