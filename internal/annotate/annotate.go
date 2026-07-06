package annotate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/asriel-dev-apps/specto/internal/store"
)

const (
	DefaultModel = "claude-opus-4-8"
	inputLimit   = 300 * 1024
)

type Annotator interface {
	Annotate(ctx context.Context, req Request) (*Annotation, error)
}

type Request struct {
	Diff         string
	DiffHash     string
	Repo         string
	Title        string
	Truncation   Truncation
	UseCacheOnly bool
}

type Truncation struct {
	Omitted []OmittedFile
}

type OmittedFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
}

type Annotation struct {
	Risks         []Risk     `json:"risks"`
	IntentSummary string     `json:"intent_summary"`
	TestImpact    TestImpact `json:"test_impact"`
	Model         string     `json:"-"`
	CreatedAt     int64      `json:"-"`
}

type Risk struct {
	File      string `json:"file"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
	Severity  string `json:"severity"`
	Reason    string `json:"reason"`
}

type TestImpact struct {
	Affected        []string `json:"affected"`
	MissingCoverage []string `json:"missing_coverage"`
}

type Claude struct {
	db     *store.DB
	client anthropic.Client
	model  string
	now    func() time.Time
}

func NewClaude(db *store.DB, opts ...option.RequestOption) *Claude {
	model := os.Getenv("SPECTO_ANNOTATE_MODEL")
	if model == "" {
		model = DefaultModel
	}
	return NewClaudeWithModel(db, model, opts...)
}

func NewClaudeWithModel(db *store.DB, model string, opts ...option.RequestOption) *Claude {
	if env := os.Getenv("SPECTO_ANNOTATE_MODEL"); env != "" {
		model = env
	}
	if model == "" {
		model = DefaultModel
	}
	return &Claude{
		db:     db,
		client: anthropic.NewClient(opts...),
		model:  model,
		now:    time.Now,
	}
}

func (c *Claude) Annotate(ctx context.Context, req Request) (*Annotation, error) {
	hash := req.DiffHash
	if hash == "" {
		hash = HashDiff(req.Diff)
	}
	if c.db != nil {
		if ann, ok, err := c.db.GetAnnotation(ctx, hash); err != nil {
			return nil, err
		} else if ok {
			return fromStore(ann)
		}
	}
	if req.UseCacheOnly {
		return nil, store.ErrNotFound
	}

	prompt := BuildPrompt(req)
	var last error
	for attempt := 0; attempt < 2; attempt++ {
		msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     anthropic.Model(c.model),
			MaxTokens: 4096,
			System: []anthropic.TextBlockParam{{
				Text: "You are a pre-review annotation engine for code review. Read the diff and return only JSON matching the schema: risky locations such as security, breaking compatibility, or missing error handling; a three-line Japanese intent summary; and test impact including affected tests and missing coverage.",
			}},
			Messages: []anthropic.MessageParam{
				anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
			},
			OutputConfig: anthropic.OutputConfigParam{
				Format: anthropic.JSONOutputFormatParam{Schema: Schema()},
			},
		})
		if err != nil {
			return nil, classifyError(err)
		}
		if msg.StopReason == anthropic.StopReasonRefusal {
			return nil, errors.New("注釈を生成できませんでした")
		}
		if msg.StopReason == anthropic.StopReasonMaxTokens {
			return nil, errors.New("注釈生成が最大トークンに達しました")
		}
		ann, err := parseMessage(msg)
		if err != nil {
			last = err
			continue
		}
		ann.Model = c.model
		ann.CreatedAt = c.now().Unix()
		if c.db != nil {
			if err := c.db.UpsertAnnotation(ctx, hash, toStore(*ann)); err != nil {
				return nil, err
			}
		}
		return ann, nil
	}
	return nil, last
}

func BuildPrompt(req Request) string {
	var b strings.Builder
	b.WriteString("Repository: ")
	b.WriteString(req.Repo)
	b.WriteString("\nItem: ")
	b.WriteString(req.Title)
	b.WriteString("\n\nDiff:\n")
	b.WriteString(req.Diff)
	if len(req.Truncation.Omitted) > 0 {
		b.WriteString("\n\nOmitted files due to input limit:\n")
		for _, f := range req.Truncation.Omitted {
			b.WriteString(fmt.Sprintf("[omitted: %s (+%d/-%d)]\n", f.Path, f.Added, f.Deleted))
		}
	}
	return b.String()
}

func PrepareDiff(diff string) (string, Truncation) {
	if len(diff) <= inputLimit {
		return diff, Truncation{}
	}
	files := splitFiles(diff)
	sort.Slice(files, func(i, j int) bool { return len(files[i].Text) > len(files[j].Text) })
	omitted := make(map[int]bool)
	total := len(diff)
	for _, f := range files {
		if total <= inputLimit {
			break
		}
		omitted[f.Index] = true
		total -= len(f.Text)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Index < files[j].Index })
	var b strings.Builder
	var trunc Truncation
	for _, f := range files {
		if omitted[f.Index] {
			trunc.Omitted = append(trunc.Omitted, OmittedFile{Path: f.Path, Added: f.Added, Deleted: f.Deleted})
			continue
		}
		b.WriteString(f.Text)
	}
	return b.String(), trunc
}

func HashDiff(diff string) string {
	sum := sha256.Sum256([]byte(diff))
	return hex.EncodeToString(sum[:])
}

func Schema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"risks", "intent_summary", "test_impact"},
		"properties": map[string]any{
			"risks": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []any{"file", "line_start", "line_end", "severity", "reason"},
					"properties": map[string]any{
						"file":       map[string]any{"type": "string"},
						"line_start": map[string]any{"type": "integer"},
						"line_end":   map[string]any{"type": "integer"},
						"severity":   map[string]any{"type": "string", "enum": []any{"critical", "high", "medium", "low"}},
						"reason":     map[string]any{"type": "string"},
					},
				},
			},
			"intent_summary": map[string]any{"type": "string"},
			"test_impact": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []any{"affected", "missing_coverage"},
				"properties": map[string]any{
					"affected":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"missing_coverage": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
	}
}

func parseMessage(msg *anthropic.Message) (*Annotation, error) {
	var text strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	var ann Annotation
	if err := json.Unmarshal([]byte(text.String()), &ann); err != nil {
		return nil, err
	}
	if err := validate(ann); err != nil {
		return nil, err
	}
	return &ann, nil
}

func validate(ann Annotation) error {
	if ann.IntentSummary == "" {
		return errors.New("annotation missing intent_summary")
	}
	for _, r := range ann.Risks {
		if r.File == "" || r.LineStart <= 0 || r.LineEnd < r.LineStart || r.Reason == "" {
			return errors.New("annotation risk is invalid")
		}
		switch r.Severity {
		case "critical", "high", "medium", "low":
		default:
			return fmt.Errorf("annotation risk severity %q is invalid", r.Severity)
		}
	}
	return nil
}

func classifyError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized:
			return errors.New("Anthropic APIキーが無効です")
		case http.StatusTooManyRequests:
			return errors.New("Anthropic APIのレート制限に達しました")
		}
	}
	return err
}

func toStore(ann Annotation) store.Annotation {
	risks := make([]store.Risk, 0, len(ann.Risks))
	for _, r := range ann.Risks {
		risks = append(risks, store.Risk{File: r.File, LineStart: r.LineStart, LineEnd: r.LineEnd, Severity: r.Severity, Reason: r.Reason})
	}
	return store.Annotation{
		Risks:         risks,
		IntentSummary: ann.IntentSummary,
		TestImpact: store.TestImpact{
			Affected:        ann.TestImpact.Affected,
			MissingCoverage: ann.TestImpact.MissingCoverage,
		},
		Model:     ann.Model,
		CreatedAt: ann.CreatedAt,
	}
}

func fromStore(ann store.Annotation) (*Annotation, error) {
	risks := make([]Risk, 0, len(ann.Risks))
	for _, r := range ann.Risks {
		risks = append(risks, Risk{File: r.File, LineStart: r.LineStart, LineEnd: r.LineEnd, Severity: r.Severity, Reason: r.Reason})
	}
	return &Annotation{
		Risks:         risks,
		IntentSummary: ann.IntentSummary,
		TestImpact:    TestImpact{Affected: ann.TestImpact.Affected, MissingCoverage: ann.TestImpact.MissingCoverage},
		Model:         ann.Model,
		CreatedAt:     ann.CreatedAt,
	}, nil
}

type diffFile struct {
	Index   int
	Path    string
	Text    string
	Added   int
	Deleted int
}

func splitFiles(diff string) []diffFile {
	starts := []int{}
	for off := 0; ; {
		i := strings.Index(diff[off:], "diff --git ")
		if i < 0 {
			break
		}
		starts = append(starts, off+i)
		off += i + len("diff --git ")
	}
	if len(starts) == 0 {
		return []diffFile{{Text: diff, Path: "(diff)"}}
	}
	var files []diffFile
	for i, start := range starts {
		end := len(diff)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		text := diff[start:end]
		files = append(files, diffFile{Index: i, Text: text, Path: filePath(text), Added: countPrefix(text, "+"), Deleted: countPrefix(text, "-")})
	}
	return files
}

func filePath(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			return strings.TrimPrefix(line, "+++ b/")
		}
		if strings.HasPrefix(line, "--- a/") {
			return strings.TrimPrefix(line, "--- a/")
		}
	}
	fields := strings.Fields(strings.SplitN(text, "\n", 2)[0])
	if len(fields) >= 4 {
		return strings.TrimPrefix(fields[3], "b/")
	}
	return "(unknown)"
}

func countPrefix(text, prefix string) int {
	var n int
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, prefix+prefix+prefix) {
			n++
		}
	}
	return n
}

func ParseOmittedLine(line string) (OmittedFile, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "[omitted: ") || !strings.HasSuffix(line, "]") {
		return OmittedFile{}, false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(line, "[omitted: "), "]")
	parts := strings.Split(body, " ")
	if len(parts) < 2 {
		return OmittedFile{}, false
	}
	counts := strings.Trim(parts[len(parts)-1], "()")
	counts = strings.ReplaceAll(counts, "+", "")
	ab := strings.Split(counts, "/-")
	if len(ab) != 2 {
		return OmittedFile{}, false
	}
	added, err1 := strconv.Atoi(ab[0])
	deleted, err2 := strconv.Atoi(ab[1])
	if err1 != nil || err2 != nil {
		return OmittedFile{}, false
	}
	return OmittedFile{Path: strings.Join(parts[:len(parts)-1], " "), Added: added, Deleted: deleted}, true
}
