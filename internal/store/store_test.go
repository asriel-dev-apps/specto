package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestReviewItemUpsertIsIdempotent(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	repo, err := db.UpsertRepo(ctx, "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	item := ReviewItem{RepoID: repo.ID, Kind: "worktree", Ref: "/tmp/wt", Title: "one", UpdatedAt: 1}
	if _, err := db.UpsertReviewItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	item.Title = "two"
	if _, err := db.UpsertReviewItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	n, err := db.CountReviewItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("count=%d, want 1", n)
	}
}

func TestMigrateVersionOneToTwoKeepsRowsAndAddsSnooze(t *testing.T) {
	path := filepath.Join(t.TempDir(), "specto.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`
CREATE TABLE repos (
  id INTEGER PRIMARY KEY,
  path TEXT UNIQUE NOT NULL,
  github_owner TEXT, github_name TEXT
);
CREATE TABLE review_items (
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
CREATE TABLE annotations (
  diff_hash TEXT PRIMARY KEY,
  risks_json TEXT NOT NULL,
  intent_summary TEXT NOT NULL,
  test_impact_json TEXT NOT NULL,
  model TEXT, created_at INTEGER
);
CREATE TABLE comments (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES review_items(id),
  file TEXT, line INTEGER,
  body TEXT NOT NULL,
  state TEXT NOT NULL
);
INSERT INTO repos(id, path) VALUES(1, '/tmp/repo');
INSERT INTO review_items(repo_id, kind, ref, title, updated_at) VALUES(1, 'worktree', 'wt', 'wt', 1);
PRAGMA user_version = 1;
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ok, err := db.HasColumn(context.Background(), "review_items", "snoozed_at")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("snoozed_at column missing")
	}
	v, err := db.UserVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v != 3 {
		t.Fatalf("user_version=%d, want 3", v)
	}
	n, err := db.CountReviewItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("row count=%d, want 1", n)
	}
}

func TestAnnotationsUpsertSettingsAndVersionThreeMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "specto.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`
CREATE TABLE repos (
  id INTEGER PRIMARY KEY,
  path TEXT UNIQUE NOT NULL,
  github_owner TEXT, github_name TEXT
);
CREATE TABLE review_items (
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
CREATE TABLE annotations (
  diff_hash TEXT PRIMARY KEY,
  risks_json TEXT NOT NULL,
  intent_summary TEXT NOT NULL,
  test_impact_json TEXT NOT NULL,
  model TEXT, created_at INTEGER
);
CREATE TABLE comments (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES review_items(id),
  file TEXT, line INTEGER,
  body TEXT NOT NULL,
  state TEXT NOT NULL
);
PRAGMA user_version = 2;
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	v, err := db.UserVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v != 3 {
		t.Fatalf("user_version=%d, want 3", v)
	}
	if err := db.SetSetting(ctx, "annotate_consent", "yes"); err != nil {
		t.Fatal(err)
	}
	value, ok, err := db.GetSetting(ctx, "annotate_consent")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || value != "yes" {
		t.Fatalf("setting value=%q ok=%v", value, ok)
	}
	want := Annotation{
		Risks:         []Risk{{File: "a.go", LineStart: 1, LineEnd: 2, Severity: "critical", Reason: "risk"}},
		IntentSummary: "summary",
		TestImpact:    TestImpact{Affected: []string{"TestA"}, MissingCoverage: []string{"edge"}},
		Model:         "model",
		CreatedAt:     10,
	}
	if err := db.UpsertAnnotation(ctx, "hash", want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.GetAnnotation(ctx, "hash")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got.IntentSummary != want.IntentSummary || len(got.Risks) != 1 || got.Risks[0].Severity != "critical" || got.TestImpact.MissingCoverage[0] != "edge" {
		t.Fatalf("annotation=%#v ok=%v", got, ok)
	}
}

func TestSnoozeOrdersLastAndDiffHashChangeClears(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	repo, err := db.UpsertRepo(ctx, "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.UpsertReviewItem(ctx, ReviewItem{RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", DiffHash: "a", UpdatedAt: 30})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertReviewItem(ctx, ReviewItem{RepoID: repo.ID, Kind: "worktree", Ref: "two", Title: "two", DiffHash: "b", UpdatedAt: 20}); err != nil {
		t.Fatal(err)
	}
	if err := db.ToggleSnooze(ctx, id, 100); err != nil {
		t.Fatal(err)
	}
	items, err := db.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Ref != "two" || items[1].Ref != "one" || items[1].SnoozedAt == nil {
		t.Fatalf("unexpected snooze order: %#v", items)
	}
	if _, err := db.UpsertReviewItem(ctx, ReviewItem{RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", DiffHash: "changed", UpdatedAt: 40}); err != nil {
		t.Fatal(err)
	}
	items, err = db.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Ref != "one" || items[0].SnoozedAt != nil {
		t.Fatalf("snooze not cleared on diff change: %#v", items)
	}
}

func TestCommentsCreateDeleteAndStateTransitions(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	repo, err := db.UpsertRepo(ctx, "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	itemID, err := db.UpsertReviewItem(ctx, ReviewItem{RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", UpdatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	deleteID, err := db.CreateComment(ctx, itemID, "a.go", 1, "delete")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateComment(ctx, itemID, "b.go", 2, "submit"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteComment(ctx, deleteID); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateCommentState(ctx, itemID, "draft", "submitted"); err != nil {
		t.Fatal(err)
	}
	comments, err := db.ListComments(ctx, itemID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].State != "submitted" {
		t.Fatalf("comments after submit: %#v", comments)
	}
	if _, err := db.CreateComment(ctx, itemID, "c.go", 3, "feedback"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateCommentState(ctx, itemID, "draft", "fed_back"); err != nil {
		t.Fatal(err)
	}
	comments, err = db.ListComments(ctx, itemID, "fed_back")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].Body != "feedback" {
		t.Fatalf("fed_back comments: %#v", comments)
	}
}

func TestQueueOrdersByUpdatedAtDescending(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	repo, err := db.UpsertRepo(ctx, "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []ReviewItem{
		{RepoID: repo.ID, Kind: "worktree", Ref: "old", Title: "old", UpdatedAt: 10},
		{RepoID: repo.ID, Kind: "worktree", Ref: "new", Title: "new", UpdatedAt: 20},
	} {
		if _, err := db.UpsertReviewItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	items, err := db.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Ref != "new" || items[1].Ref != "old" {
		t.Fatalf("unexpected order: %#v", items)
	}
}
