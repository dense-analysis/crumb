// Command crumb-eval runs a built crumb against one or more annotated references.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/credentials"
	"github.com/dense-analysis/crumb/internal/provider"
)

// main runs the evaluator and reports failures on stderr with a nonzero exit status.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := evaluate(ctx, os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "crumb-eval:", err)
		os.Exit(1)
	}
}

// options configures generation and scoring for one evaluation matrix.
type options struct {
	settings       provider.EvaluationSettings // Private settings loaded once for this evaluation.
	metrics        metrics                     // Semantic graders shared by all trials.
	scoring                                    // Weights and targets shared by every observation.
	prices         map[string]rates            // USD rates keyed by model ID.
	out            string                      // Directory for artifacts, history and optional traces.
	rounds         int                         // Repetitions of each distinct patch and model configuration.
	logCalls       bool                        // Write one call log per generation.
	logContent     bool                        // Include request and response content in the log.
	requestTimeout string                      // Generator timeout override, empty to use its default.
}

// evaluation holds command-line inputs before they become a runnable experiment.
type evaluation struct {
	options                 // Generation and scoring options shared by trials.
	crumb     string        // Path to the generator executable.
	models    string        // Model IDs for live trials.
	efforts   string        // Requested reasoning levels.
	weights   string        // Five relative weights before normalization.
	target    time.Duration // Time earning half speed credit.
	candidate string        // Existing artifact for a comparison without generation.
	judge     string        // Required model for context precision and recall.
	judgeURL  string        // Grading endpoint chosen by the operator.
	chart     string        // Name of the historical measurement to plot.
	paths     []string      // Explicit reference files, if supplied.
}

// evaluate handles judge credentials, a candidate comparison, a live evaluation or a chart.
func evaluate(ctx context.Context, args []string, output io.Writer) error {
	if len(args) > 0 && args[0] == "credentials" {
		return runCredentials(args[1:], credentials.Judge.Prompt, output)
	}
	var o evaluation
	if err := o.parse(args); err != nil {
		return err
	}
	if o.chart != "" {
		return o.renderChart(output)
	}
	if (o.models == "") == (o.candidate == "") {
		return fmt.Errorf("supply either -models or -candidate")
	}
	paths := o.paths
	if len(paths) == 0 {
		paths, _ = filepath.Glob("examples/ground-truth/*.crumb.diff")
		if len(paths) == 0 {
			return fmt.Errorf("no examples/ground-truth/*.crumb.diff found, supply reference paths")
		}
	}
	cases, err := loadCases(paths)
	if err != nil {
		return err
	}
	if o.candidate != "" {
		return o.compareCandidate(ctx, cases, output)
	}
	return o.runLive(ctx, cases, output)
}

// parse reads the evaluation flags and rejects conflicting logging or judge settings.
func (o *evaluation) parse(args []string) error {
	flags := flag.NewFlagSet("crumb-eval", flag.ContinueOnError)
	flags.Usage = func() {
		output := flags.Output()
		fmt.Fprintln(output, "Usage: crumb-eval -models LIST [options] [reference.crumb.diff ...]")
		fmt.Fprintln(output, "       crumb-eval -candidate review.crumb.diff [options] [reference.crumb.diff ...]")
		fmt.Fprintln(output, "       crumb-eval -mermaid METRIC [-out DIR]")
		fmt.Fprintln(output, "       crumb-eval credentials <set|delete> [-judge-url URL]")
		fmt.Fprintln(output, "References default to examples/ground-truth/*.crumb.diff")
		fmt.Fprintln(output, "Grading reads the working directory's .env. Flags and exported variables take precedence.")
		fmt.Fprintln(output, "Grading requires -judge or CRUMB_JUDGE_MODEL and sends the full patch and previews to the judge.")
		fmt.Fprintln(output, "Grading uses CRUMB_JUDGE_API_KEY or the judge key saved with crumb-eval credentials set.")
		fmt.Fprintln(output, "At the generator's endpoint only, grading falls back to CRUMB_API_KEY or the generator's keyring entry.")
		fmt.Fprintln(output, "Local embeddings use cgo and download the verified CPU runtime and model on first use.")
		flags.PrintDefaults()
	}
	flags.StringVar(&o.crumb, "crumb", "bin/crumb", "generator executable")
	flags.StringVar(&o.models, "models", "", "comma-separated model IDs for live runs")
	flags.StringVar(&o.efforts, "efforts", "default", "comma-separated reasoning efforts (CRUMB_EVAL_EFFORTS or CRUMB_REASONING_EFFORT)")
	flags.IntVar(&o.rounds, "rounds", 1, "repetitions per model, effort and distinct patch (CRUMB_EVAL_ROUNDS)")
	flags.StringVar(&o.out, "out", "bin/evals", "directory for history.jsonl and generated reviews")
	flags.StringVar(&o.weights, "weights", "40,20,20,10,10",
		"relative weights for similarity, precision, recall, speed, cost")
	flags.DurationVar(&o.target, "time-target", 10*time.Second, "elapsed time worth half the speed points")
	flags.Int64Var(&o.Tokens, "token-target", 10000, "total tokens worth half the cost points")
	flags.BoolVar(&o.logCalls, "llm-log", false, "save a per-call JSONL log alongside each review")
	flags.BoolVar(&o.logContent, "llm-log-content", false, "include source and model replies in per-call logs")
	flags.Func("request-timeout", "override the generator's per-call timeout, e.g. 5m (0 disables)", func(s string) error {
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return fmt.Errorf("expected a nonnegative duration")
		}
		o.requestTimeout = d.String()
		return nil
	})
	o.prices = make(map[string]rates)
	flags.Func("price", "model=input,cached,output[,write] USD per million tokens (repeat per model)", func(s string) error {
		return setPrice(o.prices, s)
	})
	flags.Float64Var(&o.USD, "usd-target", 0, "use estimated USD instead of token count for the cost target")
	flags.StringVar(&o.candidate, "candidate", "", "compare an existing review without writing history")
	flags.StringVar(&o.judge, "judge", "", "chat model for context precision and recall (CRUMB_JUDGE_MODEL)")
	flags.StringVar(&o.judgeURL, "judge-url", "", "judge API base URL (CRUMB_JUDGE_BASE_URL or the generator base URL)")
	flags.StringVar(&o.chart, "mermaid", "", "render a Markdown chart for "+strings.Join(chartMetrics, ", "))
	if err := flags.Parse(args); err != nil {
		return err
	}
	if o.logContent && !o.logCalls {
		return fmt.Errorf("-llm-log-content requires -llm-log")
	}
	o.paths = flags.Args()
	if o.chart != "" {
		return nil
	}
	settings, err := provider.ReadEvaluationSettings()
	if err != nil {
		return err
	}
	o.settings = settings.WithEnvironment()
	return o.applyDefaults(flags)
}

// renderChart reads history without generating or grading new candidates.
func (o evaluation) renderChart(output io.Writer) error {
	if len(o.paths) != 0 || o.candidate != "" || o.models != "" || o.judgeURL != "" || o.judge != "" {
		return fmt.Errorf("-mermaid reads history only")
	}
	return renderHistory(filepath.Join(o.out, "history.jsonl"), o.chart, output)
}

// compareCandidate checks an existing review against all references for the same patch.
func (o evaluation) compareCandidate(ctx context.Context, cases []testCase, output io.Writer) error {
	if len(cases) != 1 {
		return fmt.Errorf("all references must match the candidate patch")
	}
	data, err := readDiff(o.candidate)
	if err != nil {
		return err
	}
	r, err := cases[0].candidate(data)
	if err != nil {
		return err
	}
	if err := checkSavings(r); err != nil {
		fmt.Fprintf(output, "warning: %v\n", err)
	}
	if err := o.configureMetrics(); err != nil {
		return err
	}
	defer o.metrics.embed.close()
	got := contexts(r)
	for _, ref := range cases[0].references {
		p := point{reference: ref, Scoring: o.scoring}
		if err := o.metrics.assess(ctx, &p, got); err != nil {
			return fmt.Errorf("%s: %w", ref.Name, err)
		}
		fmt.Fprintf(output, "%s  %s\n", ref.Name, p.measurements())
	}
	return nil
}

// runLive validates the experiment and loads its graders before running the generator.
func (o evaluation) runLive(ctx context.Context, cases []testCase, output io.Writer) error {
	weights, err := parseWeights(o.weights)
	if err != nil {
		return err
	}
	o.Weights = weights
	if err := o.validateTargets(); err != nil {
		return err
	}
	o.TimeMS = float64(o.target) / float64(time.Millisecond)
	matrix, err := o.selections(o.models, o.efforts)
	if err != nil {
		return err
	}
	b, err := identify(o.crumb)
	if err != nil {
		return err
	}
	if err := o.configureMetrics(); err != nil {
		return err
	}
	defer o.metrics.embed.close()
	if err := o.metrics.embed.prepare(ctx, cases); err != nil {
		return fmt.Errorf("reference embeddings: %w", err)
	}
	return o.runMatrix(ctx, b, cases, matrix, output)
}

// validateTargets ensures every enabled speed and cost component has a positive target.
func (o evaluation) validateTargets() error {
	if o.target < 0 || o.Tokens < 0 || o.rounds < 1 || !nonnegative(o.USD) {
		return fmt.Errorf("rounds must be positive and targets must be finite and nonnegative")
	}
	if (o.target == 0 && o.Weights[3] > 0) || (o.Tokens == 0 && o.USD == 0 && o.Weights[4] > 0) {
		return fmt.Errorf("enabled speed and cost metrics need positive targets")
	}
	return nil
}

// selections returns the model and effort combinations after checking any required prices.
func (o options) selections(models, efforts string) ([]selection, error) {
	var matrix []selection
	for m := range strings.SplitSeq(models, ",") {
		model := strings.TrimSpace(m)
		if o.USD > 0 {
			if _, ok := o.prices[model]; !ok {
				return nil, fmt.Errorf("-usd-target needs -price for %q", model)
			}
		}
		for e := range strings.SplitSeq(efforts, ",") {
			effort := strings.TrimSpace(e)
			if model == "" || effort == "" {
				return nil, fmt.Errorf("model and effort lists cannot contain empty entries")
			}
			matrix = append(matrix, selection{model, effort})
		}
	}
	return matrix, nil
}

// runMatrix saves candidates and appends a history point per reference, including failed trials.
func (o options) runMatrix(ctx context.Context, b binary, cases []testCase, matrix []selection, output io.Writer) (err error) {
	// The generator receives the raw patch over stdin and only its own provider settings.
	dir, err := os.MkdirTemp("", "crumb-eval-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	if err := os.MkdirAll(o.out, 0700); err != nil {
		return err
	}
	historyPath := filepath.Join(o.out, "history.jsonl")
	history, err := os.OpenFile(historyPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, history.Close()) }()
	trials := experiment{options: o, dir: dir, history: json.NewEncoder(history), output: output}
	for i := range o.rounds {
		for _, selected := range matrix {
			for _, tc := range cases {
				r := run{binary: b, selection: selected, Round: i + 1}
				if err := trials.record(ctx, r, tc); err != nil {
					return err
				}
			}
		}
	}
	if trials.failed {
		return fmt.Errorf("some evaluations failed or lacked required usage data, see %s", historyPath)
	}
	return nil
}

// experiment shares an isolated working directory and history across generator trials.
type experiment struct {
	options               // Configuration used for every candidate.
	dir     string        // Empty working directory for generator processes.
	history *json.Encoder // Append-only stream of measurements.
	output  io.Writer     // Progress and diagnostics for the operator.
	failed  bool          // True if any reference lacks a score.
}

// record generates one review and writes a result for each reference, including failed trials.
func (e *experiment) record(ctx context.Context, r run, tc testCase) error {
	got, err := r.review(ctx, e.dir, tc, e.options)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	output := e.output
	if err != nil {
		fmt.Fprintf(output, "%s/%s round %d failed: %v\n", r.Model, r.Effort, r.Round, err)
	}
	for _, ref := range tc.references {
		p := point{run: r, reference: ref, Scoring: e.scoring, Status: "failed"}
		if err == nil {
			e.grade(ctx, &p, got)
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if p.Score == nil {
			e.failed = true
		}
		if err := e.history.Encode(p); err != nil {
			return err
		}
	}
	return nil
}

// grade records generator costs and reports a score or grading failure to the operator.
func (e *experiment) grade(ctx context.Context, p *point, got []string) {
	output := e.output
	err := e.metrics.assess(ctx, p, got)
	p.measure(e.prices)
	if err != nil {
		p.Status = "grading_failed"
		if p.JudgeUsage != nil {
			p.Status = "judge_failed"
		}
		fmt.Fprintf(output, "%s/%s %s grading failed: %v\n", p.Model, p.Effort, p.Name, err)
		return
	}
	fmt.Fprintln(output, *p)
}
