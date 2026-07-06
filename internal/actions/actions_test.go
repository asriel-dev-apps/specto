package actions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asriel-dev-apps/specto/internal/store"
)

type fakeMerger struct {
	review ReviewRequest
	merge  bool
	err    error
}

func (f *fakeMerger) SubmitReview(_ context.Context, _ string, _ string, _ int, req ReviewRequest) error {
	f.review = req
	return f.err
}

func (f *fakeMerger) MergePullRequest(context.Context, string, string, int) error {
	f.merge = true
	return f.err
}

func TestWriteFeedbackGolden(t *testing.T) {
	ctx := context.Background()
	db, item := actionFixture(t, t.TempDir(), "worktree")
	for _, c := range []struct {
		file string
		line int
		body string
	}{
		{"src/bar.ts", 10, "命名が仕様と不一致。"},
		{"src/foo.ts", 42, "この分岐は X の場合に未処理。テスト追加も必要。"},
	} {
		if _, err := db.CreateComment(ctx, item.ID, c.file, c.line, c.body); err != nil {
			t.Fatal(err)
		}
	}
	path, err := WriteFeedback(ctx, db, item)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Review feedback (specto)\n\n" +
		"## src/bar.ts:10\n" +
		"命名が仕様と不一致。\n\n" +
		"## src/foo.ts:42\n" +
		"この分岐は X の場合に未処理。テスト追加も必要。\n\n"
	if string(got) != want {
		t.Fatalf("feedback mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	comments, err := db.ListComments(ctx, item.ID, "fed_back")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("fed_back comments=%d, want 2", len(comments))
	}
}

func TestSubmitReviewPayloadAndState(t *testing.T) {
	ctx := context.Background()
	db, item := actionFixture(t, t.TempDir(), "pr")
	if _, err := db.CreateComment(ctx, item.ID, "b.go", 20, "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateComment(ctx, item.ID, "a.go", 10, "first"); err != nil {
		t.Fatal(err)
	}
	gh := &fakeMerger{}
	if err := SubmitReview(ctx, db, gh, item, "o", "r", 7, "REQUEST_CHANGES", "body"); err != nil {
		t.Fatal(err)
	}
	if gh.review.Event != "REQUEST_CHANGES" || gh.review.Body != "body" {
		t.Fatalf("review request: %#v", gh.review)
	}
	want := []ReviewComment{{Path: "a.go", Line: 10, Side: "RIGHT"}, {Path: "b.go", Line: 20, Side: "RIGHT"}}
	if len(gh.review.Comments) != len(want) {
		t.Fatalf("comments=%#v, want %#v", gh.review.Comments, want)
	}
	for i := range want {
		if gh.review.Comments[i] != want[i] {
			t.Fatalf("comment[%d]=%#v, want %#v", i, gh.review.Comments[i], want[i])
		}
	}
	comments, err := db.ListComments(ctx, item.ID, "submitted")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("submitted comments=%d, want 2", len(comments))
	}
}

func TestMergeErrorSurfacesAndDraftCommentsRemain(t *testing.T) {
	ctx := context.Background()
	db, item := actionFixture(t, t.TempDir(), "pr")
	if _, err := db.CreateComment(ctx, item.ID, "a.go", 1, "draft"); err != nil {
		t.Fatal(err)
	}
	gh := &fakeMerger{err: errors.New("head changed")}
	err := Merge(ctx, db, gh, item, "o", "r", 7)
	if err == nil || err.Error() != "head changed" {
		t.Fatalf("err=%v, want head changed", err)
	}
	comments, err := db.ListComments(ctx, item.ID, "draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 {
		t.Fatalf("draft comments=%d, want 1", len(comments))
	}
}

func actionFixture(t *testing.T, root, kind string) (*store.DB, store.ReviewItem) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	repo, err := db.UpsertRepo(ctx, filepath.Join(root, "repo"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref := root
	if kind == "pr" {
		ref = "7"
	}
	id, err := db.UpsertReviewItem(ctx, store.ReviewItem{RepoID: repo.ID, RepoPath: repo.Path, Kind: kind, Ref: ref, Title: kind, UpdatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	items, err := db.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == id {
			return db, item
		}
	}
	t.Fatal("item not found")
	return nil, store.ReviewItem{}
}
