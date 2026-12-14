package main

import (
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/dense-analysis/crumb/internal/credentials"
	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/secret"
)

// runCredentials stores or deletes a judge key without requiring a grading model.
func runCredentials(args []string, prompt credentials.Prompt, output io.Writer) error {
	return credentials.Judge.Run(args, credentialEndpoint, prompt, output)
}

// credentialEndpoint resolves the judge URL using the same defaults as grading.
func credentialEndpoint(flags *flag.FlagSet) (*url.URL, error) {
	settings, err := provider.ReadEvaluationSettings()
	if err != nil {
		return nil, err
	}
	base := judgeBaseURL(settings.WithEnvironment())
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "judge-url" {
			base = f.Value.String()
		}
	})
	return judgeEndpoint(base)
}

// judgeEndpoint validates the destination before accessing credentials or sending a patch.
func judgeEndpoint(base string) (*url.URL, error) {
	if strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("-judge-url cannot be empty")
	}
	u, err := provider.ChatEndpoint(base)
	if err != nil || u.RawQuery != "" || u.ForceQuery {
		return nil, fmt.Errorf("judge URL must use HTTP(S) without credentials, query or fragment")
	}
	return u, nil
}

// judgeKey prefers a dedicated judge key and confines generator fallback to the same deployment.
func judgeKey(endpoint *url.URL, settings provider.EvaluationSettings) (secret.SecretString, error) {
	if strings.TrimSpace(settings.JudgeAPIKey.Reveal()) != "" {
		return settings.JudgeAPIKey, nil
	}
	key, lookupErr := credentials.Judge.Lookup(endpoint)
	if key.Reveal() != "" {
		return key, nil
	}
	generator, err := provider.ChatEndpoint(generatorBaseURL(settings))
	if err != nil || provider.CredentialAccount(generator) != provider.CredentialAccount(endpoint) {
		if lookupErr != nil {
			return secret.SecretString{}, lookupErr
		}
		return secret.SecretString{}, fmt.Errorf("the judge URL differs from the CRUMB API endpoint. " +
			"Run crumb-eval credentials set for the judge or set CRUMB_JUDGE_API_KEY. " +
			"Take care not to send CRUMB_API_KEY to another server")
	}
	if strings.TrimSpace(settings.APIKey.Reveal()) != "" {
		return settings.APIKey, nil
	}
	// A shared endpoint may allow anonymous access even when no keyring is available.
	key, _ = credentials.Generator.Lookup(generator)
	return key, nil
}
