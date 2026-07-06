package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/asriel-dev-apps/specto/internal/store"
)

func TestWatcherDebouncesFileChanges(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := New([]store.Repo{{ID: 1, Path: root}}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go w.Run(ctx)

	path := filepath.Join(root, "file.txt")
	if err := os.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case msg := <-w.Events():
		if msg.Err != nil {
			t.Fatal(msg.Err)
		}
		if msg.RepoID != 1 {
			t.Fatalf("repo id=%d, want 1", msg.RepoID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for watch event")
	}
	select {
	case msg := <-w.Events():
		t.Fatalf("unexpected second event: %#v", msg)
	case <-time.After(120 * time.Millisecond):
	}
}
