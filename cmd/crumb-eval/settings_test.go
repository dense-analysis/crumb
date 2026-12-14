package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
)

// isolateSettings gives each test an empty working directory and independent provider settings.
func isolateSettings(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, key := range []string{
		"CRUMB_BASE_URL", "OPENAI_BASE_URL", "CRUMB_JUDGE_BASE_URL",
		"CRUMB_JUDGE_MODEL", "CRUMB_API_KEY", "CRUMB_JUDGE_API_KEY",
		"CRUMB_EVAL_EFFORTS", "CRUMB_REASONING_EFFORT", "CRUMB_EVAL_ROUNDS",
	} {
		t.Setenv(key, "")
	}
}

// TestLocalSettings verifies precedence and prevents file assignments from leaking into the process or child.
func TestLocalSettings(t *testing.T) {
	isolateSettings(t)
	writeSettings(t, `CRUMB_BASE_URL=https://file.example/v1
CRUMB_API_KEY='generator#key'
export CRUMB_JUDGE_MODEL="file judge" # default
CRUMB_JUDGE_API_KEY=private-judge
CRUMB_EVAL_EFFORTS=low
CRUMB_EVAL_ROUNDS=2
UNRELATED=private-unrelated
`)
	t.Setenv("OPENAI_BASE_URL", "https://process.example/v1")
	t.Setenv("CRUMB_JUDGE_MODEL", "process-judge")
	t.Setenv("CRUMB_EVAL_ROUNDS", "3")
	var o evaluation
	if err := o.parse([]string{"-models", "test", "-rounds", "4"}); err != nil {
		t.Fatal(err)
	}
	if o.judge != "process-judge" || o.judgeURL != "https://process.example/v1" {
		t.Fatal("the process did not override file settings")
	}
	if o.efforts != "low" || o.rounds != 4 {
		t.Fatal("wrong file or flag precedence")
	}
	if os.Getenv("CRUMB_API_KEY") != "" || os.Getenv("CRUMB_JUDGE_API_KEY") != "" {
		t.Fatal("a file credential was exported")
	}
	child := o.generatorEnvironment([]string{"CRUMB_JUDGE_API_KEY=private-process", "KEEP=yes"})
	expected := []string{"KEEP=yes", "CRUMB_BASE_URL=https://process.example/v1", "CRUMB_API_KEY=generator#key"}
	if !slices.Equal(child, expected) {
		t.Fatal("wrong settings passed to generator")
	}
}

// TestLocalJudgeScope prevents a local judge override from receiving the generator's key.
func TestLocalJudgeScope(t *testing.T) {
	isolateSettings(t)
	writeSettings(t, `CRUMB_BASE_URL=https://generator.example/v1
CRUMB_API_KEY=synthetic-generator
CRUMB_JUDGE_BASE_URL=https://judge.example/v1
CRUMB_JUDGE_MODEL=grader
`)
	var o evaluation
	if err := o.parse([]string{"-models", "test"}); err != nil {
		t.Fatal(err)
	}
	_, err := newJudge(o.judge, o.judgeURL, o.settings)
	if err == nil || !strings.Contains(err.Error(), "CRUMB_JUDGE_API_KEY") {
		t.Fatal("missing warning for a different judge without a dedicated key")
	}
}

// TestInvalidLocalSettings keeps file contents out of errors and chart rendering independent of grading.
func TestInvalidLocalSettings(t *testing.T) {
	isolateSettings(t)
	writeSettings(t, "CRUMB_JUDGE_API_KEY='private-value\n")
	var o evaluation
	err := o.parse([]string{"-candidate", "saved", "-judge", "grader"})
	if err == nil || !strings.Contains(err.Error(), "line 1") || strings.Contains(err.Error(), "private-value") {
		t.Fatal("expected only the line number for an invalid assignment")
	}
	if err := o.parse([]string{"-mermaid", "score"}); err != nil {
		t.Fatal(err)
	}
}

// writeSettings writes synthetic provider settings in the test's isolated working directory.
func writeSettings(t *testing.T, data string) {
	t.Helper()
	if err := os.WriteFile(".env", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestEvaluationDefaults checks the standard provider, generator settings and explicit judge overrides.
func TestEvaluationDefaults(t *testing.T) {
	isolateSettings(t)
	t.Setenv("CRUMB_JUDGE_MODEL", "grader")
	check := func(base, efforts string, rounds int) {
		t.Helper()
		var o evaluation
		if err := o.parse([]string{"-models", "test"}); err != nil {
			t.Fatal(err)
		}
		if o.judge != "grader" || o.judgeURL != base {
			t.Errorf("unexpected judge %q at %q", o.judge, o.judgeURL)
		}
		if o.efforts != efforts || o.rounds != rounds {
			t.Errorf("unexpected matrix %q over %d rounds", o.efforts, o.rounds)
		}
	}
	check("https://api.openai.com/v1", "default", 1)
	t.Setenv("OPENAI_BASE_URL", "https://fallback.example/v1")
	t.Setenv("CRUMB_REASONING_EFFORT", "low")
	check("https://fallback.example/v1", "low", 1)
	t.Setenv("CRUMB_BASE_URL", "https://generator.example/v1")
	t.Setenv("CRUMB_EVAL_EFFORTS", "default,medium")
	t.Setenv("CRUMB_EVAL_ROUNDS", " 3 ")
	check("https://generator.example/v1", "default,medium", 3)
	t.Setenv("CRUMB_JUDGE_BASE_URL", "https://judge.example/v1")
	check("https://judge.example/v1", "default,medium", 3)
}

// TestEvaluationFlags checks that explicit flags win even when a process setting is invalid.
func TestEvaluationFlags(t *testing.T) {
	isolateSettings(t)
	t.Setenv("CRUMB_JUDGE_MODEL", "environment")
	t.Setenv("CRUMB_JUDGE_BASE_URL", "https://ignored.example/v1")
	t.Setenv("CRUMB_EVAL_EFFORTS", "low,high")
	t.Setenv("CRUMB_EVAL_ROUNDS", "invalid")
	var o evaluation
	err := o.parse([]string{
		"-models", "test",
		"-judge", "grader",
		"-judge-url", "https://judge.example/v1",
		"-efforts", "default",
		"-rounds", "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if o.judge != "grader" || o.judgeURL != "https://judge.example/v1" {
		t.Error("environment overrode the explicit judge")
	}
	if o.efforts != "default" || o.rounds != 1 {
		t.Error("environment overrode the explicit matrix")
	}
}

// TestInvalidRounds rejects bad environment counts before generating a candidate.
func TestInvalidRounds(t *testing.T) {
	isolateSettings(t)
	for _, raw := range []string{"-1", "0", "invalid", "1.5", "999999999999999999999999"} {
		t.Setenv("CRUMB_EVAL_ROUNDS", raw)
		var o evaluation
		err := o.parse([]string{"-models", "test", "-judge", "grader"})
		if err == nil || !strings.Contains(err.Error(), "CRUMB_EVAL_ROUNDS") {
			t.Errorf("expected a round count error for %q, got %v", raw, err)
		}
	}
}

// TestJudgeCredentialScope allows equivalent API paths and requires opt-in for any other deployment.
func TestJudgeCredentialScope(t *testing.T) {
	t.Setenv("CRUMB_BASE_URL", "https://Generator.example/v1/responses/")
	t.Setenv("CRUMB_API_KEY", "synthetic-generator")
	t.Setenv("CRUMB_JUDGE_API_KEY", " ")
	for _, base := range []string{
		"https://generator.example/v1",
		"https://generator.example/v1/chat/completions/",
		"https://generator.example/v1/responses",
	} {
		judge, err := newJudge("grader", base, provider.EvaluationSettings{}.WithEnvironment())
		if err != nil {
			t.Fatal(err)
		}
		if judge.endpoint != "https://generator.example/v1/chat/completions" || judge.key.Reveal() != "synthetic-generator" {
			t.Error("equivalent endpoints did not share the generator credential")
		}
	}
	for _, base := range []string{
		"http://generator.example/v1",
		"https://other.example/v1",
		"https://generator.example:8443/v1",
		"https://generator.example/other",
	} {
		checkMissingJudgeKey(t, base)
	}
	t.Setenv("CRUMB_API_KEY", "")
	checkMissingJudgeKey(t, "https://other.example/v1")
}

// TestDedicatedJudgeKey keeps an explicit judge key in effect even when both models share a server.
func TestDedicatedJudgeKey(t *testing.T) {
	t.Setenv("CRUMB_BASE_URL", "https://generator.example/v1")
	t.Setenv("CRUMB_API_KEY", "synthetic-generator")
	t.Setenv("CRUMB_JUDGE_API_KEY", "synthetic-judge")
	for _, base := range []string{"https://generator.example/v1", "https://other.example/v1"} {
		judge, err := newJudge("grader", base, provider.EvaluationSettings{}.WithEnvironment())
		if err != nil {
			t.Fatal(err)
		}
		if judge.key.Reveal() != "synthetic-judge" {
			t.Error("dedicated judge credential was ignored")
		}
	}
}

// checkMissingJudgeKey verifies that a distinct endpoint fails with a safe, actionable diagnostic.
func checkMissingJudgeKey(t *testing.T, base string) {
	t.Helper()
	judge, err := newJudge("grader", base, provider.EvaluationSettings{}.WithEnvironment())
	if err == nil || judge != nil {
		t.Fatal("accepted a separate judge without its own key")
	}
	msg := err.Error()
	if !strings.Contains(msg, "CRUMB_JUDGE_API_KEY") || !strings.Contains(msg, "another server") {
		t.Fatalf("missing credential warning: %v", err)
	}
	if strings.Contains(msg, "synthetic-generator") {
		t.Fatal("credential leaked in diagnostic")
	}
}
