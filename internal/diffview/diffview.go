package diffview

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2/quick"
	"github.com/bluekeyes/go-gitdiff/gitdiff"
)

type Document struct {
	Files    []File
	Lines    []string
	LineRefs []LineRef
}

type File struct {
	OldName   string
	NewName   string
	Hunks     []Hunk
	StartLine int
	EndLine   int
}

type Hunk struct {
	FileIndex int
	Index     int
	StartLine int
	Added     int
	Deleted   int
	File      string
	NewLine   int
}

type Stats struct {
	Files   int
	Hunks   int
	Added   int
	Deleted int
	Context int
}

type LineRef struct {
	File string
	Line int
}

type Risk struct {
	File      string
	LineStart int
	LineEnd   int
	Severity  string
}

var (
	fileStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	hunkStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("13"))
	addStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	deleteStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	contextStyle = lipgloss.NewStyle()
)

func Parse(diff string) (Document, Stats, error) {
	files, _, err := gitdiff.Parse(strings.NewReader(diff))
	if err != nil {
		return Document{}, Stats{}, err
	}
	doc := Document{}
	stats := Stats{Files: len(files)}
	for fileIndex, f := range files {
		df := File{OldName: f.OldName, NewName: f.NewName, StartLine: len(doc.Lines)}
		name := f.NewName
		if name == "" || name == "/dev/null" {
			name = f.OldName
		}
		doc.Lines = append(doc.Lines, fileStyle.Render("diff -- "+name))
		doc.LineRefs = append(doc.LineRefs, LineRef{})
		if f.IsBinary {
			doc.Lines = append(doc.Lines, "  binary file changed")
			doc.LineRefs = append(doc.LineRefs, LineRef{})
		}
		for hunkIndex, frag := range f.TextFragments {
			stats.Hunks++
			h := Hunk{FileIndex: fileIndex, Index: hunkIndex, StartLine: len(doc.Lines), Added: int(frag.LinesAdded), Deleted: int(frag.LinesDeleted), File: name, NewLine: int(frag.NewPosition)}
			df.Hunks = append(df.Hunks, h)
			doc.Lines = append(doc.Lines, hunkStyle.Render(strings.TrimRight(frag.Header(), "\n")))
			doc.LineRefs = append(doc.LineRefs, LineRef{})
			newLine := int(frag.NewPosition)
			for _, line := range frag.Lines {
				switch line.Op {
				case gitdiff.OpAdd:
					stats.Added++
					doc.Lines = append(doc.Lines, addStyle.Render("+"+strings.TrimRight(line.Line, "\n")))
					doc.LineRefs = append(doc.LineRefs, LineRef{File: name, Line: newLine})
					newLine++
				case gitdiff.OpDelete:
					stats.Deleted++
					doc.Lines = append(doc.Lines, deleteStyle.Render("-"+strings.TrimRight(line.Line, "\n")))
					doc.LineRefs = append(doc.LineRefs, LineRef{})
				case gitdiff.OpContext:
					stats.Context++
					doc.Lines = append(doc.Lines, contextStyle.Render(" "+strings.TrimRight(line.Line, "\n")))
					doc.LineRefs = append(doc.LineRefs, LineRef{File: name, Line: newLine})
					newLine++
				}
			}
		}
		df.EndLine = len(doc.Lines)
		doc.Files = append(doc.Files, df)
	}
	return doc, stats, nil
}

func (d Document) HunkAt(index int) (Hunk, bool) {
	var n int
	for _, f := range d.Files {
		for _, h := range f.Hunks {
			if n == index {
				return h, true
			}
			n++
		}
	}
	return Hunk{}, false
}

func (d Document) Render(collapsed map[int]bool) []string {
	return d.render(collapsed, nil)
}

func (d Document) RenderWithRisks(collapsed map[int]bool, risks []Risk) []string {
	return d.render(collapsed, risks)
}

func (d Document) render(collapsed map[int]bool, risks []Risk) []string {
	renderLine := func(i int) string {
		if i < 0 || i >= len(d.Lines) {
			return ""
		}
		if sev := d.severityAt(i, risks); sev != "" {
			return marker(sev) + " " + d.Lines[i]
		}
		return "  " + d.Lines[i]
	}
	if len(collapsed) == 0 {
		lines := make([]string, 0, len(d.Lines))
		for i := range d.Lines {
			lines = append(lines, renderLine(i))
		}
		return lines
	}
	lines := make([]string, 0, len(d.Lines))
	for i, f := range d.Files {
		if f.StartLine < len(d.Lines) {
			lines = append(lines, renderLine(f.StartLine))
		}
		if collapsed[i] {
			lines = append(lines, fmt.Sprintf("  folded (%d hunks)", len(f.Hunks)))
			continue
		}
		start := f.StartLine + 1
		if start < 0 {
			start = 0
		}
		end := f.EndLine
		if end > len(d.Lines) {
			end = len(d.Lines)
		}
		if start < end {
			for j := start; j < end; j++ {
				lines = append(lines, renderLine(j))
			}
		}
	}
	return lines
}

func (d Document) severityAt(lineIndex int, risks []Risk) string {
	if lineIndex >= len(d.LineRefs) {
		return ""
	}
	ref := d.LineRefs[lineIndex]
	if ref.File == "" || ref.Line == 0 {
		return ""
	}
	best := ""
	for _, r := range risks {
		if r.File == ref.File && ref.Line >= r.LineStart && ref.Line <= r.LineEnd && severityRank(r.Severity) > severityRank(best) {
			best = r.Severity
		}
	}
	return best
}

func marker(severity string) string {
	switch severity {
	case "critical":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render("!")
	case "high":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("!")
	case "medium":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("11")).Render("*")
	case "low":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Render(".")
	default:
		return " "
	}
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func (d Document) HunkLines() []int {
	var lines []int
	for _, f := range d.Files {
		for _, h := range f.Hunks {
			lines = append(lines, h.StartLine)
		}
	}
	return lines
}

func (d Document) FileLines() []int {
	lines := make([]int, 0, len(d.Files))
	for _, f := range d.Files {
		lines = append(lines, f.StartLine)
	}
	return lines
}

func HighlightSnippet(filename, source string) string {
	var out bytes.Buffer
	lexer := filepath.Base(filename)
	if err := quick.Highlight(&out, source, lexer, "terminal256", "github"); err == nil {
		return out.String()
	}
	return source
}
