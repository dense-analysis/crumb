package provider

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/dense-analysis/crumb/internal/secret"
)

// Settings holds the provider defaults shared by generation and evaluation.
type Settings struct {
	BaseURL         string              // Generator endpoint before the built-in default.
	ReasoningEffort string              // Requested generator reasoning level.
	APIKey          secret.SecretString // Generator credential from the selected source.
}

// GeneratorSettings holds the defaults used by crumb and its credential commands.
type GeneratorSettings struct {
	Settings        // Shared generator defaults.
	Model    string // Model selected for generating previews.
}

// EvaluationSettings holds the defaults used by crumb-eval before command-line overrides.
type EvaluationSettings struct {
	Settings                         // Generator defaults shared with the evaluator.
	JudgeModel   string              // Model used for semantic grading.
	JudgeBaseURL string              // Grading endpoint override.
	JudgeAPIKey  secret.SecretString // Dedicated credential for the grading endpoint.
	Efforts      string              // Comma-separated effort levels for live trials.
	Rounds       string              // Parsed only for live trials without an explicit round count.
}

// ReadGeneratorSettings loads the generator's file defaults, leaving credential selection to the caller.
func ReadGeneratorSettings() (GeneratorSettings, error) {
	var s GeneratorSettings
	var fallback string
	err := s.readFile(func(name, value string) bool {
		switch name {
		case "CRUMB_MODEL":
			s.Model = value
		case "OPENAI_MODEL":
			fallback = value
		default:
			return false
		}
		return true
	})
	if err != nil {
		return GeneratorSettings{}, err
	}
	s.Model = firstNonblank(s.Model, fallback)
	return s, nil
}

// ReadEvaluationSettings loads the evaluator's file defaults without reading generator-only settings.
func ReadEvaluationSettings() (EvaluationSettings, error) {
	var s EvaluationSettings
	if err := s.readFile(s.set); err != nil {
		return EvaluationSettings{}, err
	}
	return s, nil
}

// set accepts only assignments specific to the evaluator.
func (s *EvaluationSettings) set(name, value string) bool {
	switch name {
	case "CRUMB_JUDGE_MODEL":
		s.JudgeModel = value
	case "CRUMB_JUDGE_BASE_URL":
		s.JudgeBaseURL = value
	case "CRUMB_JUDGE_API_KEY":
		s.JudgeAPIKey = secret.New(value)
	case "CRUMB_EVAL_EFFORTS":
		s.Efforts = value
	case "CRUMB_EVAL_ROUNDS":
		s.Rounds = value
	default:
		return false
	}
	return true
}

// readFile accepts shared settings and delegates command-specific assignments to the caller.
func (s *Settings) readFile(set func(string, string) bool) error {
	var fallback string
	err := readSettings(func(name, value string) bool {
		switch name {
		case "CRUMB_BASE_URL":
			s.BaseURL = value
		case "OPENAI_BASE_URL":
			fallback = value
		case "CRUMB_REASONING_EFFORT":
			s.ReasoningEffort = value
		case "CRUMB_API_KEY":
			s.APIKey = secret.New(value)
		default:
			return set(name, value)
		}
		return true
	})
	s.BaseURL = firstNonblank(s.BaseURL, fallback)
	return err
}

// readSettings reads an optional, untracked regular file in the working directory.
func readSettings(set func(string, string) bool) error {
	info, err := os.Lstat(".env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New(".env must be a readable regular file, not a symlink")
	}
	if tracked, err := exec.Command("git", "ls-files", "--", ".env").Output(); err == nil && len(tracked) != 0 {
		return errors.New("refusing to load a Git-tracked .env; use a private, ignored file")
	}
	file, err := os.Open(".env")
	if err != nil {
		return errors.New("cannot open .env")
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return errors.New(".env changed while opening it")
	}
	return parseSettings(file, set)
}

// parseSettings reports malformed assignments by line number only for names the command accepts.
func parseSettings(file io.Reader, set func(string, string) bool) error {
	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimPrefix(strings.TrimSpace(scanner.Text()), "export ")
		key, raw, found := strings.Cut(text, "=")
		value, valid := dotenvValue(strings.TrimSpace(raw))
		if set(strings.TrimSpace(key), value) && (!found || !valid) {
			return fmt.Errorf("invalid .env assignment on line %d", line)
		}
	}
	if scanner.Err() != nil {
		return errors.New("cannot read .env; check file permissions and line lengths")
	}
	return nil
}

// dotenvValue returns the parsed assignment value and whether its quoting is valid.
func dotenvValue(raw string) (string, bool) {
	if strings.HasPrefix(raw, `"`) || strings.HasPrefix(raw, `'`) {
		value, rest, closed := strings.Cut(raw[1:], raw[:1])
		rest = strings.TrimSpace(rest)
		return value, closed && (rest == "" || strings.HasPrefix(rest, "#"))
	}
	for index, char := range raw {
		if char == '#' && (index == 0 || raw[index-1] == ' ' || raw[index-1] == '\t') {
			return strings.TrimSpace(raw[:index]), true
		}
	}
	return raw, true
}

// firstNonblank preserves the first nonblank value without trimming its contents.
func firstNonblank(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// WithEnvironment applies exported generator defaults while keeping the file key available for -key-source.
func (s GeneratorSettings) WithEnvironment() GeneratorSettings {
	s.Model = firstNonblank(os.Getenv("CRUMB_MODEL"), os.Getenv("OPENAI_MODEL"), s.Model)
	s.applyDefaults()
	return s
}

// WithEnvironment resolves grading and trial defaults with all exported aliases ahead of file settings.
func (s EvaluationSettings) WithEnvironment() EvaluationSettings {
	s.Efforts = firstNonblank(os.Getenv("CRUMB_EVAL_EFFORTS"), os.Getenv("CRUMB_REASONING_EFFORT"), s.Efforts, s.ReasoningEffort)
	s.applyDefaults()
	s.APIKey, _ = s.GeneratorKey(Auto)
	s.JudgeModel = firstNonblank(os.Getenv("CRUMB_JUDGE_MODEL"), s.JudgeModel)
	s.JudgeBaseURL = firstNonblank(os.Getenv("CRUMB_JUDGE_BASE_URL"), s.JudgeBaseURL)
	if key := strings.TrimSpace(os.Getenv("CRUMB_JUDGE_API_KEY")); key != "" {
		s.JudgeAPIKey = secret.New(key)
	}
	s.Rounds = firstNonblank(os.Getenv("CRUMB_EVAL_ROUNDS"), s.Rounds)
	return s
}

// applyDefaults applies shared exported options over the generator's file defaults.
func (s *Settings) applyDefaults() {
	s.BaseURL = firstNonblank(os.Getenv("CRUMB_BASE_URL"), os.Getenv("OPENAI_BASE_URL"), s.BaseURL)
	s.ReasoningEffort = firstNonblank(os.Getenv("CRUMB_REASONING_EFFORT"), s.ReasoningEffort)
}

// KeySource selects a credential store or automatic lookup in precedence order.
type KeySource string

const (
	Auto        KeySource = "auto"
	Environment KeySource = "env"
	File        KeySource = "file"
	Keyring     KeySource = "keyring"
)

// Label describes the selected credential for diagnostics without revealing its value.
func (s KeySource) Label() string {
	switch s {
	case Environment:
		return "CRUMB_API_KEY from the process environment"
	case File:
		return "CRUMB_API_KEY from .env"
	case Keyring:
		return "the OS keyring"
	}
	return ""
}

// GeneratorKey returns the selected credential and its origin without consulting the keyring.
func (s Settings) GeneratorKey(source KeySource) (secret.SecretString, KeySource) {
	if source == Auto || source == Environment {
		if value := os.Getenv("CRUMB_API_KEY"); strings.TrimSpace(value) != "" {
			return secret.New(value), Environment
		}
	}
	if (source == Auto || source == File) && strings.TrimSpace(s.APIKey.Reveal()) != "" {
		return s.APIKey, File
	}
	return secret.SecretString{}, ""
}
