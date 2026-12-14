package main

import "github.com/dense-analysis/crumb/internal/secret"

// SecretString protects credentials across settings, requests and traces.
type SecretString = secret.SecretString

// newSecretString wraps a value for redacted formatting and serialization.
func newSecretString(value string) SecretString {
	return secret.New(value)
}
