package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/secret"

	"github.com/zalando/go-keyring"
)

// TestMain keeps all grading tests away from the user's OS keyring.
func TestMain(m *testing.M) {
	keyring.MockInit()
	m.Run()
}

// saveJudgeKey exercises the interactive command with a synthetic prompt.
func saveJudgeKey(t *testing.T, key secret.SecretString, flags ...string) {
	t.Helper()
	var output bytes.Buffer
	prompt := func() (secret.SecretString, error) { return key, nil }
	if err := runCredentials(append([]string{"set"}, flags...), prompt, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), key.BearerToken().Reveal()) {
		t.Fatal("credential shown in command output")
	}
	t.Cleanup(keyring.MockInit)
}

// checkJudgeCredential checks the resolved key without disclosing it on failure.
func checkJudgeCredential(t *testing.T, expected string, flags ...string) {
	t.Helper()
	var o evaluation
	if err := o.parse(append([]string{"-candidate", "saved", "-judge", "grader"}, flags...)); err != nil {
		t.Fatal(err)
	}
	judge, err := newJudge(o.judge, o.judgeURL, o.settings)
	if err != nil {
		t.Fatal(err)
	}
	if judge.key.Reveal() != expected {
		t.Fatal("unexpected judge credential")
	}
	if o.settings.APIKey.Reveal() == "" && len(o.generatorEnvironment(nil)) != 1 {
		t.Fatal("keyring credential forwarded to the generator")
	}
}

// TestJudgeKeyringPrecedence checks both credential chains at a shared endpoint.
func TestJudgeKeyringPrecedence(t *testing.T) {
	isolateSettings(t)
	t.Cleanup(keyring.MockInit)
	t.Setenv("OPENAI_BASE_URL", "https://Generator.example/v1/responses/")
	checkJudgeCredential(t, "")
	if err := keyring.Set("CRUMB", "https://generator.example/v1/chat/completions", " Bearer stored-generator "); err != nil {
		t.Fatal(err)
	}
	checkJudgeCredential(t, "stored-generator")
	writeSettings(t, "CRUMB_API_KEY=file-generator\n")
	checkJudgeCredential(t, "file-generator")
	t.Setenv("CRUMB_API_KEY", "process-generator")
	checkJudgeCredential(t, "process-generator")
	saveJudgeKey(t, secret.New("stored-judge"))
	checkJudgeCredential(t, "stored-judge", "-judge-url", "https://generator.example/v1")
	writeSettings(t, "CRUMB_JUDGE_API_KEY=file-judge\n")
	checkJudgeCredential(t, "file-judge")
	t.Setenv("CRUMB_JUDGE_API_KEY", "process-judge")
	checkJudgeCredential(t, "process-judge")
	for range 2 {
		if err := evaluate(t.Context(), []string{"credentials", "delete"}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CRUMB_JUDGE_API_KEY", "")
	writeSettings(t, "")
	checkJudgeCredential(t, "process-generator")
	t.Setenv("CRUMB_API_KEY", "")
	checkJudgeCredential(t, "stored-generator")
}

// TestJudgeKeyringScope keeps generator credentials and unrelated judge deployments separate.
func TestJudgeKeyringScope(t *testing.T) {
	isolateSettings(t)
	t.Cleanup(keyring.MockInit)
	writeSettings(t, "CRUMB_JUDGE_BASE_URL=https://judge.example/v1\n")
	t.Setenv("CRUMB_BASE_URL", "https://generator.example/v1")
	if err := keyring.Set("CRUMB", "https://judge.example/v1/chat/completions", "synthetic-generator"); err != nil {
		t.Fatal(err)
	}
	checkMissingJudgeKey(t, "https://judge.example/v1")
	saveJudgeKey(t, secret.New("first-judge"))
	checkJudgeCredential(t, "first-judge")
	t.Setenv("CRUMB_JUDGE_BASE_URL", "https://judge.example/other")
	checkMissingJudgeKey(t, "https://judge.example/other")
	saveJudgeKey(t, secret.New("second-judge"))
	checkJudgeCredential(t, "second-judge")
	saveJudgeKey(t, secret.New("replacement"), "-judge-url", "https://Judge.example/v1/responses")
	checkJudgeCredential(t, "replacement", "-judge-url", "https://judge.example/v1/chat/completions/")
	args := []string{"credentials", "delete", "-judge-url", "https://judge.example/v1"}
	if err := evaluate(t.Context(), args, io.Discard); err != nil {
		t.Fatal(err)
	}
	checkMissingJudgeKey(t, "https://judge.example/v1")
	checkJudgeCredential(t, "second-judge")
}

// TestJudgeCredentialsHelp ensures help skips local settings and requires no grading options.
func TestJudgeCredentialsHelp(t *testing.T) {
	isolateSettings(t)
	writeSettings(t, "CRUMB_JUDGE_MODEL='invalid\n")
	for _, args := range [][]string{{"credentials"}, {"credentials", "set", "-h"}, {"credentials", "delete", "--help"}} {
		var output bytes.Buffer
		if err := evaluate(t.Context(), args, &output); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "crumb-eval credentials") || !strings.Contains(output.String(), "-judge-url") {
			t.Fatal("missing judge credential usage")
		}
	}
}

// TestJudgeCredentialErrors rejects unsafe URLs and arguments without revealing secrets or prompting.
func TestJudgeCredentialErrors(t *testing.T) {
	isolateSettings(t)
	prompt := func() (secret.SecretString, error) {
		t.Fatal("prompted for a key before validating the endpoint")
		return secret.SecretString{}, nil
	}
	for _, args := range [][]string{
		{"set", "private"}, {"set", "-private"}, {"set", "-judge-url="},
		{"set", "-judge-url", "https://private@judge.example"},
		{"set", "-judge-url", "https://judge.example/?key=private"},
		{"set", "-judge-url", "https://judge.example/#private"},
		{"set", "-judge-url", "file:///private"},
	} {
		var output bytes.Buffer
		err := runCredentials(args, prompt, &output)
		if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(output.String(), "private") {
			t.Fatal("expected a safe argument error")
		}
	}
}

// TestUnavailableJudgeKeyring preserves shared endpoint access without exposing backend failures.
func TestUnavailableJudgeKeyring(t *testing.T) {
	isolateSettings(t)
	keyring.MockInitWithError(errors.New("private-backend-error"))
	t.Cleanup(keyring.MockInit)
	t.Setenv("CRUMB_BASE_URL", "http://localhost:8000/v1")
	checkJudgeCredential(t, "")
	t.Setenv("CRUMB_API_KEY", "process-generator")
	checkJudgeCredential(t, "process-generator")
	t.Setenv("CRUMB_JUDGE_BASE_URL", "https://judge.example/v1")
	var o evaluation
	if err := o.parse([]string{"-candidate", "saved", "-judge", "grader"}); err != nil {
		t.Fatal(err)
	}
	_, err := newJudge(o.judge, o.judgeURL, o.settings)
	if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "CRUMB_JUDGE_API_KEY") {
		t.Fatal("expected a safe keyring diagnostic for a separate judge")
	}
	t.Setenv("CRUMB_JUDGE_API_KEY", "process-judge")
	checkJudgeCredential(t, "process-judge")
}
