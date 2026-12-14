package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/usage"
)

// TestJudgeTemperature verifies that both grading prompts use the judge model's sampling settings.
func TestJudgeTemperature(t *testing.T) {
	for _, model := range []string{"gpt-6.2-sol", "openai/gpt-6.2-astra", "local-grader"} {
		t.Run(model, func(t *testing.T) {
			t.Setenv("CRUMB_JUDGE_API_KEY", "synthetic-judge")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveSamplingJudge(t, w, r, model)
			}))
			defer server.Close()
			j, err := newJudge(model, server.URL+"/v1", provider.EvaluationSettings{}.WithEnvironment())
			if err != nil {
				t.Fatal(err)
			}
			var totals usage.Totals
			ref := reference{question: "What changed?", want: "Retries failures."}
			_, recall, err := j.grade(t.Context(), ref, []string{ref.want}, &totals)
			if err != nil || recall != 1 || totals.Turns != 2 {
				t.Fatalf("expected two successful grading calls, got %d: %v", totals.Turns, err)
			}
		})
	}
}

// serveSamplingJudge reproduces a judge that rejects any explicit temperature on GPT-6.
func serveSamplingJudge(t *testing.T, w http.ResponseWriter, r *http.Request, model string) {
	t.Helper()
	checkJudgeEndpoint(t, r)
	// Preserve the distinction between an omitted temperature and an explicit zero or null.
	var body struct {
		Model       string              // Selected judge model.
		Temperature json.RawMessage     // Sampling control, absent for GPT-6.
		Messages    []map[string]string // Rubric and evidence.
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != model || len(body.Messages) != 2 {
		t.Error("invalid grading request")
		return
	}
	if model == "local-grader" {
		if string(body.Temperature) != "0" {
			t.Error("expected zero temperature for the local judge")
		}
	} else if body.Temperature != nil {
		http.Error(w, `{"error":{"param":"temperature","code":"unsupported_parameter"}}`, http.StatusBadRequest)
		return
	}
	switch body.Messages[0]["content"] {
	case precisionPrompt:
		serveVerdict(w, useful)
	case recallPrompt:
		serveVerdict(w, `{"classifications":[{"statement":"Retries failures.","reason":"matches","attributed":1}]}`)
	default:
		t.Error("unexpected judge prompt")
	}
}

// TestJudgeBadRequest limits provider diagnostics to fixed messages about recognized causes.
func TestJudgeBadRequest(t *testing.T) {
	for body, hint := range map[string]string{
		`{"error":{"param":"temperature","message":"private"}}`: "temperature",
		`{"error":{"code":"context_length_exceeded"}}`:          "context window",
		`{"error":{"code":"model_not_found"}}`:                  "model unavailable",
		`{"error":{"param":"model"}}`:                           "judge model",
		`{"error":{"code":"private","param":"private"}}`:        "Chat Completions",
		"private": "Chat Completions",
	} {
		err := judgeHTTPError(http.StatusBadRequest, strings.NewReader(body))
		if !strings.Contains(err.Error(), hint) || strings.Contains(err.Error(), "private") {
			t.Errorf("expected safe hint %q, got %v", hint, err)
		}
	}
}
