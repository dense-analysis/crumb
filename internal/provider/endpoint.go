// Package provider shares API endpoint resolution between the generator and evaluator.
package provider

import (
	"fmt"
	"net/url"
	"strings"
)

// DefaultBaseURL is the provider used when no API base is configured.
const DefaultBaseURL = "https://api.openai.com/v1"

// ChatEndpoint validates the base URL and returns the corresponding chat endpoint.
func ChatEndpoint(base string) (*url.URL, error) {
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("API base URL must be an absolute HTTP(S) URL without credentials or a fragment")
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/responses")
	if !strings.HasSuffix(u.Path, "/chat/completions") {
		u = u.JoinPath("chat/completions")
	}
	return u, nil
}

// CredentialAccount identifies the provider and deployment that can share a credential.
func CredentialAccount(endpoint *url.URL) string {
	// The normalized Chat Completions URL scopes a key to a provider and
	// deployment. Query parameters never become part of the keyring label.
	scope := *endpoint
	scope.Host = strings.ToLower(scope.Host)
	scope.RawQuery, scope.ForceQuery = "", false
	return scope.String()
}
