package annotate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/asriel-dev-apps/specto/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func testClient(handler http.Handler) option.RequestOption {
	return option.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec.Result(), nil
	})})
}

func TestClaudeRequestUsesJSONSchemaAndParsesResponse(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	var body map[string]any
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(messageResponse(`{"risks":[{"file":"a.go","line_start":2,"line_end":3,"severity":"high","reason":"missing error handling"}],"intent_summary":"one\ntwo\nthree","test_impact":{"affected":["TestA"],"missing_coverage":["edge"]}}`)))
	})

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ann, err := NewClaude(db, option.WithBaseURL("http://specto.test"), testClient(handler)).Annotate(context.Background(), Request{
		Diff:     "diff --git a/a.go b/a.go\n",
		DiffHash: "hash",
		Repo:     "repo",
		Title:    "title",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ann.Risks) != 1 || ann.Risks[0].Severity != "high" || ann.TestImpact.Affected[0] != "TestA" {
		t.Fatalf("annotation=%#v", ann)
	}
	cfg, ok := body["output_config"].(map[string]any)
	if !ok {
		t.Fatalf("missing output_config in %#v", body)
	}
	format, ok := cfg["format"].(map[string]any)
	if !ok || format["type"] != "json_schema" {
		t.Fatalf("missing json_schema format: %#v", cfg)
	}
	schema, ok := format["schema"].(map[string]any)
	if !ok || schema["additionalProperties"] != false {
		t.Fatalf("schema not strict: %#v", format)
	}
}

func TestClaudeInvalidJSONRetriesOnceThenErrors(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(messageResponse(`not json`)))
	})

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = NewClaude(db, option.WithBaseURL("http://specto.test"), testClient(handler)).Annotate(context.Background(), Request{Diff: "x", DiffHash: "retry"})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d, want 2", calls.Load())
	}
}

func TestClaudeCacheHitDoesNotCallAPI(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	var calls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
	})

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertAnnotation(context.Background(), "cached", store.Annotation{
		Risks:         []store.Risk{{File: "a.go", LineStart: 1, LineEnd: 1, Severity: "low", Reason: "cached"}},
		IntentSummary: "cached",
		TestImpact:    store.TestImpact{},
		Model:         "m",
		CreatedAt:     time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	ann, err := NewClaude(db, option.WithBaseURL("http://specto.test"), testClient(handler)).Annotate(context.Background(), Request{Diff: "x", DiffHash: "cached"})
	if err != nil {
		t.Fatal(err)
	}
	if ann.IntentSummary != "cached" || calls.Load() != 0 {
		t.Fatalf("ann=%#v calls=%d", ann, calls.Load())
	}
}

func TestPrepareDiffOmittedFilesAreInPrompt(t *testing.T) {
	large := fileDiff("big.go", strings.Repeat("+x\n", 160000))
	small := fileDiff("small.go", "+ok\n")
	prepared, trunc := PrepareDiff(large + small)
	if len(prepared) > inputLimit {
		t.Fatalf("prepared size=%d", len(prepared))
	}
	if len(trunc.Omitted) != 1 || trunc.Omitted[0].Path != "big.go" {
		t.Fatalf("truncation=%#v", trunc)
	}
	prompt := BuildPrompt(Request{Diff: prepared, Truncation: trunc})
	if !strings.Contains(prompt, "[omitted: big.go") || strings.Contains(prompt, strings.Repeat("+x\n", 1000)) {
		t.Fatalf("prompt missing omitted note or includes big diff")
	}
}

func messageResponse(text string) string {
	encoded, _ := json.Marshal(text)
	return `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-8","content":[{"type":"text","text":` + string(encoded) + `}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`
}

func fileDiff(path, body string) string {
	return "diff --git a/" + path + " b/" + path + "\n--- a/" + path + "\n+++ b/" + path + "\n@@ -1 +1 @@\n" + body
}
