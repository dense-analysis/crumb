// Package secret protects credentials from accidental logging by CRUMB commands.
package secret

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// SecretString redacts its value during formatting and text serialization.
type SecretString struct {
	value *string // Indirection keeps fmt from printing raw text inside unexported fields.
}

// New wraps a value for redacted formatting and serialization.
func New(value string) SecretString {
	return SecretString{value: &value}
}

// Reveal returns the underlying value or an empty string for an unset secret.
func (secret SecretString) Reveal() string {
	if secret.value == nil {
		return ""
	}
	return *secret.value
}

// BearerToken returns the credential without whitespace or a redundant Bearer prefix.
func (secret SecretString) BearerToken() SecretString {
	key := strings.TrimSpace(secret.Reveal())
	if scheme, token, ok := strings.Cut(key, " "); ok && strings.EqualFold(scheme, "Bearer") {
		key = strings.TrimSpace(token)
	}
	if key == secret.Reveal() {
		return secret
	}
	return New(key)
}

// String returns a redaction marker in place of the secret.
func (SecretString) String() string {
	return "[REDACTED]"
}

// LogValue gives structured logging handlers only the redaction marker.
func (secret SecretString) LogValue() slog.Value {
	return slog.StringValue(secret.String())
}

// Redact replaces every literal occurrence of a nonempty secret in text destined for a trace.
func (secret SecretString) Redact(text string) string {
	if value := secret.Reveal(); value != "" {
		return strings.ReplaceAll(text, value, secret.String())
	}
	return text
}

// Format writes the same redaction marker for every formatting verb.
func (secret SecretString) Format(state fmt.State, _ rune) {
	io.WriteString(state, secret.String())
}

// MarshalText returns redacted text for encoders that accept text marshaling.
func (secret SecretString) MarshalText() ([]byte, error) {
	return []byte(secret.String()), nil
}
