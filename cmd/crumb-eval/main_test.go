package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestMatrixUsesRealGenerator checks generated artifacts, accounting and reports against a local
// provider.
func TestMatrixUsesRealGenerator(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "crumb")
	if out, err := exec.Command("go", "build", "-o", exe, "../crumb").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	ref, err := filepath.Abs("../crumb/testdata/search.crumb.diff")
	if err != nil {
		t.Fatal(err)
	}
	judge, home := perfectJudge(t, ref)
	var requests atomic.Int32
	server := matrixProvider(t, &requests)
	defer server.Close()
	isolateSettings(t)
	writeSettings(t, strings.Join([]string{
		"CRUMB_BASE_URL=" + server.URL,
		"CRUMB_API_KEY=synthetic-eval",
		"CRUMB_JUDGE_MODEL=grader",
		"CRUMB_JUDGE_BASE_URL=" + judge.URL,
		"CRUMB_JUDGE_API_KEY=synthetic-judge",
		"CRUMB_REASONING_EFFORT=ignored",
		"CRUMB_EVAL_EFFORTS=default,low",
		"CRUMB_EVAL_ROUNDS=2",
	}, "\n"))
	args := []string{
		"-llm-log", "-request-timeout", "0",
		"-crumb", exe, "-out", dir,
		"-models", "a,b",
		"-price", "a=2,1,4", "-price", "b=2,1,4", "-usd-target", "0.0005",
		ref, ref,
	}
	var text bytes.Buffer
	if err := evaluate(t.Context(), args, &text); err != nil {
		t.Fatalf("%s %v", text.String(), err)
	}
	// Each of two models and two efforts needs a fresh two-turn generation in both rounds.
	if got := requests.Load(); got != 16 {
		t.Fatalf("expected 16 generator requests across independent trials, got %d", got)
	}
	if strings.Count(text.String(), "score ") != 16 {
		t.Fatalf("expected both references to share each generation: %s", text.String())
	}
	history := filepath.Join(dir, "history.jsonl")
	checkSuccessfulTrials(t, dir, history)
	checkFailedTrials(t, dir, exe, ref, history, judge.URL)
	checkTrialCache(t, home)
	checkTrialCharts(t, history)
}

// checkTrialCache ensures live trials leave no review artifacts in the isolated user cache.
func checkTrialCache(t *testing.T, home string) {
	t.Helper()
	err := filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(entry.Name(), ".crumb.diff") {
			t.Errorf("evaluation wrote a cached review at %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// matrixProvider simulates a tool call and a review for every generator invocation.
func matrixProvider(t *testing.T, requests *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Decode only the request fields checked by the mock provider.
		var body struct {
			Model  string // Model selected for this trial.
			Effort string `json:"reasoning_effort"` // Requested effort, empty for the provider default.
			// Conversation sent to the generator's endpoint.
			Messages []struct {
				Content string // Prompt text checked for leaked reference previews.
			}
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) < 2 {
			t.Error("invalid generator request")
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-eval" {
			t.Error("missing test credential")
		}
		requests.Add(1)
		checkGeneratorInput(t, body.Effort, body.Messages[1].Content)
		if body.Model == "fail" {
			http.Error(w, "private diagnostic", http.StatusTooManyRequests)
			return
		}
		const reviewReply = `{"parts":[
			{"id": 1, "blocks": [
				{"end": 5, "replacement": "const [query, setQuery, term] = useDeferredSearchTerm();"},
				{"end": 13, "replacement": "const rows = useMemoizedNameFilter(projects, term);"}
			]},
			{"id": 2, "blocks": [
				{"end": 6, "brief": "Search ignores case and outer spaces. Results may lag as you type."}
			]}
		]}`
		content := reviewReply
		if len(body.Messages) == 2 {
			content = `{"tool":"inspect_diff","arguments":{"part":1,"start":1,"end":1}}`
		}
		choice := map[string]any{"message": map[string]string{"content": content}}
		answer := map[string]any{"choices": []any{choice}}
		if body.Model != "missing" {
			answer["usage"] = map[string]any{
				"prompt_tokens":         100,
				"completion_tokens":     25,
				"prompt_tokens_details": map[string]int{"cached_tokens": 50},
			}
		}
		json.NewEncoder(w).Encode(answer)
	}))
}

// checkGeneratorInput verifies that the requested effort and unannotated source reached the generator.
func checkGeneratorInput(t *testing.T, effort, input string) {
	t.Helper()
	if !strings.Contains(input, "useDeferredValue") {
		t.Error("missing original source")
	}
	if strings.Contains(input, "useDeferredSearchTerm") || strings.Contains(input, "# CRUMB") {
		t.Error("reference annotations leaked to the generator")
	}
	if effort != "" && effort != "low" {
		t.Errorf("unexpected effort %q", effort)
	}
}

// checkSuccessfulTrials verifies the history records against the saved artifacts and call logs.
func checkSuccessfulTrials(t *testing.T, dir, history string) {
	t.Helper()
	data, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("synthetic-eval")) || bytes.Contains(data, []byte("useDeferred")) {
		t.Fatal("history leaked source or key")
	}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var p point
		if err := json.Unmarshal(line, &p); err != nil {
			t.Fatal(err)
		}
		checkTrialScore(t, p)
		checkTrialArtifacts(t, dir, p)
	}
}

// checkTrialScore checks the measured resource usage and resulting weighted score.
func checkTrialScore(t *testing.T, p point) {
	t.Helper()
	wantQuality := Quality{Similarity: 1, Precision: 3 / (3 + 1e-10), Recall: 1}
	if p.Status != "ok" || p.Score == nil || p.Quality == nil || *p.Quality != wantQuality {
		t.Fatalf("expected a scored perfect match, got %s", p)
	}
	checkTrialCost(t, p)
	if p.Scoring.Embedding != embeddingVersion || p.Scoring.Judge != "grader" || p.JudgeUsage == nil || p.JudgeUsage.Turns != 4 {
		t.Fatal("missing evaluation configuration or judge calls")
	}
	// Spending the USD target earns five of the ten available cost points.
	want := .4 + .2*wantQuality.Precision + .2 + .05 + .1/(1+p.Millis/10000)
	if math.Abs(*p.Score-want) > 1e-14 {
		t.Fatalf("score %.16f, want %.16f", *p.Score, want)
	}
}

// checkTrialArtifacts checks the build identity, timing, private log and generated review.
func checkTrialArtifacts(t *testing.T, dir string, p point) {
	t.Helper()
	if p.Millis <= 0 || p.Version == "" || len(p.SHA256) != 64 || p.Started.IsZero() {
		t.Fatalf("missing build or timing information: %s", p)
	}
	checkCallTrace(t, filepath.Join(dir, p.Log))
	generated, err := os.ReadFile(filepath.Join(dir, p.Artifact))
	if err != nil || !review.IsArtifact(generated) {
		t.Fatalf("missing review: %v", err)
	}
}

// checkFailedTrials verifies that missing usage and provider errors both leave null scores.
func checkFailedTrials(t *testing.T, dir, exe, ref, history, judgeURL string) {
	t.Helper()
	for _, model := range []string{"missing", "fail"} {
		args := []string{
			"-judge", "grader", "-judge-url", judgeURL,
			"-efforts", "default", "-rounds", "1",
			"-crumb", exe, "-out", dir, "-models", model, ref,
		}
		if err := evaluate(t.Context(), args, io.Discard); err == nil {
			t.Fatalf("%s scored as success", model)
		}
	}
	data, err := os.ReadFile(history)
	if err != nil || bytes.Count(data, []byte(`"score":null`)) != 2 || bytes.Count(data, []byte("\n")) != 18 {
		t.Fatalf("failure history: %v", err)
	}
}

// checkTrialCharts verifies that each available metric is grouped by model and effort.
func checkTrialCharts(t *testing.T, history string) {
	t.Helper()
	for _, metric := range chartMetrics {
		var text strings.Builder
		if err := renderHistory(history, metric, &text); err != nil {
			t.Fatal(err)
		}
		chart := text.String()
		if strings.Count(chart, "xychart-beta") < 4 || strings.Contains(chart, "fail /") {
			t.Errorf("unexpected series for %s: %s", metric, chart)
		}
		for _, marker := range []string{"a / low", "b / default", "line ["} {
			if !strings.Contains(chart, marker) {
				t.Errorf("%s chart missing %q", metric, marker)
			}
		}
	}
}

// checkTrialCost verifies token totals and the bill after cache discounts.
func checkTrialCost(t *testing.T, p point) {
	t.Helper()
	if p.Tokens == nil || *p.Tokens != 250 || p.Usage.Turns != 2 {
		t.Fatalf("wrong usage: %+v", p.Usage)
	}
	if p.USD == nil || math.Abs(*p.USD-.0005) > 1e-9 {
		t.Fatalf("expected to spend the USD target, got %s", p)
	}
}

// checkCallTrace verifies both requests were logged without exposing source or credentials.
func checkCallTrace(t *testing.T, path string) {
	t.Helper()
	trace, err := os.ReadFile(path)
	if err != nil || bytes.Count(trace, []byte("\n")) != 2 {
		t.Fatalf("expected two call records: %v", err)
	}
	if bytes.Contains(trace, []byte("synthetic-eval")) || bytes.Contains(trace, []byte("useDeferred")) {
		t.Error("per-call log leaked source or key")
	}
}
