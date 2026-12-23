package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/credentials"
	"github.com/dense-analysis/crumb/internal/grammarfiles"
	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
	"github.com/dense-analysis/crumb/internal/version"
)

// main runs the requested command and reports failures on stderr before exiting.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "crumb:", err)
		os.Exit(1)
	}
}

// run handles credential commands or generates a review and writes the requested output.
func run(ctx context.Context) error {
	if len(os.Args) == 2 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(version.String())
		return nil
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "cache":
			return runCache(ctx, os.Args[2:], os.Stdout)
		case "credentials":
			return runCredentials(os.Args[2:], credentials.Generator.Prompt, os.Stderr)
		case "-mcp":
			if len(os.Args) == 2 {
				return servePlugin(ctx)
			}
		}
	}
	return runReview(ctx)
}

// runReview validates the CLI options before loading the source or generating a review.
func runReview(ctx context.Context) error {
	var o reviewCommand
	if err := o.parse(); err != nil {
		return err
	}
	if err := o.checkOutput(); err != nil {
		return err
	}
	if err := grammarfiles.Configure(); err != nil {
		return err
	}
	plan, err := o.plan(ctx)
	if err != nil {
		return err
	}
	if err := plan.generate(ctx, o); err != nil {
		return err
	}
	return plan.write(ctx, o)
}

// changeSource selects one of the supported Git comparisons.
type changeSource string

// reviewCommand selects the input, generation policy and output for one review.
type reviewCommand struct {
	source      changeSource       // Git selection when no diff file is supplied.
	revision    string             // Git revision or comparison when supplied.
	input       string             // Unified diff path, stdin marker or empty for Git.
	destination                    // Annotated review destination.
	cache       destination        // Optional stored review for the selected input.
	noCache     bool               // Bypass both cache lookup and publication.
	outputJSON  bool               // Emit a JSON review instead of a patch.
	showUsage   bool               // Report token counts on stderr.
	jobs        int                // Maximum concurrent workers.
	timeout     time.Duration      // Per-request deadline.
	logPath     string             // Optional private trace destination.
	logContent  bool               // Include prompts and replies in traces.
	keySource   provider.KeySource // Allowed credential source.
	transport   string             // Responses transport selection.
	contextRef  string             // Optional base commit for context lookups.
}

// parse reads the command line and rejects conflicting input selections.
func (o *reviewCommand) parse() error {
	staged := flag.Bool("staged", false, "review only staged changes")
	unstaged := flag.Bool("unstaged", false, "review only unstaged changes to tracked files")
	flag.StringVar(&o.input, "diff", "", "read a unified diff from a file (use - for stdin)")
	flag.StringVar(&o.output, "o", "-", "write an annotated patch to a file (default stdout)")
	flag.BoolVar(&o.noCache, "no-cache", false, "skip reading and saving cached reviews")
	flag.BoolVar(&o.showUsage, "usage", false, "write token totals as a final JSON line on stderr")
	flag.IntVar(&o.jobs, "jobs", 4, "maximum concurrent review workers (1-16)")
	flag.DurationVar(&o.timeout, "request-timeout", time.Minute, "per model call timeout, e.g. 5m (0 disables)")
	flag.StringVar(&o.logPath, "llm-log", "", "write each model call to a new private JSONL file")
	flag.BoolVar(&o.logContent, "llm-log-content", false, "include prompt and reply contents in -llm-log (contains source code)")
	flag.BoolVar(&o.outputJSON, "json", false, "write review JSON to stdout")
	flag.String("model", "", "model ID")
	flag.String("reasoning-effort", "", "reasoning effort supported by the selected model (empty uses the provider default)")
	flag.String("base-url", "", "model API base URL or full endpoint")
	flag.StringVar((*string)(&o.keySource), "key-source", string(provider.Auto), "API key source: auto, env, file, or keyring")
	flag.StringVar(&o.transport, "responses-transport", "auto",
		"Responses transport: auto (allow HTTP fallback), websocket (require upgrade), or http")
	flag.StringVar(&o.contextRef, "context-ref", "", "allow the model to read original file excerpts from this Git commit")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: crumb [options] [revision or range]")
		fmt.Fprintln(flag.CommandLine.Output(), "       "+cacheUsage)
		fmt.Fprintln(flag.CommandLine.Output(), "       crumb credentials <set|delete> [-base-url URL]")
		fmt.Fprintln(flag.CommandLine.Output(), "       crumb -mcp  (run the coding agent plugin over stdio)")
		fmt.Fprintln(flag.CommandLine.Output(), "       crumb -version")
		fmt.Fprintln(flag.CommandLine.Output(), "By default, review staged and unstaged changes to tracked files against HEAD.")
		flag.PrintDefaults()
	}
	flag.Parse()
	o.revision = flag.Arg(0)
	modes := 0
	for _, active := range []bool{o.input != "", *staged, *unstaged, flag.NArg() > 0} {
		if active {
			modes++
		}
	}
	if modes > 1 || flag.NArg() > 1 {
		return fmt.Errorf("choose one of -diff, -staged, -unstaged, or a revision or range")
	}
	switch {
	case *staged:
		o.source = "staged"
	case *unstaged:
		o.source = "unstaged"
	case o.revision != "":
		o.source = "comparison"
	default:
		o.source = "working"
	}
	return o.validate()
}

// validate checks resource limits, logging and provider options.
func (o reviewCommand) validate() error {
	if o.jobs < 1 || o.jobs > 16 {
		return fmt.Errorf("-jobs must be between 1 and 16")
	}
	if o.timeout < 0 {
		return fmt.Errorf("-request-timeout must be nonnegative")
	}
	if o.logContent && o.logPath == "" {
		return fmt.Errorf("-llm-log-content requires -llm-log")
	}
	return o.validateProvider()
}

// validateProvider rejects unsupported credential and transport selections before loading source.
func (o reviewCommand) validateProvider() error {
	switch o.keySource {
	case provider.Auto, provider.Environment, provider.File, provider.Keyring:
	default:
		return fmt.Errorf("-key-source must be auto, env, file, or keyring")
	}
	if o.transport != "auto" && o.transport != "websocket" && o.transport != "http" {
		return fmt.Errorf("-responses-transport must be auto, websocket, or http")
	}
	return nil
}

// checkOutput records the requested file version without loading its contents.
func (o *reviewCommand) checkOutput() error {
	if o.output == "-" || o.output == "" {
		return nil
	}
	if o.outputJSON {
		return fmt.Errorf("-o writes an annotated patch and cannot be combined with -json")
	}
	if o.logPath != "" && filepath.Clean(o.logPath) == filepath.Clean(o.output) {
		return fmt.Errorf("-o and -llm-log need different files")
	}
	var err error
	o.before, err = outputInfo(o.output)
	return err
}

// plan snapshots the cached review before reading the diff so a slow review cannot overwrite a newer one.
func (o *reviewCommand) plan(ctx context.Context) (*reviewPlan, error) {
	var previous review.Review
	if !o.noCache {
		o.cache, previous = o.cachedReview(ctx)
	}
	return o.prepare(ctx, previous)
}

// reviewPlan keeps the original patch and reused folds together with the work left to generate.
type reviewPlan struct {
	patch   review.Patch  // Exact patch bytes for the final artifact.
	result  review.Review // File structure shared with pending work.
	pending []review.File // Only the edits needing model decisions.
	reused  reusedHunks   // Previous decisions to merge before writing.
	totals  usage.Totals  // Accounting for this generation alone.
}

// prepare validates the patch and identifies which hunks need new previews.
func (o reviewCommand) prepare(ctx context.Context, previous review.Review) (*reviewPlan, error) {
	title, patch, err := loadDiff(ctx, o.input, o.source, o.revision)
	if err != nil {
		return nil, err
	}
	if review.IsArtifact(patch) {
		_, raw, err := review.ReadArtifact(patch, title)
		if err != nil {
			return nil, err
		}
		patch = raw
	}
	files, err := review.ParseDiff(patch)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if isDotenv(file.OldPath) || isDotenv(file.NewPath) {
			return nil, fmt.Errorf("refusing to review a patch containing .env; exclude it from the diff")
		}
	}
	pending, reused := reuseHunks(modelFiles(ctx, files, o.input == ""), previous)
	result := review.Review{Title: title, Files: files, Status: review.Incomplete}
	if len(reused) > 0 {
		result.Model = previous.Model
		if len(pending) == 0 {
			result.Status = review.Complete
		}
	}
	return &reviewPlan{patch: patch, result: result, pending: pending, reused: reused}, nil
}

// generate records the review notice and closes any private trace before publishing the result.
func (p *reviewPlan) generate(ctx context.Context, o reviewCommand) (err error) {
	var values provider.GeneratorSettings
	if len(p.pending) > 0 {
		values, err = provider.ReadGeneratorSettings()
		if err != nil {
			return err
		}
	}
	var trace *callLog
	if o.logPath != "" {
		trace, err = openCallLog(o.logPath, o.logContent)
		if err != nil {
			return err
		}
		defer func() {
			if closeErr := trace.close(); err == nil {
				err = closeErr
			}
		}()
	}
	if len(p.pending) == 0 {
		p.result.Notice = p.reused.gaps().notice()
		return nil
	}
	return p.generatePending(ctx, o, generatorOptions(flag.CommandLine, values), trace)
}

// generatePending requests new previews and preserves the original diff on configuration failures.
func (p *reviewPlan) generatePending(ctx context.Context, o reviewCommand, values provider.GeneratorSettings, trace *callLog) error {
	if values.Model == "" {
		p.result.Notice = "Set CRUMB_MODEL to generate briefs. The full diff is available in the artifact."
		return nil
	}
	client, err := newModelClient(values)
	if err != nil {
		p.totals.Failed = true
		p.result.Notice = fmt.Sprintf("Model configuration: %v. Showing the original diff.", err)
		return nil
	}
	defer client.socket.close()
	client.reused = p.reused
	client.log = trace
	if err := o.configureClient(ctx, client, values.Settings); err != nil {
		return err
	}
	p.result.Model = values.Model
	fmt.Fprintln(os.Stderr, "Generating briefs with", values.Model+"…")
	p.result.Status, p.result.Notice, err = summarizeFiles(ctx, client, p.pending)
	p.totals = client.usage
	return err
}

// configureClient applies the selected transport, credentials and pinned context revision.
func (o reviewCommand) configureClient(ctx context.Context, client *modelClient, values provider.Settings) error {
	client.localSyntax = o.input == ""
	client.http.Timeout = o.timeout
	client.jobs = o.jobs
	switch o.transport {
	case "http":
		client.useWebSocket = false
	case "websocket":
		if !client.responses {
			return fmt.Errorf("WebSocket mode requires a Responses endpoint; use -base-url with a full /responses URL")
		}
		client.useWebSocket = true
		client.requireWebSocket = true
	}
	client.apiKey, client.keySource, client.missingKey = loadAPIKey(values, client.endpoint, o.keySource)
	if client.missingKey != nil && (o.keySource != provider.Auto || client.official) {
		return client.missingKey
	}
	if o.contextRef != "" {
		ref, err := gitOutput(ctx, "rev-parse", "--verify", "--end-of-options", o.contextRef+"^{commit}")
		if err != nil {
			return fmt.Errorf("resolve context ref: %w", err)
		}
		client.contextRef = strings.TrimSpace(string(ref))
	}
	return nil
}

// write emits notices and usage before writing the selected review format.
func (p *reviewPlan) write(ctx context.Context, o reviewCommand) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.result.Notice != "" {
		fmt.Fprintln(os.Stderr, p.result.Notice)
	}
	if o.showUsage {
		if err := json.NewEncoder(os.Stderr).Encode(p.totals); err != nil {
			return err
		}
	}
	p.reused.apply()
	if o.outputJSON {
		if err := review.WriteJSON(os.Stdout, p.result); err != nil || o.cache.output == "" {
			return err
		}
	}
	data, err := review.EncodeArtifact(p.result, p.patch)
	if err != nil {
		return err
	}
	return o.publishReview(ctx, data)
}

// publishReview refreshes the cache only after the requested output succeeds.
func (o reviewCommand) publishReview(ctx context.Context, data review.Artifact) error {
	if !o.outputJSON {
		if err := o.writeOutput(ctx, data); err != nil {
			return err
		}
	}
	if o.cache.output != "" && o.cache.output != o.output {
		// A failed cache refresh must not invalidate a successful export.
		_ = o.cache.writeOutput(ctx, data)
	}
	return nil
}

// loadDiff returns the review title and patch bytes from stdin, a file or Git.
func loadDiff(ctx context.Context, input string, source changeSource, revision string) (string, []byte, error) {
	switch {
	case input == "-":
		patch, err := io.ReadAll(os.Stdin)
		return "Piped diff", patch, err
	case isDotenv(input):
		return "", nil, fmt.Errorf("refusing to use .env as a diff")
	case input != "":
		patch, err := os.ReadFile(input)
		return filepath.Base(input), patch, err
	}

	return gitDiff(ctx, source, revision)
}

// gitDiff requests a reproducible unified patch for the index, working tree or selected revision.
func gitDiff(ctx context.Context, source changeSource, revision string) (string, []byte, error) {
	title := "Working tree"
	args := []string{
		"diff", "--patch", "--no-relative", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/",
		"--output-indicator-new=+", "--output-indicator-old=-", "--output-indicator-context= ",
		"--submodule=short", "--ignore-submodules=none", "--unified=4",
	}
	switch source {
	case "staged":
		title = "Staged changes"
		args = append(args, "--cached")
	case "unstaged":
		title = "Unstaged changes"
	case "comparison":
		if strings.HasPrefix(revision, "-") {
			return "", nil, fmt.Errorf("invalid revision %q", revision)
		}
		title = revision
		args = append(args, revision)
	default:
		base := "HEAD"
		if err := gitCommand(ctx, "rev-parse", "--verify", "--quiet", "HEAD").Run(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
				// An unborn branch can still have staged files. Hashing the empty
				// tree works with either Git object format and writes no object.
				empty, err := gitOutput(ctx, "hash-object", "-t", "tree", "--stdin")
				if err != nil {
					return "", nil, err
				}
				base = strings.TrimSpace(string(empty))
			}
		}
		args = append(args, base)
	}
	patch, err := gitOutput(ctx, append(args, "--")...)
	return title, patch, err
}

// gitDirectory selects a checkout for every Git operation belonging to one MCP request.
type gitDirectory struct{}

// gitCommand keeps Git and syntax lookups in the requested worktree without changing process state.
func gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, _ = ctx.Value(gitDirectory{}).(string)
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0")
	if cmd.Dir != "" {
		cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			switch strings.ToUpper(name) {
			case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
				return true
			}
			return false
		})
	}
	return cmd
}

// gitOutput returns Git's output or a diagnostic identifying the failed command.
func gitOutput(ctx context.Context, args ...string) ([]byte, error) {
	cmd := gitCommand(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return nil, fmt.Errorf("git %s: %s", args[0], message)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}
