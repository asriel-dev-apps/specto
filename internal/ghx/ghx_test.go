package ghx

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/asriel-dev-apps/specto/internal/actions"
)

type fakeREST struct {
	method string
	path   string
	body   string
	status int
	resp   string
}

func (f *fakeREST) RequestWithContext(_ context.Context, method, path string, body io.Reader) (*http.Response, error) {
	f.method = method
	f.path = path
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		f.body = string(b)
	}
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(f.resp)),
	}, nil
}

func TestSubmitReviewRESTRequest(t *testing.T) {
	rest := &fakeREST{status: http.StatusOK}
	c := Client{rest: rest, graphQL: fakeGraphQL{}}
	req := actions.ReviewRequest{Event: "APPROVE", Comments: []actions.ReviewComment{{Path: "a.go", Line: 1, Side: "RIGHT"}}}
	if err := c.SubmitReview(context.Background(), "o", "r", 7, req); err != nil {
		t.Fatal(err)
	}
	if rest.method != http.MethodPost || rest.path != "repos/o/r/pulls/7/reviews" {
		t.Fatalf("request %s %s", rest.method, rest.path)
	}
	if !strings.Contains(rest.body, `"event":"APPROVE"`) || !strings.Contains(rest.body, `"side":"RIGHT"`) {
		t.Fatalf("body=%s", rest.body)
	}
}

func TestMergeRESTRequestAndErrorMessage(t *testing.T) {
	rest := &fakeREST{status: http.StatusConflict, resp: `{"message":"head changed"}`}
	c := Client{rest: rest, graphQL: fakeGraphQL{}}
	err := c.MergePullRequest(context.Background(), "o", "r", 7)
	if err == nil || err.Error() != "head changed" {
		t.Fatalf("err=%v, want head changed", err)
	}
	if rest.method != http.MethodPut || rest.path != "repos/o/r/pulls/7/merge" {
		t.Fatalf("request %s %s", rest.method, rest.path)
	}
	if !strings.Contains(rest.body, `"merge_method":"merge"`) {
		t.Fatalf("body=%s", rest.body)
	}
}

type fakeGraphQL struct{}

func (fakeGraphQL) DoWithContext(context.Context, string, map[string]interface{}, interface{}) error {
	return nil
}
