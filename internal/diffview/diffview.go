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
	Files []File
	Lines []string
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
		if f.IsBinary {
			doc.Lines = append(doc.Lines, "  binary file changed")
		}
		for hunkIndex, frag := range f.TextFragments {
			stats.Hunks++
			h := Hunk{FileIndex: fileIndex, Index: hunkIndex, StartLine: len(doc.Lines), Added: int(frag.LinesAdded), Deleted: int(frag.LinesDeleted), File: name, NewLine: int(frag.NewPosition)}
			df.Hunks = append(df.Hunks, h)
			doc.Lines = append(doc.Lines, hunkStyle.Render(strings.TrimRight(frag.Header(), "\n")))
			for _, line := range frag.Lines {
				switch line.Op {
				case gitdiff.OpAdd:
					stats.Added++
					doc.Lines = append(doc.Lines, addStyle.Render("+"+strings.TrimRight(line.Line, "\n")))
				case gitdiff.OpDelete:
					stats.Deleted++
					doc.Lines = append(doc.Lines, deleteStyle.Render("-"+strings.TrimRight(line.Line, "\n")))
				case gitdiff.OpContext:
					stats.Context++
					doc.Lines = append(doc.Lines, contextStyle.Render(" "+strings.TrimRight(line.Line, "\n")))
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
	if len(collapsed) == 0 {
		return append([]string(nil), d.Lines...)
	}
	lines := make([]string, 0, len(d.Lines))
	for i, f := range d.Files {
		if f.StartLine < len(d.Lines) {
			lines = append(lines, d.Lines[f.StartLine])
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
			lines = append(lines, d.Lines[start:end]...)
		}
	}
	return lines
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
