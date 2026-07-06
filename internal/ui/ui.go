package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/asriel-dev-apps/specto/internal/actions"
	"github.com/asriel-dev-apps/specto/internal/diffview"
	"github.com/asriel-dev-apps/specto/internal/inventory"
	"github.com/asriel-dev-apps/specto/internal/store"
	"github.com/asriel-dev-apps/specto/internal/watch"
)

type Git interface {
	Diff(context.Context, string, string) (string, error)
}

type GitHub interface {
	PullRequestDiff(context.Context, string, string, int) (string, error)
	actions.Merger
}

type Inventory interface {
	Refresh(context.Context) (inventory.Result, error)
}

type PullRequestInventory interface {
	RefreshPullRequests(context.Context) (inventory.Result, error)
}

type Model struct {
	db        *store.DB
	inv       Inventory
	git       Git
	gh        GitHub
	queue     []store.ReviewItem
	selected  int
	screen    string
	status    string
	width     int
	height    int
	viewport  viewport.Model
	doc       diffview.Document
	collapsed map[int]bool
	hunkIndex int
	fileIndex int
	diffCache map[string]string
	zPending  bool
	current   store.ReviewItem

	input       textinput.Model
	inputMode   string
	reviewEvent string

	commentPanel bool
	comments     []store.Comment
	commentIndex int

	confirmMerge bool
	pollInterval time.Duration
	watchEvents  <-chan watch.Msg
}

type queueMsg struct {
	items  []store.ReviewItem
	status string
	err    error
}

type diffMsg struct {
	cacheKey string
	item     store.ReviewItem
	diff     string
	err      error
}

type commentsMsg struct {
	comments []store.Comment
	err      error
}

type actionMsg struct {
	status string
	err    error
}

type pollMsg struct{}

type Options struct {
	PollInterval time.Duration
	WatchEvents  <-chan watch.Msg
}

var (
	headerStyle   = lipgloss.NewStyle().Bold(true)
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	statusStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

func New(db *store.DB, inv Inventory, git Git, gh GitHub) Model {
	return NewWithOptions(db, inv, git, gh, Options{})
}

func NewWithOptions(db *store.DB, inv Inventory, git Git, gh GitHub, opts Options) Model {
	items, err := db.Queue(context.Background())
	status := "ready"
	if err != nil {
		status = err.Error()
	}
	input := textinput.New()
	input.Prompt = "> "
	input.CharLimit = 4096
	if opts.PollInterval == 0 {
		opts.PollInterval = 60 * time.Second
	}
	return Model{
		db:           db,
		inv:          inv,
		git:          git,
		gh:           gh,
		queue:        items,
		screen:       "queue",
		status:       status,
		collapsed:    make(map[int]bool),
		diffCache:    make(map[string]string),
		input:        input,
		pollInterval: opts.PollInterval,
		watchEvents:  opts.WatchEvents,
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refreshCmd(), m.pollCmd(), m.watchCmd())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.viewport.Width() == 0 {
			m.viewport = viewport.New(viewport.WithWidth(msg.Width), viewport.WithHeight(max(1, msg.Height-2)))
		} else {
			m.viewport.SetWidth(msg.Width)
			m.viewport.SetHeight(max(1, msg.Height-2))
		}
		m.updateViewport()
	case queueMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
		} else {
			m.queue = msg.items
			if m.selected >= len(m.queue) {
				m.selected = max(0, len(m.queue)-1)
			}
			m.status = msg.status
		}
	case diffMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			m.screen = "queue"
			return m, nil
		}
		if msg.cacheKey != "" {
			m.diffCache[msg.cacheKey] = msg.diff
		}
		doc, _, err := diffview.Parse(msg.diff)
		if err != nil {
			m.status = err.Error()
			m.screen = "queue"
			return m, nil
		}
		m.doc = doc
		m.collapsed = make(map[int]bool)
		m.hunkIndex = 0
		m.fileIndex = 0
		m.current = msg.item
		m.screen = "review"
		m.status = "review"
		m.updateViewport()
	case commentsMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.comments = msg.comments
		if m.commentIndex >= len(m.comments) {
			m.commentIndex = max(0, len(m.comments)-1)
		}
	case actionMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.status = msg.status
		return m, m.reloadQueueCmd()
	case pollMsg:
		m.status = "polling"
		return m, tea.Batch(m.pollRefreshCmd(), m.pollCmd())
	case watch.Msg:
		if msg.Err != nil {
			m.status = msg.Err.Error()
			return m, m.watchCmd()
		}
		m.status = "worktree changed"
		return m, tea.Batch(m.refreshCmd(), m.watchCmd())
	case tea.KeyMsg:
		if m.inputMode != "" {
			return m.updateInput(msg)
		}
		key := msg.String()
		if m.zPending {
			m.zPending = false
			if key == "a" {
				key = "za"
			}
		} else if key == "z" && m.screen == "review" {
			m.zPending = true
			return m, nil
		}
		if m.screen == "review" {
			return m.updateReview(key)
		}
		return m.updateQueue(key)
	}
	if m.screen == "review" {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) View() tea.View {
	if m.screen == "review" {
		return tea.NewView(m.reviewView())
	}
	return tea.NewView(m.queueView())
}

func (m Model) Screen() string { return m.screen }

func (m Model) Queue() []store.ReviewItem {
	return append([]store.ReviewItem(nil), m.queue...)
}

func (m Model) updateQueue(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "j", "down":
		if m.selected < len(m.queue)-1 {
			m.selected++
		}
	case "k", "up":
		if m.selected > 0 {
			m.selected--
		}
	case "s":
		if len(m.queue) > 0 && m.selected < len(m.queue) {
			if err := m.db.ToggleSnooze(context.Background(), m.queue[m.selected].ID, time.Now().Unix()); err != nil {
				m.status = err.Error()
				return m, nil
			}
			items, err := m.db.Queue(context.Background())
			if err != nil {
				m.status = err.Error()
				return m, nil
			}
			m.queue = items
		}
	case "r":
		m.status = "refreshing"
		return m, m.refreshCmd()
	case "enter":
		if len(m.queue) == 0 || m.selected >= len(m.queue) {
			return m, nil
		}
		m.status = "loading diff"
		return m, m.openDiffCmd(m.queue[m.selected])
	}
	return m, nil
}

func (m Model) updateReview(key string) (tea.Model, tea.Cmd) {
	if m.confirmMerge {
		switch key {
		case "y":
			m.confirmMerge = false
			return m, m.mergeCmd(m.current)
		case "n", "esc":
			m.confirmMerge = false
			m.status = "merge cancelled"
			return m, nil
		}
	}
	if m.commentPanel {
		switch key {
		case "esc", "C":
			m.commentPanel = false
			return m, nil
		case "j":
			if m.commentIndex < len(m.comments)-1 {
				m.commentIndex++
			}
			return m, nil
		case "k":
			if m.commentIndex > 0 {
				m.commentIndex--
			}
			return m, nil
		case "x":
			if len(m.comments) > 0 && m.commentIndex < len(m.comments) {
				if err := m.db.DeleteComment(context.Background(), m.comments[m.commentIndex].ID); err != nil {
					m.status = err.Error()
					return m, nil
				}
				return m, tea.Batch(m.loadCommentsCmd(), m.reloadQueueCmd())
			}
		}
	}
	switch key {
	case "q", "esc":
		m.screen = "queue"
	case "c":
		h, ok := m.doc.HunkAt(m.hunkIndex)
		if !ok {
			m.status = "no hunk"
			return m, nil
		}
		m.startInput("comment", fmt.Sprintf("comment %s:%d", h.File, h.NewLine), "")
		return m, nil
	case "C":
		m.commentPanel = !m.commentPanel
		if m.commentPanel {
			return m, m.loadCommentsCmd()
		}
	case "R":
		if m.current.Kind != "pr" {
			m.status = "PR項目のみ"
			return m, nil
		}
		m.status = "review: a approve / r request-changes / c comment"
		m.inputMode = "review_menu"
	case "M":
		if m.current.Kind != "pr" {
			m.status = "PR項目のみ"
			return m, nil
		}
		m.confirmMerge = true
		m.status = fmt.Sprintf("merge PR #%s? y/n", m.current.Ref)
	case "F":
		if m.current.Kind != "worktree" {
			m.status = "worktree項目のみ"
			return m, nil
		}
		return m, m.feedbackCmd(m.current)
	case "j":
		m.moveHunk(1)
	case "k":
		m.moveHunk(-1)
	case "J":
		m.moveFile(1)
	case "K":
		m.moveFile(-1)
	case "g":
		m.viewport.GotoTop()
	case "G":
		m.viewport.GotoBottom()
	case "za":
		if m.fileIndex >= 0 && m.fileIndex < len(m.doc.Files) {
			m.collapsed[m.fileIndex] = !m.collapsed[m.fileIndex]
			m.updateViewport()
		}
	}
	return m, nil
}

func (m Model) refreshCmd() tea.Cmd {
	return func() tea.Msg {
		res, err := m.inv.Refresh(context.Background())
		if err != nil {
			return queueMsg{err: err}
		}
		return queueMsg{items: res.Items, status: res.Status()}
	}
}

func (m Model) pollRefreshCmd() tea.Cmd {
	return func() tea.Msg {
		refresher, ok := m.inv.(PullRequestInventory)
		if !ok {
			return m.refreshCmd()()
		}
		res, err := refresher.RefreshPullRequests(context.Background())
		if err != nil {
			return queueMsg{err: err}
		}
		return queueMsg{items: res.Items, status: res.Status()}
	}
}

func (m Model) reloadQueueCmd() tea.Cmd {
	return func() tea.Msg {
		items, err := m.db.Queue(context.Background())
		if err != nil {
			return queueMsg{err: err}
		}
		return queueMsg{items: items, status: m.status}
	}
}

func (m Model) pollCmd() tea.Cmd {
	return tea.Tick(m.pollInterval, func(time.Time) tea.Msg { return pollMsg{} })
}

func (m Model) watchCmd() tea.Cmd {
	if m.watchEvents == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-m.watchEvents
		if !ok {
			return nil
		}
		return msg
	}
}

func (m *Model) startInput(mode, placeholder, value string) {
	m.inputMode = mode
	m.input.Placeholder = placeholder
	m.input.SetValue(value)
	m.input.SetWidth(max(20, m.width-4))
	m.input.Focus()
	m.status = placeholder
}

func (m Model) updateInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.inputMode == "review_menu" {
		switch key {
		case "a":
			m.reviewEvent = "APPROVE"
		case "r":
			m.reviewEvent = "REQUEST_CHANGES"
		case "c":
			m.reviewEvent = "COMMENT"
		case "esc":
			m.inputMode = ""
			m.status = "review cancelled"
			return m, nil
		default:
			return m, nil
		}
		m.startInput("review_body", "review body", "")
		return m, nil
	}
	switch key {
	case "esc":
		m.inputMode = ""
		m.input.Blur()
		m.status = "cancelled"
		return m, nil
	case "enter":
		value := strings.TrimSpace(m.input.Value())
		mode := m.inputMode
		m.inputMode = ""
		m.input.Blur()
		if mode == "comment" {
			if value == "" {
				m.status = "empty comment"
				return m, nil
			}
			h, ok := m.doc.HunkAt(m.hunkIndex)
			if !ok {
				m.status = "no hunk"
				return m, nil
			}
			if _, err := m.db.CreateComment(context.Background(), m.current.ID, h.File, h.NewLine, value); err != nil {
				m.status = err.Error()
				return m, nil
			}
			m.status = "draft comment saved"
			return m, tea.Batch(m.reloadQueueCmd(), m.loadCommentsCmd())
		}
		if mode == "review_body" {
			return m, m.submitReviewCmd(m.current, m.reviewEvent, value)
		}
		return m, nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
}

func (m Model) openDiffCmd(item store.ReviewItem) tea.Cmd {
	return func() tea.Msg {
		key := item.Kind + ":" + item.DiffHash
		if cached, ok := m.diffCache[key]; ok {
			return diffMsg{cacheKey: key, item: item, diff: cached}
		}
		var (
			diff string
			err  error
		)
		if item.Kind == "pr" {
			repos, repoErr := m.db.ListRepos(context.Background())
			if repoErr != nil {
				return diffMsg{item: item, err: repoErr}
			}
			var repo store.Repo
			for _, r := range repos {
				if r.ID == item.RepoID {
					repo = r
					break
				}
			}
			if repo.GitHubOwner == nil || repo.GitHubName == nil {
				return diffMsg{item: item, err: fmt.Errorf("repo has no GitHub origin")}
			}
			n, parseErr := strconv.Atoi(item.Ref)
			if parseErr != nil {
				return diffMsg{item: item, err: parseErr}
			}
			diff, err = m.gh.PullRequestDiff(context.Background(), *repo.GitHubOwner, *repo.GitHubName, n)
		} else {
			diff, err = m.git.Diff(context.Background(), item.RepoPath, item.Ref)
		}
		if err != nil {
			return diffMsg{item: item, err: err}
		}
		return diffMsg{cacheKey: key, item: item, diff: diff}
	}
}

func (m Model) loadCommentsCmd() tea.Cmd {
	return func() tea.Msg {
		comments, err := m.db.ListComments(context.Background(), m.current.ID, "draft")
		return commentsMsg{comments: comments, err: err}
	}
}

func (m Model) feedbackCmd(item store.ReviewItem) tea.Cmd {
	return func() tea.Msg {
		path, err := actions.WriteFeedback(context.Background(), m.db, item)
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{status: "feedback written: " + path}
	}
}

func (m Model) submitReviewCmd(item store.ReviewItem, event, body string) tea.Cmd {
	return func() tea.Msg {
		repo, err := m.repoFor(item.RepoID)
		if err != nil {
			return actionMsg{err: err}
		}
		if repo.GitHubOwner == nil || repo.GitHubName == nil {
			return actionMsg{err: fmt.Errorf("repo has no GitHub origin")}
		}
		n, err := strconv.Atoi(item.Ref)
		if err != nil {
			return actionMsg{err: err}
		}
		if err := actions.SubmitReview(context.Background(), m.db, m.gh, item, *repo.GitHubOwner, *repo.GitHubName, n, event, body); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{status: "review submitted"}
	}
}

func (m Model) mergeCmd(item store.ReviewItem) tea.Cmd {
	return func() tea.Msg {
		repo, err := m.repoFor(item.RepoID)
		if err != nil {
			return actionMsg{err: err}
		}
		if repo.GitHubOwner == nil || repo.GitHubName == nil {
			return actionMsg{err: fmt.Errorf("repo has no GitHub origin")}
		}
		n, err := strconv.Atoi(item.Ref)
		if err != nil {
			return actionMsg{err: err}
		}
		if err := actions.Merge(context.Background(), m.db, m.gh, item, *repo.GitHubOwner, *repo.GitHubName, n); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{status: "merged"}
	}
}

func (m Model) repoFor(id int64) (store.Repo, error) {
	repos, err := m.db.ListRepos(context.Background())
	if err != nil {
		return store.Repo{}, err
	}
	for _, repo := range repos {
		if repo.ID == id {
			return repo, nil
		}
	}
	return store.Repo{}, fmt.Errorf("repo not found")
}

func (m *Model) moveHunk(delta int) {
	lines := m.doc.HunkLines()
	if len(lines) == 0 {
		return
	}
	m.hunkIndex = clamp(m.hunkIndex+delta, 0, len(lines)-1)
	m.viewport.SetYOffset(lines[m.hunkIndex])
	for i, f := range m.doc.Files {
		if lines[m.hunkIndex] >= f.StartLine && lines[m.hunkIndex] < f.EndLine {
			m.fileIndex = i
			break
		}
	}
}

func (m *Model) moveFile(delta int) {
	lines := m.doc.FileLines()
	if len(lines) == 0 {
		return
	}
	m.fileIndex = clamp(m.fileIndex+delta, 0, len(lines)-1)
	m.viewport.SetYOffset(lines[m.fileIndex])
}

func (m *Model) updateViewport() {
	if m.screen != "review" || m.viewport.Width() == 0 {
		return
	}
	m.viewport.SetContentLines(m.doc.Render(m.collapsed))
}

func (m Model) queueView() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("kind repo title +/- ci age agent") + "\n")
	for i, item := range m.queue {
		comment := ""
		if item.DraftCount > 0 {
			comment = fmt.Sprintf(" c:%d", item.DraftCount)
		}
		line := fmt.Sprintf("%-8s %-14s %-34s +%d/-%d %-8s %-8s %s%s",
			item.Kind, item.RepoName, truncate(item.Title, 34), item.SizeAdded, item.SizeDeleted,
			blank(item.CIState), age(item.UpdatedAt), blank(item.Agent), comment)
		if item.SnoozedAt != nil {
			line = statusStyle.Render(line)
		}
		if i == m.selected {
			line = selectedStyle.Render("> " + line)
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	b.WriteString(statusStyle.Render(m.status))
	return b.String()
}

func (m Model) reviewView() string {
	var b strings.Builder
	b.WriteString(m.viewport.View())
	if m.commentPanel {
		b.WriteString("\n")
		b.WriteString(headerStyle.Render("draft comments"))
		for i, c := range m.comments {
			prefix := "  "
			if i == m.commentIndex {
				prefix = "> "
			}
			b.WriteString("\n")
			b.WriteString(fmt.Sprintf("%s%s:%d %s", prefix, c.File, c.Line, truncate(c.Body, max(20, m.width-16))))
		}
	}
	if m.inputMode == "comment" || m.inputMode == "review_body" {
		b.WriteString("\n")
		b.WriteString(m.input.View())
	}
	b.WriteString("\n")
	help := "  j/k hunk J/K file c comment C comments R review M merge F feedback za fold esc queue"
	if m.confirmMerge {
		help = "  y merge / n cancel"
	}
	b.WriteString(statusStyle.Render(m.status + help))
	return b.String()
}

func age(ts int64) string {
	if ts == 0 {
		return "-"
	}
	d := time.Since(time.Unix(ts, 0))
	if d < time.Minute {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func blank(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
