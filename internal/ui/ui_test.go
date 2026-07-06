package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/asriel-dev-apps/specto/internal/actions"
	"github.com/asriel-dev-apps/specto/internal/annotate"
	"github.com/asriel-dev-apps/specto/internal/inventory"
	"github.com/asriel-dev-apps/specto/internal/store"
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

type diffGitText string

func (d diffGitText) Diff(context.Context, string, string) (string, error) { return string(d), nil }

type diffGH struct{}

func (diffGH) PullRequestDiff(context.Context, string, string, int) (string, error) {
	return uiDiff, nil
}
func (diffGH) SubmitReview(context.Context, string, string, int, actions.ReviewRequest) error {
	return nil
}
func (diffGH) MergePullRequest(context.Context, string, string, int) error {
	return nil
}

type recordGH struct {
	diffGH
	mergeCount int
}

func (r *recordGH) MergePullRequest(context.Context, string, string, int) error {
	r.mergeCount++
	return nil
}

type countRefresh struct {
	full int
	pr   int
}

type mockAnnotator struct {
	calls int
	ann   *annotate.Annotation
}

func (m *mockAnnotator) Annotate(context.Context, annotate.Request) (*annotate.Annotation, error) {
	m.calls++
	if m.ann != nil {
		return m.ann, nil
	}
	return &annotate.Annotation{
		Risks:         []annotate.Risk{{File: "a.txt", LineStart: 1, LineEnd: 1, Severity: "high", Reason: "risk"}},
		IntentSummary: "summary",
		TestImpact:    annotate.TestImpact{Affected: []string{"TestA"}, MissingCoverage: []string{"edge"}},
		Model:         "mock",
		CreatedAt:     time.Now().Unix(),
	}, nil
}

func (c *countRefresh) Refresh(context.Context) (inventory.Result, error) {
	c.full++
	return inventory.Result{Items: nil}, nil
}

func (c *countRefresh) RefreshPullRequests(context.Context) (inventory.Result, error) {
	c.pr++
	return inventory.Result{Items: nil}, nil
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

func TestCreateDraftCommentAndCancel(t *testing.T) {
	m := openReview(t, uiFixture(t))
	model, _ := m.Update(key("c"))
	m = model.(Model)
	for _, ch := range "note" {
		model, _ = m.Update(key(string(ch)))
		m = model.(Model)
	}
	model, cmd := m.Update(key("enter"))
	m = model.(Model)
	if cmd != nil {
		_ = cmd()
	}
	comments, err := m.db.ListComments(context.Background(), m.current.ID, "draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].Body != "note" || comments[0].File != "a.txt" || comments[0].Line != 1 {
		t.Fatalf("comments: %#v", comments)
	}

	model, _ = m.Update(key("c"))
	m = model.(Model)
	model, _ = m.Update(key("x"))
	m = model.(Model)
	model, _ = m.Update(key("esc"))
	m = model.(Model)
	comments, err = m.db.ListComments(context.Background(), m.current.ID, "draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 {
		t.Fatalf("comment created despite cancel: %#v", comments)
	}
}

func TestInvalidActionsByItemKindSetStatus(t *testing.T) {
	m := openReview(t, uiFixture(t))
	model, _ := m.Update(key("R"))
	m = model.(Model)
	if m.status != "PR項目のみ" {
		t.Fatalf("status=%q", m.status)
	}
	model, _ = m.Update(key("M"))
	m = model.(Model)
	if m.status != "PR項目のみ" {
		t.Fatalf("status=%q", m.status)
	}

	m = openReview(t, prFixture(t, diffGH{}))
	model, _ = m.Update(key("F"))
	m = model.(Model)
	if m.status != "worktree項目のみ" {
		t.Fatalf("status=%q", m.status)
	}
}

func TestMergeConfirmRunsYAndCancelsN(t *testing.T) {
	gh := &recordGH{}
	m := openReview(t, prFixture(t, gh))
	model, _ := m.Update(key("M"))
	m = model.(Model)
	if !m.confirmMerge {
		t.Fatal("merge confirmation not shown")
	}
	model, _ = m.Update(key("n"))
	m = model.(Model)
	if gh.mergeCount != 0 || m.confirmMerge {
		t.Fatalf("merge on n: count=%d confirm=%v", gh.mergeCount, m.confirmMerge)
	}

	model, _ = m.Update(key("M"))
	m = model.(Model)
	model, cmd := m.Update(key("y"))
	m = model.(Model)
	if cmd == nil {
		t.Fatal("y did not return merge command")
	}
	msg := cmd()
	model, cmd = m.Update(msg)
	m = model.(Model)
	if gh.mergeCount != 1 {
		t.Fatalf("merge count=%d, want 1", gh.mergeCount)
	}
	if cmd != nil {
		_ = cmd()
	}
}

func TestPollingTickRefreshesInventory(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	inv := &countRefresh{}
	m := NewWithOptions(db, inv, diffGit{}, diffGH{}, Options{PollInterval: time.Millisecond})
	msg := m.pollCmd()()
	model, cmd := m.Update(msg)
	_ = model.(Model)
	if cmd == nil {
		t.Fatal("poll did not return batch command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("poll command returned %#v", cmd())
	}
	_ = batch[0]()
	if inv.pr != 1 || inv.full != 0 {
		t.Fatalf("refresh counts full=%d pr=%d, want full=0 pr=1", inv.full, inv.pr)
	}
}

func TestAnnotationConsentNoDoesNotSendAndYesSavesAndRuns(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	ann := &mockAnnotator{}
	m := openReview(t, uiFixtureWithAnnotator(t, ann))
	model, _ := m.Update(key("a"))
	m = model.(Model)
	if !m.confirmAnnotate {
		t.Fatal("consent dialog not shown")
	}
	model, _ = m.Update(key("n"))
	m = model.(Model)
	if ann.calls != 0 {
		t.Fatalf("annotator calls after n=%d", ann.calls)
	}

	model, _ = m.Update(key("a"))
	m = model.(Model)
	model, cmd := m.Update(key("y"))
	m = model.(Model)
	if cmd == nil {
		t.Fatal("y did not return annotation command")
	}
	msg := cmd()
	model, _ = m.Update(msg)
	m = model.(Model)
	if ann.calls != 1 {
		t.Fatalf("annotator calls=%d, want 1", ann.calls)
	}
	value, ok, err := m.db.GetSetting(context.Background(), "annotate_consent")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || value != "yes" {
		t.Fatalf("consent setting value=%q ok=%v", value, ok)
	}
}

func TestAnnotationPanelAndGutterMarkerAfterFetch(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	ann := &mockAnnotator{}
	m := openReview(t, uiFixtureWithAnnotator(t, ann))
	if err := m.db.SetSetting(context.Background(), "annotate_consent", "yes"); err != nil {
		t.Fatal(err)
	}
	model, cmd := m.Update(key("a"))
	m = model.(Model)
	if cmd == nil {
		t.Fatal("a did not return annotation command")
	}
	msg := cmd()
	model, _ = m.Update(msg)
	m = model.(Model)
	view := m.reviewView()
	if !strings.Contains(view, "annotation") || !strings.Contains(view, "risk") {
		t.Fatalf("annotation panel not rendered:\n%s", view)
	}
	if !strings.Contains(m.viewport.View(), "!") {
		t.Fatalf("gutter marker missing:\n%s", m.viewport.View())
	}
}

func TestSideBySideTogglePreservesCurrentHunk(t *testing.T) {
	diff := `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1 +1 @@
-old
+new
@@ -10 +10 @@
-before
+after
	`
	m := openReview(t, uiFixtureWithGit(t, diffGitText(diff)))
	model, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 4})
	m = model.(Model)
	model, _ = m.Update(key("j"))
	m = model.(Model)
	if m.hunkIndex != 1 {
		t.Fatalf("hunkIndex=%d, want 1", m.hunkIndex)
	}
	model, _ = m.Update(key("v"))
	m = model.(Model)
	if !m.sideBySide {
		t.Fatal("side-by-side did not enable")
	}
	if m.hunkIndex != 1 {
		t.Fatalf("hunkIndex after toggle=%d, want 1", m.hunkIndex)
	}
	lines := m.doc.HunkLinesForMode(m.collapsed, true)
	if got := m.viewport.YOffset(); got != lines[1] {
		t.Fatalf("offset=%d, want hunk offset %d", got, lines[1])
	}
	model, _ = m.Update(key("v"))
	m = model.(Model)
	if m.sideBySide {
		t.Fatal("side-by-side did not disable")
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

func uiFixtureWithAnnotator(t *testing.T, ann Annotator) Model {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := db.UpsertRepo(context.Background(), "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertReviewItem(context.Background(), store.ReviewItem{
		RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", DiffHash: "hash", UpdatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	return NewWithOptions(db, noRefresh{}, diffGit{}, diffGH{}, Options{Annotator: ann})
}

func uiFixtureWithGit(t *testing.T, git Git) Model {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := db.UpsertRepo(context.Background(), "/tmp/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertReviewItem(context.Background(), store.ReviewItem{
		RepoID: repo.ID, Kind: "worktree", Ref: "one", Title: "one", DiffHash: "hash", UpdatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	return New(db, noRefresh{}, git, diffGH{})
}

func prFixture(t *testing.T, gh GitHub) Model {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	owner, name := "o", "r"
	repo, err := db.UpsertRepo(context.Background(), "/tmp/repo", &owner, &name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertReviewItem(context.Background(), store.ReviewItem{
		RepoID: repo.ID, Kind: "pr", Ref: "7", Title: "#7 pr", DiffHash: "head", UpdatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	return New(db, noRefresh{}, diffGit{}, gh)
}

func openReview(t *testing.T, m Model) Model {
	t.Helper()
	model, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m = model.(Model)
	model, cmd := m.Update(key("enter"))
	m = model.(Model)
	if cmd == nil {
		t.Fatal("enter did not return command")
	}
	msg := cmd()
	model, _ = m.Update(msg)
	m = model.(Model)
	if m.Screen() != "review" {
		t.Fatalf("screen=%q", m.Screen())
	}
	return m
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
