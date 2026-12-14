package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// settingsFile isolates a synthetic file from the caller's working directory.
func settingsFile(t *testing.T, text string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestGeneratorFields checks alias order, blank overrides and isolation from judge settings.
func TestGeneratorFields(t *testing.T) {
	settingsFile(t, `CRUMB_MODEL=primary
OPENAI_MODEL=fallback
CRUMB_BASE_URL=https://old.example/v1
OPENAI_BASE_URL=https://fallback.example/v1
CRUMB_BASE_URL=" "
CRUMB_JUDGE_API_KEY="unterminated
`)
	file, err := ReadGeneratorSettings()
	if err != nil {
		t.Fatal(err)
	}
	if file.Model != "primary" || file.BaseURL != "https://fallback.example/v1" {
		t.Fatal("the last assignment for each name should determine the file defaults")
	}
	if _, err := ReadEvaluationSettings(); err == nil || !strings.Contains(err.Error(), "line 6") {
		t.Fatal("only the evaluator should validate the judge credential")
	}
}

// TestEvaluationFields checks that process aliases override file defaults without changing the file values.
func TestEvaluationFields(t *testing.T) {
	settingsFile(t, `CRUMB_MODEL='unterminated
CRUMB_EVAL_EFFORTS=low,high
CRUMB_REASONING_EFFORT=low
CRUMB_JUDGE_MODEL=judge
CRUMB_JUDGE_API_KEY=file-judge
CRUMB_API_KEY=file-generator
`)
	file, err := ReadEvaluationSettings()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRUMB_EVAL_EFFORTS", " ")
	t.Setenv("CRUMB_REASONING_EFFORT", "medium")
	t.Setenv("CRUMB_JUDGE_API_KEY", "process-judge")
	t.Setenv("CRUMB_API_KEY", " ")
	settings := file.WithEnvironment()
	if settings.Efforts != "medium" || file.Efforts != "low,high" {
		t.Fatal("process reasoning effort should override the file's evaluation efforts")
	}
	if settings.APIKey.Reveal() != "file-generator" || settings.JudgeAPIKey.Reveal() != "process-judge" {
		t.Fatal("credentials should resolve independently")
	}
	if file.JudgeAPIKey.Reveal() != "file-judge" {
		t.Fatal("resolving overrides changed the file credential")
	}
}

// TestSettingsRedaction verifies that both credentials stay private while ordinary options remain readable.
func TestSettingsRedaction(t *testing.T) {
	settingsFile(t, "CRUMB_JUDGE_MODEL=local-grader\nCRUMB_API_KEY=generator-secret\nCRUMB_JUDGE_API_KEY=judge-secret\n")
	settings, err := ReadEvaluationSettings()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{fmt.Sprintf("%+v", settings), fmt.Sprintf("%#v", settings), string(encoded)} {
		if strings.Contains(text, "generator-secret") || strings.Contains(text, "judge-secret") || strings.Count(text, "[REDACTED]") != 2 {
			t.Fatal("expected redaction of both API keys")
		}
		if !strings.Contains(text, "local-grader") {
			t.Fatal("the non-sensitive judge model should be readable")
		}
	}
}
