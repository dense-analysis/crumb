package secret

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// TestSecretString checks that callers must explicitly reveal the original credential.
func TestSecretString(t *testing.T) {
	const raw = "synthetic-secret"
	key := New(raw)
	if key.Reveal() != raw || (SecretString{}).Reveal() != "" {
		t.Fatal("incorrect revealed value")
	}
	for _, s := range []SecretString{key, New(""), {}} {
		if got := slog.AnyValue(s).Resolve(); got.Kind() != slog.KindString || got.String() != "[REDACTED]" {
			t.Fatal("structured logging exposed the underlying value")
		}
		if got, err := json.Marshal(s); err != nil || string(got) != "\"[REDACTED]\"" {
			t.Fatal("JSON must contain the redaction marker")
		}
	}
}

// TestPrivateField verifies redaction when fmt bypasses methods on an unexported field.
func TestPrivateField(t *testing.T) {
	const raw = "synthetic-secret"
	nested := struct {
		key SecretString // Synthetic credential in a private client field.
	}{New(raw)}
	for _, format := range []string{"%+v", "%#v", "%s", "%q", "%x"} {
		text := fmt.Sprintf(format, nested)
		if strings.Contains(text, raw) || strings.Contains(text, fmt.Sprintf("%x", raw)) {
			t.Errorf("nested secret exposed with %s", format)
		}
	}
}

// TestRedact checks repeated literal matches and skips unset credentials.
func TestRedact(t *testing.T) {
	const text = "key.a+ key.a+ keyxa"
	if New("key.a+").Redact(text) != "[REDACTED] [REDACTED] keyxa" {
		t.Fatal("redaction must match literal credentials")
	}
	for _, s := range []SecretString{New(""), {}} {
		if s.Redact(text) != text {
			t.Fatal("empty secret altered text")
		}
	}
}
