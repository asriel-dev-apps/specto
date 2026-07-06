package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/asriel-dev-apps/specto/internal/store"
)

type ReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
}

type ReviewRequest struct {
	Event    string          `json:"event"`
	Body     string          `json:"body,omitempty"`
	Comments []ReviewComment `json:"comments,omitempty"`
}

type Merger interface {
	SubmitReview(context.Context, string, string, int, ReviewRequest) error
	MergePullRequest(context.Context, string, string, int) error
}

func WriteFeedback(ctx context.Context, db *store.DB, item store.ReviewItem) (string, error) {
	comments, err := db.ListComments(ctx, item.ID, "draft")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Review feedback (specto)\n\n")
	for _, c := range sortedComments(comments) {
		b.WriteString(fmt.Sprintf("## %s:%d\n", c.File, c.Line))
		b.WriteString(c.Body)
		b.WriteString("\n\n")
	}
	dir := filepath.Join(item.Ref, ".specto")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "feedback.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	if err := db.UpdateCommentState(ctx, item.ID, "draft", "fed_back"); err != nil {
		return "", err
	}
	return path, nil
}

func SubmitReview(ctx context.Context, db *store.DB, gh Merger, item store.ReviewItem, owner, repo string, number int, event, body string) error {
	if event == "REQUEST_CHANGES" && strings.TrimSpace(body) == "" {
		return fmt.Errorf("request-changes requires body")
	}
	comments, err := db.ListComments(ctx, item.ID, "draft")
	if err != nil {
		return err
	}
	req := ReviewRequest{Event: event, Body: body}
	for _, c := range sortedComments(comments) {
		req.Comments = append(req.Comments, ReviewComment{Path: c.File, Line: c.Line, Side: "RIGHT"})
	}
	if err := gh.SubmitReview(ctx, owner, repo, number, req); err != nil {
		return err
	}
	if err := db.UpdateCommentState(ctx, item.ID, "draft", "submitted"); err != nil {
		return err
	}
	return db.UpdateReviewState(ctx, item.ID, reviewState(event))
}

func Merge(ctx context.Context, db *store.DB, gh Merger, item store.ReviewItem, owner, repo string, number int) error {
	if err := gh.MergePullRequest(ctx, owner, repo, number); err != nil {
		return err
	}
	return db.UpdateReviewState(ctx, item.ID, "merged")
}

func sortedComments(comments []store.Comment) []store.Comment {
	out := append([]store.Comment(nil), comments...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func reviewState(event string) string {
	switch event {
	case "APPROVE":
		return "approved"
	case "REQUEST_CHANGES":
		return "changes_requested"
	default:
		return "commented"
	}
}

func DecodeErrorMessage(resp *http.Response, body []byte) error {
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && payload.Message != "" {
		return errors.New(payload.Message)
	}
	return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
}

func EncodeJSON(v any) (*bytes.Reader, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(body), nil
}
