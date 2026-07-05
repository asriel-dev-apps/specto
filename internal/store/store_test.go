package store

import (
	"context"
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
