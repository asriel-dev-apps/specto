package watch

import (
	"context"
	"path/filepath"
	"time"

	"github.com/asriel-dev-apps/specto/internal/store"
	"github.com/fsnotify/fsnotify"
)

type Msg struct {
	RepoID int64
	Path   string
	Err    error
}

type Watcher struct {
	w        *fsnotify.Watcher
	paths    map[string]store.Repo
	debounce time.Duration
	out      chan Msg
}

func New(repos []store.Repo, debounce time.Duration) (*Watcher, error) {
	raw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{
		w:        raw,
		paths:    make(map[string]store.Repo),
		debounce: debounce,
		out:      make(chan Msg, 8),
	}
	for _, repo := range repos {
		if err := w.add(repo.Path, repo); err != nil {
			w.out <- Msg{RepoID: repo.ID, Path: repo.Path, Err: err}
		}
		gitPath := filepath.Join(repo.Path, ".git")
		_ = w.add(gitPath, repo)
	}
	return w, nil
}

func (w *Watcher) Events() <-chan Msg { return w.out }

func (w *Watcher) Close() error {
	err := w.w.Close()
	close(w.out)
	return err
}

func (w *Watcher) Run(ctx context.Context) {
	defer w.Close()
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	var pending *store.Repo
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			repo, ok := w.repoFor(ev.Name)
			if !ok || !interesting(ev) {
				continue
			}
			pending = &repo
			timer.Reset(w.debounce)
		case err, ok := <-w.w.Errors:
			if !ok {
				return
			}
			w.out <- Msg{Err: err}
		case <-timer.C:
			if pending != nil {
				w.out <- Msg{RepoID: pending.ID, Path: pending.Path}
				pending = nil
			}
		}
	}
}

func (w *Watcher) add(path string, repo store.Repo) error {
	if err := w.w.Add(path); err != nil {
		return err
	}
	w.paths[filepath.Clean(path)] = repo
	return nil
}

func (w *Watcher) repoFor(path string) (store.Repo, bool) {
	path = filepath.Clean(path)
	for watched, repo := range w.paths {
		if path == watched || filepath.Dir(path) == watched {
			return repo, true
		}
	}
	return store.Repo{}, false
}

func interesting(ev fsnotify.Event) bool {
	return ev.Has(fsnotify.Create) || ev.Has(fsnotify.Write) || ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename)
}
