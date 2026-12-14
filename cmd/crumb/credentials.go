package main

import (
	"flag"
	"io"
	"net/url"

	"github.com/dense-analysis/crumb/internal/credentials"
	"github.com/dense-analysis/crumb/internal/provider"
)

// credentialError marks a credential problem that should stop generation.
type credentialError struct {
	message string // Diagnostic safe to show without revealing credentials.
}

// Error returns the credential diagnostic safe for display.
func (e *credentialError) Error() string {
	return e.message
}

// loadAPIKey resolves a credential and its origin or returns a source-specific error.
func loadAPIKey(values provider.Settings, endpoint *url.URL, source provider.KeySource) (SecretString, provider.KeySource, *credentialError) {
	if key, origin := values.GeneratorKey(source); origin != "" {
		return key, origin, nil
	}
	if source != provider.Auto && source != provider.Keyring {
		return SecretString{}, "", &credentialError{"no CRUMB_API_KEY found for -key-source " + string(source)}
	}
	stored, err := credentials.Generator.Lookup(endpoint)
	if err != nil {
		return SecretString{}, "", &credentialError{err.Error()}
	}
	if stored.Reveal() == "" {
		if source == provider.Keyring {
			return SecretString{}, "", &credentialError{"no key in the OS keyring for this API endpoint. Run crumb credentials set"}
		}
		return SecretString{}, "", &credentialError{"API key unavailable. Run crumb credentials set for this API endpoint or set CRUMB_API_KEY"}
	}
	return stored, provider.Keyring, nil
}

// unauthorized translates a provider rejection into a diagnostic without exposing the key.
func (c *modelClient) unauthorized(code string) *credentialError {
	if c.missingKey != nil {
		return c.missingKey
	}
	message := "model authentication failed (HTTP 401)"
	if label := c.keySource.Label(); label != "" {
		message += " using " + label
	}
	// Provider messages can echo credentials, URLs and source text.
	switch code {
	case "invalid_api_key":
		message += ". The provider rejected the API key. Check the endpoint and replace the key if needed"
	case "invalid_organization", "invalid_project":
		message += ". Check the organization and project associated with this key"
	default:
		message += ". Check the API key, endpoint and project access"
	}
	if c.keySource == provider.Environment {
		message += ". Use -key-source file to select the local .env key"
	}
	return &credentialError{message}
}

// runCredentials stores or deletes an endpoint credential and writes command feedback.
func runCredentials(args []string, prompt credentials.Prompt, output io.Writer) error {
	return credentials.Generator.Run(args, credentialEndpoint, prompt, output)
}

// credentialEndpoint resolves the same provider account as a generation command.
func credentialEndpoint(flags *flag.FlagSet) (*url.URL, error) {
	values, err := provider.ReadGeneratorSettings()
	if err != nil {
		return nil, err
	}
	return provider.ChatEndpoint(generatorOptions(flags, values).BaseURL)
}
