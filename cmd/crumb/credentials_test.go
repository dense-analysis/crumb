package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/review"

	"github.com/zalando/go-keyring"
)

// TestCredentialPrecedenceAndKeyringCommands checks key selection and the effects of storing and
// deleting a key.
func TestCredentialPrecedenceAndKeyringCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	var values provider.Settings
	keyring.MockInit()
	t.Setenv("CRUMB_API_KEY", "ci-key")
	t.Setenv("OPENAI_API_KEY", "openai-env-key")
	t.Setenv("CRUMB_BASE_URL", "https://model.example/v1")
	var output bytes.Buffer
	const stored = "keyring-test-secret"
	readKey := func() (SecretString, error) { return newSecretString(stored), nil }
	if err := runCredentials([]string{"set"}, readKey, &output); err != nil {
		t.Fatal(err)
	}
	endpoint, err := provider.ChatEndpoint("https://model.example/v1/chat/completions?api-version=1")
	if err != nil {
		t.Fatal(err)
	}
	assertKey := func(expected string) {
		t.Helper()
		value, _, err := loadAPIKey(values, endpoint, "auto")
		if err != nil || value.Reveal() != expected {
			t.Fatalf("credential did not match expected source: %v", err)
		}
	}
	assertKey("ci-key")
	t.Setenv("CRUMB_API_KEY", "")
	assertKey(stored)

	checkKeyIsolation(t, values)
	for range 2 {
		if err := runCredentials([]string{"delete"}, nil, &output); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := loadAPIKey(values, endpoint, "auto"); err == nil || !strings.Contains(err.Error(), "CRUMB_API_KEY") {
		t.Fatalf("expected actionable missing-key error, got %v", err)
	}
	if strings.Contains(output.String(), stored) {
		t.Fatal("credential shown in command output")
	}
}

// TestCredentialErrorsOmitSensitiveValues checks that credential diagnostics omit keys and
// sensitive arguments.
func TestCredentialErrorsOmitSensitiveValues(t *testing.T) {
	t.Chdir(t.TempDir())
	var values provider.Settings
	const sensitive = "secret-in-backend-error"
	keyring.MockInitWithError(errors.New(sensitive))
	t.Setenv("CRUMB_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CRUMB_BASE_URL", "")
	t.Setenv("OPENAI_BASE_URL", "")
	endpoint, err := provider.ChatEndpoint("")
	if err != nil {
		t.Fatal(err)
	}
	_, _, unavailable := loadAPIKey(values, endpoint, "auto")
	if unavailable == nil ||
		!strings.Contains(unavailable.Error(), "could not read the OS keyring") ||
		strings.Contains(unavailable.Error(), sensitive) {
		t.Fatal("expected a sanitized keyring access error")
	}
	var output bytes.Buffer
	for _, args := range [][]string{{"set"}, {"delete"}, {"set", sensitive}, {"set", "-" + sensitive}} {
		err := runCredentials(args, func() (SecretString, error) { return newSecretString(sensitive), nil }, &output)
		if err == nil || strings.Contains(err.Error(), sensitive) || strings.Contains(output.String(), sensitive) {
			t.Fatal("expected a sanitized command error")
		}
	}
}

// TestMissingCredentialOnAuthenticatedEndpoint checks the diagnostic when a provider requires a
// missing key.
func TestMissingCredentialOnAuthenticatedEndpoint(t *testing.T) {
	keyring.MockInit()
	t.Setenv("CRUMB_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-provider-response", http.StatusUnauthorized)
	}))
	defer server.Close()

	files, err := review.ParseDiff(dashboardPatch)
	if err != nil {
		t.Fatal(err)
	}
	client := testClient(t, server.URL, "test")
	client.apiKey, client.keySource, client.missingKey = loadAPIKey(provider.Settings{}, client.endpoint, "auto")
	_, err = summarize(context.Background(), client, files)
	var missing *credentialError
	if !errors.As(err, &missing) || strings.Contains(err.Error(), "private-provider-response") {
		t.Fatalf("expected an actionable and sanitized authentication error: %v", err)
	}
}

// TestExplicitKeySourceDoesNotFallBack verifies that an unavailable explicit key source stops
// lookup.
func TestExplicitKeySourceDoesNotFallBack(t *testing.T) {
	isolateDotenv(t)
	keyring.MockInit()
	endpoint, err := provider.ChatEndpoint("")
	if err != nil {
		t.Fatal(err)
	}
	if err := keyring.Set("CRUMB", provider.CredentialAccount(endpoint), "stored"); err != nil {
		t.Fatal(err)
	}
	values := provider.Settings{APIKey: newSecretString("local")}
	t.Setenv("CRUMB_API_KEY", "exported")
	// Verify lookup precedence with several available credentials.
	for _, tc := range []struct {
		source provider.KeySource // Requested credential source.
		key    string             // Expected synthetic key value.
		origin string             // Expected source of the selected key.
	}{
		{"auto", "exported", "CRUMB_API_KEY from the process environment"},
		{"env", "exported", "CRUMB_API_KEY from the process environment"},
		{"file", "local", "CRUMB_API_KEY from .env"},
		{"keyring", "stored", "the OS keyring"},
	} {
		key, origin, problem := loadAPIKey(values, endpoint, tc.source)
		if problem != nil || key.Reveal() != tc.key || origin.Label() != tc.origin {
			t.Errorf("incorrect key or origin for %s", tc.source)
		}
	}
	if key, _, problem := loadAPIKey(provider.Settings{}, endpoint, "file"); problem == nil || key.Reveal() != "" {
		t.Fatal("missing file key must not use an exported or stored key")
	}
}

// TestRejectedCredentialsStopReview checks that a rejected key stops generation across
// transports.
func TestRejectedCredentialsStopReview(t *testing.T) {
	isolateDotenv(t)
	t.Setenv("CRUMB_API_KEY", " \tBeArEr  test-secret \r\n")
	// Check authorization across model transports.
	for _, tc := range []struct {
		name   string // Transport scenario.
		path   string // Provider endpoint path.
		socket bool   // Whether the request uses a WebSocket.
	}{
		{"chat", "/v1/chat/completions", false},
		{"responses", "/v1/responses", false},
		{"upgrade", "/v1/responses", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := rejectCredentials(t, &calls)
			client := testClient(t, server.URL+tc.path+"?key=private-url", "gpt-6.1-sol")
			client.useWebSocket = tc.socket
			client.apiKey, client.keySource, client.missingKey = loadAPIKey(provider.Settings{}, client.endpoint, "auto")
			logPath := filepath.Join(t.TempDir(), "calls.jsonl")
			log, err := openCallLog(logPath, false)
			if err != nil {
				t.Fatal(err)
			}
			client.log = log
			files, err := review.ParseDiff(dashboardPatch)
			if err != nil {
				t.Fatal(err)
			}
			notice, err := summarize(t.Context(), client, files)
			if closeErr := client.log.close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			checkAuthLog(t, logPath)
			if _, ok := errors.AsType[*credentialError](err); !ok || notice != "" || !client.usage.Failed || calls.Load() != 1 {
				t.Fatal("expected one failed authentication attempt and a fatal credential error")
			}
			checkRejection(t, err, tc.socket)
		})
	}
}

// TestAuthenticationFailureOverridesPartialDraft verifies that a rejected key cannot be hidden by
// a usable draft.
func TestAuthenticationFailureOverridesPartialDraft(t *testing.T) {
	agent := newCoverageAgent(testResponsesPart())
	agent.proposal(`{"parts":[{"id":1,"blocks":[{"end":1,"replacement":"update()"}]}]}`)
	client := modelClient{keySource: provider.File}
	rejected := client.unauthorizedResponse(strings.NewReader(`{"error":{"code":"private-code"}}`))
	if _, err := agent.finish(t.Context(), rejected); err != rejected ||
		!strings.Contains(err.Error(), "CRUMB_API_KEY from .env") || strings.Contains(err.Error(), "private-code") {
		t.Fatal("partial results masked an authentication failure or leaked an unknown code")
	}
}

// checkKeyIsolation verifies that credentials for one endpoint cannot be used at another.
func checkKeyIsolation(t *testing.T, values provider.Settings) {
	t.Helper()
	other, err := provider.ChatEndpoint("https://model.example/other")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadAPIKey(values, other, "auto"); err == nil {
		t.Fatal("credential leaked across endpoints")
	}
}

// checkAuthLog checks that the key source is recorded without sensitive values.
func checkAuthLog(t *testing.T, logPath string) {
	t.Helper()
	logged, readErr := os.ReadFile(logPath)
	if readErr != nil || !bytes.Contains(logged, []byte(`"key_source":"CRUMB_API_KEY from the process environment"`)) ||
		bytes.Contains(logged, []byte("test-secret")) || bytes.Contains(logged, []byte("private-")) {
		t.Fatal("authentication log omitted the key source or exposed a sensitive value")
	}
}

// checkRejection verifies that diagnostics identify the failed transport without disclosing secrets.
func checkRejection(t *testing.T, err error, socket bool) {
	t.Helper()
	if strings.Contains(err.Error(), "WebSocket handshake") != socket {
		t.Fatal("authentication error did not identify the correct phase")
	}
	for _, want := range []string{"401", "CRUMB_API_KEY from the process environment", "rejected the API key", "-key-source file"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing diagnostic %q", want)
		}
	}
	if strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), "private-") {
		t.Fatal("credential, URL or provider response leaked")
	}
}

// rejectCredentials counts authentication attempts and simulates a provider rejecting the key.
func rejectCredentials(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("expected exactly one Bearer prefix and a trimmed token")
		}
		http.Error(w, `{"error":{"code":"invalid_api_key","message":"test-secret private-message"}}`, http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	return server
}
