// Package credentials manages endpoint-specific API keys for CRUMB commands.
package credentials

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/secret"

	"github.com/charmbracelet/x/term"
	"github.com/zalando/go-keyring"
)

// Store pairs a keyring service with the command that manages its credentials.
type Store struct {
	service string // Keyring namespace shared by all endpoints for this role.
	command string // Executable name for usage messages.
	urlFlag string // Endpoint flag accepted by this command.
	envKey  string // Noninteractive alternative to the password prompt.
}

var (
	Generator = Store{service: "CRUMB", command: "crumb", urlFlag: "base-url", envKey: "CRUMB_API_KEY"}
	Judge     = Store{service: "CRUMB Judge", command: "crumb-eval", urlFlag: "judge-url", envKey: "CRUMB_JUDGE_API_KEY"}
)

// Lookup returns an empty secret for a missing entry and hides backend error details.
func (s Store) Lookup(endpoint *url.URL) (secret.SecretString, error) {
	value, err := keyring.Get(s.service, provider.CredentialAccount(endpoint))
	if errors.Is(err, keyring.ErrNotFound) {
		return secret.SecretString{}, nil
	}
	if err != nil {
		return secret.SecretString{}, fmt.Errorf("could not read the OS keyring. Unlock it or set %s", s.envKey)
	}
	if strings.TrimSpace(value) == "" {
		return secret.SecretString{}, nil
	}
	return secret.New(value), nil
}

// Prompt reads a key from the terminal without echoing it.
func (s Store) Prompt() (secret.SecretString, error) {
	fd := os.Stdin.Fd()
	if !term.IsTerminal(fd) {
		return secret.SecretString{}, fmt.Errorf("credentials set requires an interactive terminal. Set %s for CI", s.envKey)
	}
	fmt.Fprint(os.Stderr, "API key: ")
	key, err := term.ReadPassword(fd)
	defer clear(key)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return secret.SecretString{}, errors.New("could not read the API key from the terminal")
	}
	return secret.New(string(key)), nil
}

// Prompt reads a secret without exposing it in command arguments.
type Prompt func() (secret.SecretString, error)

// Endpoint resolves the command's usual endpoint defaults and explicit URL override.
type Endpoint func(*flag.FlagSet) (*url.URL, error)

// Run handles credential help or updates one keyring entry for the resolved endpoint.
func (s Store) Run(args []string, resolve Endpoint, prompt Prompt, output io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		_, err := fmt.Fprintf(output, "Usage: %s credentials <set|delete> [-%s URL]\n", s.command, s.urlFlag)
		return err
	}
	action := args[0]
	if action != "set" && action != "delete" {
		return errors.New("expected credentials set or credentials delete")
	}
	flags := flag.NewFlagSet("credentials "+action, flag.ContinueOnError)
	// Flag errors can echo secrets accidentally supplied on the command line.
	flags.SetOutput(io.Discard)
	flags.String(s.urlFlag, "", "API base URL")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintf(output, "Usage: %s credentials %s [-%s URL]\n", s.command, action, s.urlFlag)
		return err
	} else if err != nil || flags.NArg() != 0 {
		return fmt.Errorf("usage: %s credentials %s [-%s URL]", s.command, action, s.urlFlag)
	}
	endpoint, err := resolve(flags)
	if err != nil {
		return err
	}
	return s.update(provider.CredentialAccount(endpoint), action, prompt, output)
}

// update stores a prompted key or removes the selected entry without affecting other accounts.
func (s Store) update(account, action string, prompt Prompt, output io.Writer) error {
	if action == "delete" {
		if err := keyring.Delete(s.service, account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return errors.New("could not delete the API key from the OS keyring")
		}
		_, err := fmt.Fprintln(output, "API key is absent from the OS keyring.")
		return err
	}
	key, err := prompt()
	if err != nil {
		return err
	}
	if strings.TrimSpace(key.Reveal()) == "" {
		return errors.New("API key cannot be empty")
	}
	if err := keyring.Set(s.service, account, key.Reveal()); err != nil {
		return errors.New("could not store the API key in the OS keyring")
	}
	_, err = fmt.Fprintln(output, "API key stored in the OS keyring.")
	return err
}
