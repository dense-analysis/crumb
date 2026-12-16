package main

import (
	"context"
	"flag"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"

	"github.com/zalando/go-keyring"
)

// isolateDotenv isolates local configuration tests in a temporary working directory.
func isolateDotenv(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, key := range []string{
		"CRUMB_MODEL", "OPENAI_MODEL", "CRUMB_REASONING_EFFORT",
		"CRUMB_BASE_URL", "OPENAI_BASE_URL",
		"CRUMB_API_KEY", "OPENAI_API_KEY",
	} {
		t.Setenv(key, "")
	}
}

// TestDotenvOptionPrecedence verifies the precedence of flags, environment values and local
// settings.
func TestDotenvOptionPrecedence(t *testing.T) {
	values := localProviderSettings(t)
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.String("model", "", "")
	flags.String("reasoning-effort", "", "")
	options := func() provider.GeneratorSettings { return generatorOptions(flags, values) }
	defaults := options()
	if defaults.Model != "local model" || defaults.ReasoningEffort != "low" || defaults.BaseURL != "https://models.example/v1" {
		t.Fatal("wrong file defaults")
	}
	t.Setenv("OPENAI_MODEL", "from-process")
	if options().Model != "from-process" {
		t.Fatal("even the process fallback must take precedence over file values")
	}
	t.Setenv("CRUMB_MODEL", "primary")
	if options().Model != "primary" {
		t.Fatal("wrong process variable precedence")
	}
	if err := flags.Parse([]string{"-model", "explicit", "-reasoning-effort="}); err != nil {
		t.Fatal(err)
	}
	if options().Model != "explicit" || options().ReasoningEffort != "" {
		t.Fatal("explicit values, including empty flags, must override defaults")
	}
}

// TestDotenvCredentialPrecedence checks which credential is selected when multiple sources are
// available.
func TestDotenvCredentialPrecedence(t *testing.T) {
	isolateDotenv(t)
	keyring.MockInit()
	if err := os.WriteFile(".env", []byte("CRUMB_BASE_URL=https://models.example/v1\nCRUMB_API_KEY=file-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runCredentials([]string{"set"}, func() (SecretString, error) { return newSecretString("stored-key"), nil }, io.Discard); err != nil {
		t.Fatal(err)
	}
	endpoint, err := provider.ChatEndpoint("https://models.example/v1")
	if err != nil {
		t.Fatal(err)
	}
	values, err := provider.ReadGeneratorSettings()
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		if key, _, err := loadAPIKey(values.Settings, endpoint, "auto"); err != nil || key.Reveal() != want {
			t.Fatal("wrong credential source")
		}
	}
	check("file-key")
	t.Setenv("OPENAI_API_KEY", "unrelated")
	check("file-key")
	t.Setenv("CRUMB_API_KEY", "process-key")
	check("process-key")
	t.Setenv("CRUMB_API_KEY", " ")
	check("file-key")
	values = provider.GeneratorSettings{}
	check("stored-key")
	if err := runCredentials([]string{"delete"}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadAPIKey(values.Settings, endpoint, "auto"); err == nil {
		t.Fatal("delete did not use the file's endpoint")
	}
}

// TestOpenAIKeyIsIgnored ensures an unrelated provider key cannot become CRUMB's credential.
func TestOpenAIKeyIsIgnored(t *testing.T) {
	isolateDotenv(t)
	keyring.MockInit()
	t.Setenv("OPENAI_API_KEY", "unrelated-shell-token")
	// An unrelated assignment is ignored even when it is not valid dotenv syntax.
	if err := os.WriteFile(".env", []byte("OPENAI_API_KEY='unterminated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	values, err := provider.ReadGeneratorSettings()
	if err != nil || values != (provider.GeneratorSettings{}) {
		t.Fatalf("parsed an unrelated key: %v", err)
	}
	endpoint, err := provider.ChatEndpoint("")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []provider.KeySource{"env", "file", "auto"} {
		key, origin, problem := loadAPIKey(values.Settings, endpoint, source)
		if problem == nil || key.Reveal() != "" || origin != "" || strings.Contains(problem.Error(), "OPENAI_API_KEY") {
			t.Errorf("unexpected credential result for %s", source)
		}
	}
}

// TestDotenvRejectsSensitiveInputs checks that unsafe settings files are rejected without
// disclosing values.
func TestDotenvRejectsSensitiveInputs(t *testing.T) {
	isolateDotenv(t)
	if err := os.WriteFile(".env", []byte("CRUMB_API_KEY='sensitive-test-value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.ReadGeneratorSettings(); err == nil || !strings.Contains(err.Error(), "line 1") || strings.Contains(err.Error(), "sensitive-test-value") {
		t.Fatal("invalid .env must report the line without revealing its contents")
	}
}

// TestDotenvInputPaths checks that neither diff loading nor model tools expose local settings.
func TestDotenvInputPaths(t *testing.T) {
	isolateDotenv(t)
	for _, name := range []string{".env", "nested/.env", `nested\.env`} {
		if _, patch, err := loadDiff(context.Background(), name, "working", ""); err == nil || patch != nil || !strings.Contains(err.Error(), "refusing") {
			t.Fatal("accepted dotenv as patch input")
		}
		var call toolCall
		call.Type, call.Function.Name = "function", "read_context"
		call.Function.Arguments = `{"part":1,"start":1,"end":1}`
		if got := readContext(context.Background(), "HEAD", []part{{oldPath: name}}, call); got != "Context is unavailable for .env files." {
			t.Fatal("context tool did not block dotenv")
		}
	}
	if isDotenv(".env.example") {
		t.Fatal("blocked public template")
	}
}

// localProviderSettings loads a synthetic provider file and checks that its secrets stay local.
func localProviderSettings(t *testing.T) provider.GeneratorSettings {
	t.Helper()
	isolateDotenv(t)
	if values, err := provider.ReadGeneratorSettings(); err != nil || values != (provider.GeneratorSettings{}) {
		t.Fatal("missing .env should be optional")
	}
	const settings = `# local provider
export CRUMB_MODEL = 'local model' # test
OPENAI_MODEL=fallback
OPENAI_BASE_URL="https://models.example/v1"
CRUMB_REASONING_EFFORT=low # comment
CRUMB_API_KEY='test#key=$HOME'
UNRELATED=ignored
`
	if err := os.WriteFile(".env", []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	values, err := provider.ReadGeneratorSettings()
	if err != nil {
		t.Fatal(err)
	}
	if values.APIKey.Reveal() != "test#key=$HOME" || os.Getenv("CRUMB_API_KEY") != "" {
		t.Fatal("dotenv must keep keys literal and local to CRUMB")
	}
	return values
}
