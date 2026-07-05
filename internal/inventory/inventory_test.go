package inventory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/asriel-dev-apps/metsuke/internal/ghx"
	"github.com/asriel-dev-apps/metsuke/internal/gitx"
	"github.com/asriel-dev-apps/metsuke/internal/store"
)

type fakeGit struct {
	items []gitx.WorktreeItem
	err   error
}

func (f fakeGit) WorktreeItems(context.Context, store.Repo) ([]gitx.WorktreeItem, error) {
	return f.items, f.err
}

type fakeGH struct {
	prs []ghx.PullRequest
	err error
}

func (f fakeGH) OpenPullRequests(context.Context, string, string) ([]ghx.PullRequest, error) {
	return f.prs, f.err
}

func TestRefreshIntegratesWorktreeAndPRAndSurvivesGitHubError(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner, name := "o", "r"
	repo, err := db.UpsertRepo(ctx, "/tmp/repo", &owner, &name)
	if err != nil {
		t.Fatal(err)
	}

	git := fakeGit{items: []gitx.WorktreeItem{{
		Ref: "/tmp/wt", Branch: "codex/foo", DiffHash: "abc", SizeAdded: 1, SizeDeleted: 2, Agent: "codex", UpdatedAt: time.Now().Unix(),
	}}}
	gh := fakeGH{prs: []ghx.PullRequest{{
		Number: 7, Title: "PR", UpdatedAt: time.Now().Unix(), Additions: 3, Deletions: 4, HeadRefOID: "head", ReviewState: "open", CIState: "SUCCESS",
	}}}
	res, err := New(db, git, gh).Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("got %d items, want 2: %#v", len(res.Items), res.Items)
	}
	var worktree, pr bool
	for _, item := range res.Items {
		if item.RepoID != repo.ID {
			t.Fatalf("item repo id=%d, want %d", item.RepoID, repo.ID)
		}
		worktree = worktree || item.Kind == "worktree"
		pr = pr || item.Kind == "pr"
	}
	if !worktree || !pr {
		t.Fatalf("missing worktree or pr in %#v", res.Items)
	}

	res, err = New(db, git, fakeGH{err: errors.New("offline")}).Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) == 0 {
		t.Fatal("expected GitHub error to be reported")
	}
	items, err := db.Queue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var hasWorktree bool
	for _, item := range items {
		hasWorktree = hasWorktree || item.Kind == "worktree"
	}
	if !hasWorktree {
		t.Fatalf("worktree item missing after GitHub error: %#v", items)
	}
}
