package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
)

// TestSecretStringRedaction checks that formatting, serialization and logging conceal
// credentials.
func TestSecretStringRedaction(t *testing.T) {
	const raw = "synthetic-credential"
	key := newSecretString(raw)
	for _, format := range []string{"%s", "%q", "%v", "%+v", "%#v", "%x", "%X", "%d"} {
		for _, value := range []any{key, &key} {
			if fmt.Sprintf(format, value) != "[REDACTED]" {
				t.Errorf("failed to redact key with %s", format)
			}
		}
	}

	client := &modelClient{apiKey: key}
	settings := provider.Settings{APIKey: key}
	// Check redaction even when a secret is nested in an unexported field.
	for _, value := range []any{client, *client, settings, struct {
		key SecretString // Synthetic credential used to detect leaks.
	}{key}} {
		for _, format := range []string{"%v", "%+v", "%#v"} {
			if strings.Contains(fmt.Sprintf(format, value), raw) {
				t.Errorf("key leaked in %T with %s", value, format)
			}
		}
	}
}

// TestSecretSerialization checks that structured output conceals nested secrets.
func TestSecretSerialization(t *testing.T) {
	const raw = "synthetic-credential"
	key := newSecretString(raw)
	client := &modelClient{apiKey: key}
	settings := provider.Settings{APIKey: key}
	encoded, err := json.Marshal(settings)
	if err != nil || bytes.Contains(encoded, []byte(raw)) || !bytes.Contains(encoded, []byte(`"APIKey":"[REDACTED]"`)) {
		t.Fatal("JSON must redact credentials")
	}
	var output bytes.Buffer
	for _, handler := range []slog.Handler{slog.NewJSONHandler(&output, nil), slog.NewTextHandler(&output, nil)} {
		output.Reset()
		slog.New(handler).Info("test", "key", key, "settings", settings, "client", client)
		if strings.Contains(output.String(), raw) || !strings.Contains(output.String(), "[REDACTED]") {
			t.Errorf("failed to redact structured log with %T", handler)
		}
	}
}

// TestEmptySecretOmitsAuthorization checks that an unset key leaves the authorization header
// absent.
func TestEmptySecretOmitsAuthorization(t *testing.T) {
	for _, key := range []SecretString{{}, newSecretString("")} {
		client := modelClient{apiKey: key}
		header := make(http.Header)
		client.authorize(header)
		if header.Values("Authorization") != nil {
			t.Fatal("empty API key must not produce an Authorization header")
		}
	}
}

// TestTraceSecretRedaction checks normalized credentials in JSON property names and string values.
func TestTraceSecretRedaction(t *testing.T) {
	client := modelClient{apiKey: newSecretString("  Bearer synthetic-key  ")}
	token := client.bearerToken()
	if token.Reveal() != "synthetic-key" || fmt.Sprint(token) != "[REDACTED]" {
		t.Fatal("normalizing a bearer token must preserve redaction")
	}
	const body = `{"metadata":{"echo-synthetic-key":"ignored","safe":["synthetic\u002dkey","unchanged"]}}`
	got := safeContent([]byte(body), token)
	if string(got) != `{"metadata":{"safe":["[REDACTED]","unchanged"]}}` {
		t.Fatal("trace must drop sensitive fields and mask echoed values")
	}
}
