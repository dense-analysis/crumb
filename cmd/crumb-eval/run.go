package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// reference holds the expected folds from one annotated patch.
type reference struct {
	Name     string `json:"reference"`        // Base filename used in reports.
	Digest   string `json:"reference_sha256"` // SHA-256 of the complete annotated reference.
	question string // Original task and unannotated patch for the judge.
	want     string // Reference previews joined in patch order.
}

// testCase groups references that can share a single generation.
type testCase struct {
	patch      review.Patch // Exact unannotated bytes sent to the generator.
	references []reference  // Alternative reviews of the same patch.
}

// loadCases groups references by raw patch and rejects references without folded changes.
// Never supply the annotated version to the subprocess. Different reference
// styles for the same input can share one model run.
func loadCases(paths []string) ([]testCase, error) {
	group := make(map[[sha256.Size]byte]int)
	var cases []testCase
	for _, path := range paths {
		data, err := readDiff(path)
		if err != nil {
			return nil, err
		}
		r, raw, err := review.ReadArtifact(data, path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, f := range r.Files {
			if isDotenv(f.OldPath) || isDotenv(f.NewPath) {
				return nil, fmt.Errorf("%s: refusing a patch containing .env", path)
			}
		}
		ref := reference{
			Name:     filepath.Base(path),
			Digest:   fmt.Sprintf("%x", sha256.Sum256(data)),
			question: summaryTask + string(raw),
			want:     strings.Join(contexts(r), "\n"),
		}
		if ref.want == "" {
			return nil, fmt.Errorf("%s: reference needs at least one fold over changed rows", path)
		}
		key := sha256.Sum256(raw)
		i, ok := group[key]
		if !ok {
			i = len(cases)
			group[key] = i
			cases = append(cases, testCase{patch: raw})
		}
		cases[i].references = append(cases[i].references, ref)
	}
	return cases, nil
}

// isDotenv reports whether a path ends in the reserved local settings filename.
func isDotenv(path string) bool {
	return strings.EqualFold(filepath.Base(strings.ReplaceAll(path, `\`, "/")), ".env")
}

// readDiff reads a patch after checking both the supplied and resolved filenames.
func readDiff(path string) (review.Artifact, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if isDotenv(path) || isDotenv(resolved) {
		return nil, fmt.Errorf("refusing to use .env as a diff")
	}
	return os.ReadFile(resolved)
}

// candidate decodes a review and rejects any change to the underlying patch bytes.
func (tc testCase) candidate(data review.Artifact) (review.Review, error) {
	r, raw, err := review.ReadArtifact(data, "")
	if err != nil {
		return review.Review{}, err
	}
	if !bytes.Equal(raw, tc.patch) {
		return review.Review{}, fmt.Errorf("candidate and reference patches differ")
	}
	return r, nil
}

// checkSavings identifies the first near-copy before spending any tokens on a judge.
func checkSavings(r review.Review) error {
	for _, f := range r.Files {
		for _, section := range f.Sections() {
			if section.Replacement == "" || !hasChanges(section) {
				continue
			}
			size := 0
			for _, segment := range section.Segments {
				size += compression.SourceSize(f.Path(), segment.Lines)
			}
			if !compression.SavesSpace(size, section.Replacement) {
				return fmt.Errorf("%s %s: code preview saves less than 25%% of the source code", f.Path(), section.Range)
			}
		}
	}
	return nil
}

// binary identifies the generator executable used for a trial.
type binary struct {
	Version string `json:"crumb_version"` // Embedded revision or version, including the dirty marker.
	SHA256  string `json:"crumb_sha256"`  // Digest of the executable bytes.
	path    string // Absolute executable path for the isolated working directory.
}

// Read the generator's build information, independent of both the checkout
// running crumb-eval and the revision used to build crumb-eval itself.
func identify(name string) (binary, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return binary{}, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return binary{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return binary{}, err
	}
	defer func() { _ = file.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return binary{}, err
	}
	b := binary{Version: "dev", SHA256: fmt.Sprintf("%x", h.Sum(nil)), path: path}
	b.readVersion(file)
	return b, nil
}

// selection is one entry in the model and effort matrix.
type selection struct {
	Model  string `json:"model"`  // Provider model ID.
	Effort string `json:"effort"` // Reasoning level or "default" to omit the setting.
}

// run records a single invocation of the generator.
type run struct {
	binary                 // Build that produced the candidate.
	selection              // Requested model and reasoning effort.
	Round     int          `json:"round"`              // One-based repetition number.
	Started   time.Time    `json:"started_at"`         // UTC start time used to name the output files.
	Millis    float64      `json:"elapsed_ms"`         // Elapsed generator time in milliseconds.
	Usage     usage.Totals `json:"usage"`              // Accounting across all model replies in this invocation.
	Artifact  string       `json:"artifact,omitempty"` // Saved candidate filename relative to the output directory.
	Log       string       `json:"llm_log,omitempty"`  // Optional trace filename relative to the output directory.
}

// generate runs the generator, records timing and usage, and returns its artifact bytes.
func (r *run) generate(ctx context.Context, dir string, patch review.Patch, o options) (review.Artifact, error) {
	cmd := r.command(ctx, dir, o)
	cmd.Stdin = bytes.NewReader(patch)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	r.Started = start.UTC()
	if o.logCalls {
		r.Log = r.Started.Format("20060102T150405.000000000Z") + ".calls.jsonl"
		path, err := filepath.Abs(filepath.Join(o.out, r.Log))
		if err != nil {
			return nil, err
		}
		cmd.Args = append(cmd.Args, "-llm-log", path)
		if o.logContent {
			cmd.Args = append(cmd.Args, "-llm-log-content")
		}
	}
	data, err := cmd.Output()
	r.Millis = float64(time.Since(start)) / float64(time.Millisecond)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		// Surface the CLI diagnostic to the operator only. Never store stderr.
		return nil, fmt.Errorf("crumb: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	log := bytes.TrimSpace(stderr.Bytes())
	last := log[bytes.LastIndexByte(log, '\n')+1:]
	r.Usage, err = usage.ParseTotals(last)
	if err != nil {
		return nil, fmt.Errorf("missing crumb -usage output")
	}
	if r.Usage.Failed || r.Usage.Turns <= 0 {
		return nil, fmt.Errorf("generation failed: %s", strings.TrimSpace(string(log[:len(log)-len(last)])))
	}
	return data, nil
}

// review saves the verified candidate and returns its folds for comparison.
func (r *run) review(ctx context.Context, dir string, tc testCase, o options) ([]string, error) {
	data, err := r.generate(ctx, dir, tc.patch, o)
	if err != nil {
		return nil, err
	}
	candidate, err := tc.candidate(data)
	if err != nil {
		return nil, err
	}
	if candidate.Model != r.Model {
		return nil, fmt.Errorf("unexpected model in candidate")
	}
	name := r.Started.Format("20060102T150405.000000000Z") + ".crumb.diff"
	if err := os.WriteFile(filepath.Join(o.out, name), data, 0600); err != nil {
		return nil, err
	}
	r.Artifact = name
	if err := checkSavings(candidate); err != nil {
		return nil, err
	}
	return contexts(candidate), nil
}

// readVersion fills in the generator revision and any dirty marker available in its build info.
func (b *binary) readVersion(file *os.File) {
	if info, err := buildinfo.Read(file); err == nil {
		dirty := false
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			b.Version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				b.Version = setting.Value
			case "vcs.modified":
				dirty = setting.Value == "true"
			}
		}
		if dirty {
			b.Version += "-dirty"
		}
	}
}

// command requests fresh previews for each trial without exposing the judge credential.
func (r run) command(ctx context.Context, dir string, o options) *exec.Cmd {
	effort := r.Effort
	if effort == "default" {
		effort = ""
	}
	cmd := exec.CommandContext(ctx, r.path, "-no-cache", "-usage", "-diff", "-", "-model", r.Model, "-reasoning-effort", effort)
	if o.requestTimeout != "" {
		cmd.Args = append(cmd.Args, "-request-timeout", o.requestTimeout)
	}
	cmd.Dir = dir
	cmd.Env = o.generatorEnvironment(cmd.Environ())
	return cmd
}

// generatorEnvironment passes only the resolved provider URL and key from local settings to the child.
func (o options) generatorEnvironment(env []string) []string {
	child := make([]string, 0, len(env)+2)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "CRUMB_JUDGE_API_KEY", "CRUMB_API_KEY", "CRUMB_BASE_URL":
			continue
		}
		child = append(child, entry)
	}
	child = append(child, "CRUMB_BASE_URL="+generatorBaseURL(o.settings))
	if key := o.settings.APIKey; key.Reveal() != "" {
		child = append(child, "CRUMB_API_KEY="+key.Reveal())
	}
	return child
}
