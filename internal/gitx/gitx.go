package gitx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/asriel-dev-apps/metsuke/internal/store"
)

type Client struct{}

type WorktreeItem struct {
	Ref         string
	Path        string
	Branch      string
	Diff        string
	DiffHash    string
	SizeAdded   int
	SizeDeleted int
	Agent       string
	UpdatedAt   int64
}

type worktree struct {
	path   string
	branch string
	head   string
	main   bool
}

func (Client) WorktreeItems(ctx context.Context, repo store.Repo) ([]WorktreeItem, error) {
	trees, err := listWorktrees(ctx, repo.Path)
	if err != nil {
		return nil, err
	}
	def := defaultBranch(ctx, repo.Path)
	var items []WorktreeItem
	for _, wt := range trees {
		dirty, err := isDirty(ctx, wt.path)
		if err != nil {
			return nil, err
		}
		if wt.main && !dirty {
			continue
		}
		base, err := mergeBase(ctx, wt.path, def)
		if err != nil {
			return nil, err
		}
		diff, err := runGit(ctx, wt.path, "diff", base)
		if err != nil {
			return nil, err
		}
		added, deleted, err := numstat(ctx, wt.path, base)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(diff))
		items = append(items, WorktreeItem{
			Ref:         wt.path,
			Path:        wt.path,
			Branch:      wt.branch,
			Diff:        diff,
			DiffHash:    hex.EncodeToString(sum[:]),
			SizeAdded:   added,
			SizeDeleted: deleted,
			Agent:       AgentForBranch(wt.branch),
			UpdatedAt:   time.Now().Unix(),
		})
	}
	return items, nil
}

func (Client) Diff(ctx context.Context, repoPath, worktreePath string) (string, error) {
	def := defaultBranch(ctx, repoPath)
	base, err := mergeBase(ctx, worktreePath, def)
	if err != nil {
		return "", err
	}
	return runGit(ctx, worktreePath, "diff", base)
}

func AgentForBranch(branch string) string {
	switch {
	case strings.HasPrefix(branch, "claude/"):
		return "claude-code"
	case strings.HasPrefix(branch, "codex/"):
		return "codex"
	default:
		return ""
	}
}

func RemoteGitHub(repoPath string) (*string, *string) {
	out, err := runGit(context.Background(), repoPath, "remote", "get-url", "origin")
	if err != nil {
		return nil, nil
	}
	owner, name, ok := parseGitHubRemote(strings.TrimSpace(out))
	if !ok {
		return nil, nil
	}
	return &owner, &name
}

func parseGitHubRemote(remote string) (string, string, bool) {
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`^git@github\.com:([^/]+)/(.+?)(?:\.git)?$`),
		regexp.MustCompile(`^https://github\.com/([^/]+)/(.+?)(?:\.git)?$`),
		regexp.MustCompile(`^ssh://git@github\.com/([^/]+)/(.+?)(?:\.git)?$`),
	}
	for _, re := range patterns {
		m := re.FindStringSubmatch(remote)
		if len(m) == 3 {
			return m[1], strings.TrimSuffix(m[2], ".git"), true
		}
	}
	return "", "", false
}

func listWorktrees(ctx context.Context, repoPath string) ([]worktree, error) {
	out, err := runGit(ctx, repoPath, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var trees []worktree
	var cur worktree
	flush := func() {
		if cur.path != "" {
			if cur.branch == "" {
				cur.branch = cur.head
			}
			cur.main = len(trees) == 0
			trees = append(trees, cur)
		}
		cur = worktree{}
	}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			cur.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "HEAD "):
			cur.head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	flush()
	return trees, nil
}

func defaultBranch(ctx context.Context, repoPath string) string {
	if out, err := runGit(ctx, repoPath, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		branch := strings.TrimSpace(out)
		if strings.HasPrefix(branch, "origin/") {
			return branch
		}
	}
	if _, err := runGit(ctx, repoPath, "rev-parse", "--verify", "origin/main"); err == nil {
		return "origin/main"
	}
	if _, err := runGit(ctx, repoPath, "rev-parse", "--verify", "main"); err == nil {
		return "main"
	}
	if _, err := runGit(ctx, repoPath, "rev-parse", "--verify", "origin/master"); err == nil {
		return "origin/master"
	}
	return "master"
}

func mergeBase(ctx context.Context, worktreePath, def string) (string, error) {
	out, err := runGit(ctx, worktreePath, "merge-base", "HEAD", def)
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	head, headErr := runGit(ctx, worktreePath, "rev-parse", "HEAD")
	if headErr != nil {
		return "", err
	}
	return strings.TrimSpace(head), nil
}

func isDirty(ctx context.Context, path string) (bool, error) {
	out, err := runGit(ctx, path, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func numstat(ctx context.Context, path, base string) (int, int, error) {
	out, err := runGit(ctx, path, "diff", "--numstat", base)
	if err != nil {
		return 0, 0, err
	}
	var added, deleted int
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "-" || fields[1] == "-" {
			continue
		}
		a, err := strconv.Atoi(fields[0])
		if err != nil {
			return 0, 0, err
		}
		d, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0, 0, err
		}
		added += a
		deleted += d
	}
	return added, deleted, nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = filepath.Clean(dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
