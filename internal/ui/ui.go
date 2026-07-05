package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/asriel-dev-apps/metsuke/internal/diffview"
	"github.com/asriel-dev-apps/metsuke/internal/inventory"
	"github.com/asriel-dev-apps/metsuke/internal/store"
)

type Git interface {
	Diff(context.Context, string, string) (string, error)
}

type GitHub interface {
	PullRequestDiff(context.Context, string, string, int) (string, error)
}

type Inventory interface {
	Refresh(context.Context) (inventory.Result, error)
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
}

type queueMsg struct {
	items  []store.ReviewItem
	status string
	err    error
}

type diffMsg struct {
	cacheKey string
	diff     string
	err      error
}

var (
	headerStyle   = lipgloss.NewStyle().Bold(true)
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	statusStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

func New(db *store.DB, inv Inventory, git Git, gh GitHub) Model {
	items, err := db.Queue(context.Background())
	status := "ready"
	if err != nil {
		status = err.Error()
	}
	return Model{
		db:        db,
		inv:       inv,
		git:       git,
		gh:        gh,
		queue:     items,
		screen:    "queue",
		status:    status,
		collapsed: make(map[int]bool),
		diffCache: make(map[string]string),
	}
}

func (m Model) Init() tea.Cmd {
	return m.refreshCmd()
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
		m.screen = "review"
		m.status = "review"
		m.updateViewport()
	case tea.KeyMsg:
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
		if len(m.queue) > 1 && m.selected < len(m.queue) {
			item := m.queue[m.selected]
			m.queue = append(m.queue[:m.selected], m.queue[m.selected+1:]...)
			m.queue = append(m.queue, item)
			if m.selected >= len(m.queue) {
				m.selected = len(m.queue) - 1
			}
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
	switch key {
	case "q", "esc":
		m.screen = "queue"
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

func (m Model) openDiffCmd(item store.ReviewItem) tea.Cmd {
	return func() tea.Msg {
		key := item.Kind + ":" + item.DiffHash
		if cached, ok := m.diffCache[key]; ok {
			return diffMsg{cacheKey: key, diff: cached}
		}
		var (
			diff string
			err  error
		)
		if item.Kind == "pr" {
			repos, repoErr := m.db.ListRepos(context.Background())
			if repoErr != nil {
				return diffMsg{err: repoErr}
			}
			var repo store.Repo
			for _, r := range repos {
				if r.ID == item.RepoID {
					repo = r
					break
				}
			}
			if repo.GitHubOwner == nil || repo.GitHubName == nil {
				return diffMsg{err: fmt.Errorf("repo has no GitHub origin")}
			}
			n, parseErr := strconv.Atoi(item.Ref)
			if parseErr != nil {
				return diffMsg{err: parseErr}
			}
			diff, err = m.gh.PullRequestDiff(context.Background(), *repo.GitHubOwner, *repo.GitHubName, n)
		} else {
			diff, err = m.git.Diff(context.Background(), item.RepoPath, item.Ref)
		}
		if err != nil {
			return diffMsg{err: err}
		}
		return diffMsg{cacheKey: key, diff: diff}
	}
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
		line := fmt.Sprintf("%-8s %-14s %-34s +%d/-%d %-8s %-8s %s",
			item.Kind, item.RepoName, truncate(item.Title, 34), item.SizeAdded, item.SizeDeleted,
			blank(item.CIState), age(item.UpdatedAt), blank(item.Agent))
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
	return m.viewport.View() + "\n" + statusStyle.Render(m.status+"  j/k hunk J/K file za fold esc queue")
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
