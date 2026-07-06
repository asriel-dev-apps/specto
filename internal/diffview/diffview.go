package diffview

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v2/quick"
	"github.com/bluekeyes/go-gitdiff/gitdiff"

	"github.com/asriel-dev-apps/specto/internal/ui/styles"
)

type Document struct {
	Files    []File
	Lines    []string
	LineRefs []LineRef
	RawLines []RawLine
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
	EndLine   int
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

type RawLine struct {
	Kind    string
	Text    string
	File    string
	NewLine int
}

type Risk struct {
	File      string
	LineStart int
	LineEnd   int
	Severity  string
}

func Parse(diff string) (Document, Stats, error) {
	theme := styles.Dark()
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
		doc.Lines = append(doc.Lines, theme.File.Render("diff -- "+name))
		doc.LineRefs = append(doc.LineRefs, LineRef{})
		doc.RawLines = append(doc.RawLines, RawLine{Kind: "file", Text: "diff -- " + name})
		if f.IsBinary {
			doc.Lines = append(doc.Lines, "  binary file changed")
			doc.LineRefs = append(doc.LineRefs, LineRef{})
			doc.RawLines = append(doc.RawLines, RawLine{Kind: "binary", Text: "  binary file changed"})
		}
		for hunkIndex, frag := range f.TextFragments {
			stats.Hunks++
			h := Hunk{FileIndex: fileIndex, Index: hunkIndex, StartLine: len(doc.Lines), Added: int(frag.LinesAdded), Deleted: int(frag.LinesDeleted), File: name, NewLine: int(frag.NewPosition)}
			df.Hunks = append(df.Hunks, h)
			header := strings.TrimRight(frag.Header(), "\n")
			doc.Lines = append(doc.Lines, theme.Hunk.Render(header))
			doc.LineRefs = append(doc.LineRefs, LineRef{})
			doc.RawLines = append(doc.RawLines, RawLine{Kind: "hunk", Text: header, File: name})
			newLine := int(frag.NewPosition)
			for _, line := range frag.Lines {
				text := strings.TrimRight(line.Line, "\n")
				switch line.Op {
				case gitdiff.OpAdd:
					stats.Added++
					doc.Lines = append(doc.Lines, theme.Add.Render("+"+text))
					doc.LineRefs = append(doc.LineRefs, LineRef{File: name, Line: newLine})
					doc.RawLines = append(doc.RawLines, RawLine{Kind: "add", Text: text, File: name, NewLine: newLine})
					newLine++
				case gitdiff.OpDelete:
					stats.Deleted++
					doc.Lines = append(doc.Lines, theme.Delete.Render("-"+text))
					doc.LineRefs = append(doc.LineRefs, LineRef{})
					doc.RawLines = append(doc.RawLines, RawLine{Kind: "delete", Text: text, File: name})
				case gitdiff.OpContext:
					stats.Context++
					doc.Lines = append(doc.Lines, theme.Context.Render(" "+text))
					doc.LineRefs = append(doc.LineRefs, LineRef{File: name, Line: newLine})
					doc.RawLines = append(doc.RawLines, RawLine{Kind: "context", Text: text, File: name, NewLine: newLine})
					newLine++
				}
			}
			df.Hunks[len(df.Hunks)-1].EndLine = len(doc.Lines)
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
	return d.RenderStyled(collapsed, nil, styles.Dark())
}

func (d Document) RenderWithRisks(collapsed map[int]bool, risks []Risk) []string {
	return d.RenderStyled(collapsed, risks, styles.Dark())
}

func (d Document) RenderStyled(collapsed map[int]bool, risks []Risk, theme styles.Theme) []string {
	return d.renderUnified(collapsed, risks, theme)
}

func (d Document) RenderSideBySide(collapsed map[int]bool, risks []Risk, theme styles.Theme, width int) []string {
	if width < 20 {
		width = 20
	}
	sep := " │ "
	colWidth := max(4, (width-2-len(sep))/2)
	lines := make([]string, 0, len(d.Lines))
	for i, f := range d.Files {
		if f.StartLine < len(d.RawLines) {
			lines = append(lines, d.renderDecoratedRaw(f.StartLine, risks, theme))
		}
		if collapsed[i] {
			lines = append(lines, "  "+fmt.Sprintf("folded (%d hunks)", len(f.Hunks)))
			continue
		}
		for _, h := range f.Hunks {
			if h.StartLine < len(d.RawLines) {
				lines = append(lines, d.renderDecoratedRaw(h.StartLine, risks, theme))
			}
			for _, pair := range d.sidePairs(h) {
				ref := pair.Right.ref()
				if ref.File == "" {
					ref = pair.Left.ref()
				}
				gutter := "  "
				if sev := d.severityForRef(ref, risks); sev != "" {
					gutter = marker(sev, theme) + " "
				}
				left := renderSideCell(pair.Left, true, theme, colWidth)
				right := renderSideCell(pair.Right, false, theme, colWidth)
				lines = append(lines, gutter+left+theme.Separator.Render(sep)+right)
			}
		}
	}
	return lines
}

func (d Document) renderUnified(collapsed map[int]bool, risks []Risk, theme styles.Theme) []string {
	renderLine := func(i int) string {
		if i < 0 || i >= len(d.Lines) {
			return ""
		}
		if sev := d.severityAt(i, risks); sev != "" {
			return marker(sev, theme) + " " + d.renderRaw(i, theme)
		}
		return "  " + d.renderRaw(i, theme)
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

func (d Document) HunkLinesForMode(collapsed map[int]bool, sideBySide bool) []int {
	lines := make([]int, 0)
	offset := 0
	for fileIndex, f := range d.Files {
		offset++
		if collapsed[fileIndex] {
			offset++
			continue
		}
		for _, h := range f.Hunks {
			lines = append(lines, offset)
			offset++
			if sideBySide {
				offset += len(d.sidePairs(h))
			} else {
				offset += max(0, h.EndLine-h.StartLine-1)
			}
		}
	}
	return lines
}

func (d Document) FileLinesForMode(collapsed map[int]bool, sideBySide bool) []int {
	lines := make([]int, 0, len(d.Files))
	offset := 0
	for fileIndex, f := range d.Files {
		lines = append(lines, offset)
		offset++
		if collapsed[fileIndex] {
			offset++
			continue
		}
		for _, h := range f.Hunks {
			offset++
			if sideBySide {
				offset += len(d.sidePairs(h))
			} else {
				offset += max(0, h.EndLine-h.StartLine-1)
			}
		}
	}
	return lines
}

type SidePair struct {
	Left  SideCell
	Right SideCell
}

type SideCell struct {
	Kind    string
	Text    string
	File    string
	NewLine int
}

func (c SideCell) ref() LineRef {
	return LineRef{File: c.File, Line: c.NewLine}
}

func (d Document) SideBySidePairs(h Hunk) []SidePair {
	return d.sidePairs(h)
}

func (d Document) sidePairs(h Hunk) []SidePair {
	start := h.StartLine + 1
	end := h.EndLine
	if end == 0 || end > len(d.RawLines) {
		end = len(d.RawLines)
	}
	var pairs []SidePair
	for i := start; i < end; {
		line := d.RawLines[i]
		switch line.Kind {
		case "context":
			cell := sideCell(line)
			pairs = append(pairs, SidePair{Left: cell, Right: cell})
			i++
		case "delete":
			var deletes, adds []RawLine
			for i < end && d.RawLines[i].Kind == "delete" {
				deletes = append(deletes, d.RawLines[i])
				i++
			}
			for i < end && d.RawLines[i].Kind == "add" {
				adds = append(adds, d.RawLines[i])
				i++
			}
			n := max(len(deletes), len(adds))
			for j := 0; j < n; j++ {
				var p SidePair
				if j < len(deletes) {
					p.Left = sideCell(deletes[j])
				}
				if j < len(adds) {
					p.Right = sideCell(adds[j])
				}
				pairs = append(pairs, p)
			}
		case "add":
			var adds []RawLine
			for i < end && d.RawLines[i].Kind == "add" {
				adds = append(adds, d.RawLines[i])
				i++
			}
			for _, add := range adds {
				pairs = append(pairs, SidePair{Right: sideCell(add)})
			}
		default:
			i++
		}
	}
	return pairs
}

func sideCell(line RawLine) SideCell {
	return SideCell{Kind: line.Kind, Text: line.Text, File: line.File, NewLine: line.NewLine}
}

func renderSideCell(cell SideCell, left bool, theme styles.Theme, width int) string {
	if cell.Kind == "" {
		return theme.Empty.Render(pad("", width))
	}
	prefix := " "
	style := theme.Context
	switch cell.Kind {
	case "add":
		prefix = "+"
		style = theme.Add
	case "delete":
		prefix = "-"
		style = theme.Delete
	}
	return style.Render(pad(truncate(prefix+cell.Text, width), width))
}

func (d Document) renderDecoratedRaw(i int, risks []Risk, theme styles.Theme) string {
	if sev := d.severityAt(i, risks); sev != "" {
		return marker(sev, theme) + " " + d.renderRaw(i, theme)
	}
	return "  " + d.renderRaw(i, theme)
}

func (d Document) renderRaw(i int, theme styles.Theme) string {
	if i < 0 || i >= len(d.RawLines) {
		if i >= 0 && i < len(d.Lines) {
			return d.Lines[i]
		}
		return ""
	}
	line := d.RawLines[i]
	switch line.Kind {
	case "file":
		return theme.File.Render(line.Text)
	case "hunk":
		return theme.Hunk.Render(line.Text)
	case "add":
		return theme.Add.Render("+" + line.Text)
	case "delete":
		return theme.Delete.Render("-" + line.Text)
	case "context":
		return theme.Context.Render(" " + line.Text)
	default:
		return line.Text
	}
}

func (d Document) severityAt(lineIndex int, risks []Risk) string {
	if lineIndex >= len(d.LineRefs) {
		return ""
	}
	return d.severityForRef(d.LineRefs[lineIndex], risks)
}

func (d Document) severityForRef(ref LineRef, risks []Risk) string {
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

func marker(severity string, theme styles.Theme) string {
	switch severity {
	case "critical":
		return theme.Critical.Render("!")
	case "high":
		return theme.High.Render("!")
	case "medium":
		return theme.Medium.Render("*")
	case "low":
		return theme.Low.Render(".")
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
