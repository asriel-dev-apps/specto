package inventory

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/asriel-dev-apps/specto/internal/ghx"
	"github.com/asriel-dev-apps/specto/internal/gitx"
	"github.com/asriel-dev-apps/specto/internal/priority"
	"github.com/asriel-dev-apps/specto/internal/store"
)

type Git interface {
	WorktreeItems(context.Context, store.Repo) ([]gitx.WorktreeItem, error)
}

type GitHub interface {
	OpenPullRequests(context.Context, string, string) ([]ghx.PullRequest, error)
}

type Runner struct {
	db  *store.DB
	git Git
	gh  GitHub
}

type Result struct {
	Items  []store.ReviewItem
	Errors []error
}

func New(db *store.DB, git Git, gh GitHub) Runner {
	return Runner{db: db, git: git, gh: gh}
}

func (r Runner) Refresh(ctx context.Context) (Result, error) {
	repos, err := r.db.ListRepos(ctx)
	if err != nil {
		return Result{}, err
	}

	var result Result
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, repo := range repos {
		repo := repo
		wg.Add(2)
		go func() {
			defer wg.Done()
			items, err := r.git.WorktreeItems(ctx, repo)
			if err != nil {
				mu.Lock()
				result.Errors = append(result.Errors, err)
				mu.Unlock()
				return
			}
			refs := make([]string, 0, len(items))
			for _, wt := range items {
				refs = append(refs, wt.Ref)
				item := store.ReviewItem{
					RepoID:      repo.ID,
					Kind:        "worktree",
					Ref:         wt.Ref,
					Title:       wt.Branch,
					DiffHash:    wt.DiffHash,
					SizeAdded:   wt.SizeAdded,
					SizeDeleted: wt.SizeDeleted,
					Agent:       wt.Agent,
					ReviewState: "open",
					UpdatedAt:   wt.UpdatedAt,
				}
				item.PriorityScore = r.score(ctx, item)
				if _, err := r.db.UpsertReviewItem(ctx, item); err != nil {
					mu.Lock()
					result.Errors = append(result.Errors, err)
					mu.Unlock()
					continue
				}
				mu.Lock()
				result.Items = append(result.Items, item)
				mu.Unlock()
			}
			if err := r.db.DeleteMissingReviewItems(ctx, repo.ID, "worktree", refs); err != nil {
				mu.Lock()
				result.Errors = append(result.Errors, err)
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if repo.GitHubOwner == nil || repo.GitHubName == nil {
				_ = r.db.DeleteMissingReviewItems(ctx, repo.ID, "pr", nil)
				return
			}
			prs, err := r.gh.OpenPullRequests(ctx, *repo.GitHubOwner, *repo.GitHubName)
			if err != nil {
				mu.Lock()
				result.Errors = append(result.Errors, fmt.Errorf("%s GitHub: %w", repo.Path, err))
				mu.Unlock()
				return
			}
			refs := make([]string, 0, len(prs))
			for _, pr := range prs {
				ref := strconv.Itoa(pr.Number)
				refs = append(refs, ref)
				title := fmt.Sprintf("#%d %s", pr.Number, pr.Title)
				if pr.IsDraft {
					title = "draft " + title
				}
				item := store.ReviewItem{
					RepoID:      repo.ID,
					Kind:        "pr",
					Ref:         ref,
					Title:       title,
					DiffHash:    pr.HeadRefOID,
					SizeAdded:   pr.Additions,
					SizeDeleted: pr.Deletions,
					CIState:     pr.CIState,
					ReviewState: pr.ReviewState,
					UpdatedAt:   pr.UpdatedAt,
				}
				if item.UpdatedAt == 0 {
					item.UpdatedAt = time.Now().Unix()
				}
				item.PriorityScore = r.score(ctx, item)
				if _, err := r.db.UpsertReviewItem(ctx, item); err != nil {
					mu.Lock()
					result.Errors = append(result.Errors, err)
					mu.Unlock()
					continue
				}
				mu.Lock()
				result.Items = append(result.Items, item)
				mu.Unlock()
			}
			if err := r.db.DeleteMissingReviewItems(ctx, repo.ID, "pr", refs); err != nil {
				mu.Lock()
				result.Errors = append(result.Errors, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	queue, err := r.db.Queue(ctx)
	if err != nil {
		return result, err
	}
	result.Items = queue
	return result, nil
}

func (r Runner) RefreshPullRequests(ctx context.Context) (Result, error) {
	repos, err := r.db.ListRepos(ctx)
	if err != nil {
		return Result{}, err
	}
	var result Result
	for _, repo := range repos {
		if repo.GitHubOwner == nil || repo.GitHubName == nil {
			if err := r.db.DeleteMissingReviewItems(ctx, repo.ID, "pr", nil); err != nil {
				result.Errors = append(result.Errors, err)
			}
			continue
		}
		prs, err := r.gh.OpenPullRequests(ctx, *repo.GitHubOwner, *repo.GitHubName)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Errorf("%s GitHub: %w", repo.Path, err))
			continue
		}
		refs := make([]string, 0, len(prs))
		for _, pr := range prs {
			ref := strconv.Itoa(pr.Number)
			refs = append(refs, ref)
			title := fmt.Sprintf("#%d %s", pr.Number, pr.Title)
			if pr.IsDraft {
				title = "draft " + title
			}
			item := store.ReviewItem{
				RepoID:      repo.ID,
				Kind:        "pr",
				Ref:         ref,
				Title:       title,
				DiffHash:    pr.HeadRefOID,
				SizeAdded:   pr.Additions,
				SizeDeleted: pr.Deletions,
				CIState:     pr.CIState,
				ReviewState: pr.ReviewState,
				UpdatedAt:   pr.UpdatedAt,
			}
			if item.UpdatedAt == 0 {
				item.UpdatedAt = time.Now().Unix()
			}
			item.PriorityScore = r.score(ctx, item)
			if _, err := r.db.UpsertReviewItem(ctx, item); err != nil {
				result.Errors = append(result.Errors, err)
				continue
			}
		}
		if err := r.db.DeleteMissingReviewItems(ctx, repo.ID, "pr", refs); err != nil {
			result.Errors = append(result.Errors, err)
		}
	}
	queue, err := r.db.Queue(ctx)
	if err != nil {
		return result, err
	}
	result.Items = queue
	return result, nil
}

func (r Runner) score(ctx context.Context, item store.ReviewItem) float64 {
	var ann *store.Annotation
	if item.DiffHash != "" {
		if cached, ok, err := r.db.GetAnnotation(ctx, item.DiffHash); err == nil && ok {
			ann = &cached
		}
	}
	return priority.Score(item, ann, time.Now())
}

func (r Result) Status() string {
	if len(r.Errors) == 0 {
		return "inventory updated"
	}
	parts := make([]string, 0, len(r.Errors))
	for _, err := range r.Errors {
		parts = append(parts, err.Error())
	}
	return "inventory updated with errors: " + strings.Join(parts, "; ")
}
