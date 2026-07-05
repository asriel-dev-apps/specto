package ui

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/asriel-dev-apps/metsuke/internal/inventory"
	"github.com/asriel-dev-apps/metsuke/internal/store"
)

const uiDiff = `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1 +1 @@
-old
+new
`

type noRefresh struct{}

func (noRefresh) Refresh(context.Context) (inventory.Result, error) {
	return inventory.Result{}, nil
}

type diffGit struct{}

func (diffGit) Diff(context.Context, string, string) (string, error) { return uiDiff, nil }

type diffGH struct{}

func (diffGH) PullRequestDiff(context.Context, string, string, int) (string, error) {
	return uiDiff, nil
}

func TestQueueEnterReviewEscQueue(t *testing.T) {
	m := uiFixture(t)
	model, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m = model.(Model)
	model, cmd := m.Update(key("enter"))
	m = model.(Model)
	if cmd == nil {
		t.Fatal("enter did not return open diff command")
	}
	msg := cmd()
	model, _ = m.Update(msg)
	m = model.(Model)
	if m.Screen() != "review" {
		t.Fatalf("screen=%q, want review", m.Screen())
	}
	model, _ = m.Update(key("esc"))
	m = model.(Model)
	if m.Screen() != "queue" {
		t.Fatalf("screen=%q, want queue", m.Screen())
	}
}

func TestSkipMovesSelectedItemToEnd(t *testing.T) {
	m := uiFixture(t)
	model, _ := m.Update(key("s"))
	m = model.(Model)
	q := m.Queue()
	if len(q) != 2 || q[0].Ref != "two" || q[1].Ref != "one" {
		t.Fatalf("queue order after skip: %#v", q)
	}
}

func uiFixture(t *testing.T) Model {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := db.UpsertRepo(context.Background(), "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	for _, item := range []store.ReviewItem{
		{RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", UpdatedAt: now},
		{RepoID: repo.ID, Kind: "worktree", Ref: "two", Title: "two", UpdatedAt: now - 1},
	} {
		if _, err := db.UpsertReviewItem(context.Background(), item); err != nil {
			t.Fatal(err)
		}
	}
	return New(db, noRefresh{}, diffGit{}, diffGH{})
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})
	case "esc":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})
	default:
		return tea.KeyPressMsg(tea.Key{Text: s, Code: []rune(s)[0]})
	}
}
