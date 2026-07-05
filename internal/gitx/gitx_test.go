package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/asriel-dev-apps/metsuke/internal/store"
)

func TestWorktreeItemsExcludeCleanPrimaryIncludeLinked(t *testing.T) {
	repo, linked := gitFixture(t)
	items, err := (Client{}).WorktreeItems(context.Background(), store.Repo{ID: 1, Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1: %#v", len(items), items)
	}
	if items[0].Ref != linked {
		t.Fatalf("got ref %q, want linked %q", items[0].Ref, linked)
	}
}

func TestWorktreeItemsNumstat(t *testing.T) {
	repo, _ := gitFixture(t)
	items, err := (Client{}).WorktreeItems(context.Background(), store.Repo{ID: 1, Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	if items[0].SizeAdded != 2 || items[0].SizeDeleted != 1 {
		t.Fatalf("got +%d/-%d, want +2/-1", items[0].SizeAdded, items[0].SizeDeleted)
	}
}

func TestWorktreeItemsIncludesDirtyPrimary(t *testing.T) {
	repo, _ := gitFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "primary.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := (Client{}).WorktreeItems(context.Background(), store.Repo{ID: 1, Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, item := range items {
		if item.Ref == repo {
			found = true
		}
	}
	if !found {
		t.Fatalf("dirty primary %q not included in %#v", repo, items)
	}
}

func TestAgentForBranch(t *testing.T) {
	tests := map[string]string{
		"claude/foo":  "claude-code",
		"codex/bar":   "codex",
		"feature/baz": "",
	}
	for branch, want := range tests {
		if got := AgentForBranch(branch); got != want {
			t.Fatalf("AgentForBranch(%q)=%q, want %q", branch, got, want)
		}
	}
}

func gitFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	linked := filepath.Join(root, "linked")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-b", "main")
	git(t, repo, "config", "user.email", "test@example.com")
	git(t, repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "file.txt")
	git(t, repo, "commit", "-m", "initial")
	git(t, repo, "worktree", "add", "-b", "codex/test", linked, "main")
	if err := os.WriteFile(filepath.Join(linked, "file.txt"), []byte("one changed\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	linkedReal, err := filepath.EvalSymlinks(linked)
	if err != nil {
		t.Fatal(err)
	}
	return repoReal, linkedReal
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
