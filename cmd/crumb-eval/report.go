package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dense-analysis/crumb/internal/usage"
)

// point records one generation scored against one reference.
// Nil Quality marks a generation or grading failure. Missing accounting can still
// leave a valid quality observation, but cannot count as free tokens.
type point struct {
	Distance   *float64      `json:"cosine_distance,omitempty"` // Whole-summary embedding distance, lower is closer.
	JudgeUsage *usage.Totals `json:"judge_usage,omitempty"`     // Grading calls excluded from generator cost and time.
	run                      // Generation shared by references with identical patches.
	reference                // Expected folds for this observation.
	Scoring    scoring       `json:"scoring"` // Normalized weights and targets used for this result.
	*Quality                 // Summary measurements, absent on failure.
	Status     string        `json:"status"`                    // Outcome recorded even when no score is available.
	Price      *rates        `json:"usd_per_million,omitempty"` // Model rates used for the optional USD estimate.
	USD        *float64      `json:"estimated_usd,omitempty"`   // Estimated charge when both rates and usage are available.
	Tokens     *int64        `json:"total_tokens,omitempty"`    // Total input and output tokens, absent for incomplete usage.
	Score      *float64      `json:"score"`                     // Weighted result, nil if a required measurement is missing.
}

// measure records generator costs even when no combined score can be computed.
func (p *point) measure(prices map[string]rates) {
	u := p.Usage
	p.Status = "incomplete_usage"
	if !u.Incomplete {
		p.Status = "ok"
		total := u.Input + u.Output
		p.Tokens = &total
		if price, ok := prices[p.Model]; ok {
			p.Price = &price
			uncached := u.Input - u.Cached - u.Written
			input := float64(uncached)*price.Input + float64(u.Written)*price.Write + float64(u.Cached)*price.Cached
			usd := (input + float64(u.Output)*price.Output) / 1e6
			if nonnegative(usd) {
				p.USD = &usd
			}
		}
	}
	if p.Quality != nil {
		p.Score = p.Scoring.score(*p.Quality, p.Millis, u, p.USD)
	}
}

// String formats the three quality measurements for terminal output.
func (q Quality) String() string {
	return fmt.Sprintf("similarity %.3f  precision %.3f  recall %.3f", q.Similarity, q.Precision, q.Recall)
}

// label identifies a build by its shortened revision and executable digest.
func (b binary) label() string {
	version := fmt.Sprintf("%.10s", b.Version)
	if strings.HasSuffix(b.Version, "-dirty") && !strings.HasSuffix(version, "-dirty") {
		version += "-dirty"
	}
	return fmt.Sprintf("%s/%.8s", version, b.SHA256)
}

// measurements formats quality scores and any recorded embedding distance.
func (p point) measurements() string {
	if p.Quality == nil {
		return "quality unavailable"
	}
	if p.Distance == nil {
		return p.Quality.String()
	}
	return fmt.Sprintf("judge %s  %s  cosine distance %.3f", p.Scoring.Judge, p.Quality, *p.Distance)
}

// String formats one trial with its measurements and any available score.
func (p point) String() string {
	cost, score := "unknown", "n/a"
	if p.Tokens != nil {
		cost = fmt.Sprintf("%d (%d in, %d out)", *p.Tokens, p.Usage.Input, p.Usage.Output)
	}
	if p.USD != nil {
		cost += fmt.Sprintf(" ~$%.6f", *p.USD)
	}
	if p.Score != nil {
		score = fmt.Sprintf("%.3f", *p.Score)
	}
	return fmt.Sprintf("%s/%s  crumb %s  round %d  %s  %s  %.3fs  tokens %s  score %s",
		p.Model, p.Effort, p.label(), p.Round, p.Name, p.measurements(), p.Millis/1000, cost, score)
}

// value returns the requested chart measurement or nil if it was unavailable.
func (p point) value(metric string) *float64 {
	if p.Quality == nil {
		return nil
	}
	switch metric {
	case "distance":
		return p.Distance
	case "score":
		return p.Score
	case "similarity":
		return &p.Similarity
	case "precision":
		return &p.Precision
	case "recall":
		return &p.Recall
	default:
		return p.generatorValue(metric)
	}
}

// generatorValue returns a timing or usage measurement when the provider reported it.
func (p point) generatorValue(metric string) *float64 {
	switch metric {
	case "seconds":
		sec := p.Millis / 1000
		return &sec
	case "tokens":
		if p.Tokens != nil {
			n := float64(*p.Tokens)
			return &n
		}
	case "turns":
		n := float64(p.Usage.Turns)
		return &n
	case "cached", "writes":
		if !p.Usage.Incomplete {
			n := float64(p.Usage.Cached)
			if metric == "writes" {
				n = float64(p.Usage.Written)
			}
			return &n
		}
	case "usd":
		return p.USD
	}
	return nil
}

var unsafeLabel = regexp.MustCompile(`[^a-zA-Z0-9_. /-]`)

var chartMetrics = []string{
	"score", "similarity", "distance", "precision", "recall",
	"seconds", "tokens", "cached", "writes", "turns", "usd",
}

// renderHistory reads the history and writes chronological Mermaid charts and build tables.
func renderHistory(path, metric string, output io.Writer) error {
	if !slices.Contains(chartMetrics, metric) {
		return fmt.Errorf("unknown metric %q", metric)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	groups, err := readSeries(file, metric)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		return fmt.Errorf("no %s observations in %s", metric, path)
	}
	for _, group := range groups {
		renderSeries(output, metric, group)
	}
	return nil
}

// readSeries groups comparable observations in their first-seen order.
func readSeries(input io.Reader, metric string) ([][]point, error) {
	decoder := json.NewDecoder(input)
	// series identifies observations that can share a chart.
	type series struct {
		selection         // Model and effort being compared across builds.
		digest    string  // Reference SHA-256, independent of its filename.
		config    scoring // Weights and targets defining the scoring scale.
		rates     rates   // Prices when the charted value depends on USD.
	}
	index := make(map[series]int)
	var groups [][]point
	for {
		var p point
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("invalid evaluation history: %w", err)
		}
		if p.value(metric) == nil {
			continue
		}
		key := series{selection: p.selection, digest: p.Digest, config: p.Scoring}
		if p.Price != nil && (metric == "usd" || metric == "score" && p.Scoring.USD > 0) {
			key.rates = *p.Price
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], p)
	}
	return groups, nil
}

// renderSeries writes one chronological chart and its matching build table.
func renderSeries(output io.Writer, metric string, group []point) {
	slices.SortStableFunc(group, func(a, b point) int { return a.Started.Compare(b.Started) })
	p := group[0]
	title := fmt.Sprintf("%s / %s / %s %.8s", p.Model, p.Effort, p.Name, p.Digest)
	if p.Scoring.Embedding != "" {
		title += " / " + p.Scoring.Embedding
	}
	if p.Scoring.Judge != "" {
		title += " / judge " + p.Scoring.Judge + " " + p.Scoring.Rubric[:min(len(p.Scoring.Rubric), 16)]
	}
	fmt.Fprintf(output, "## %s\n\n", unsafeLabel.ReplaceAllString(title, "-"))
	var labels, values []string
	for i, p := range group {
		labels = append(labels, fmt.Sprintf("\"%d\"", i+1))
		values = append(values, strconv.FormatFloat(*p.value(metric), 'f', -1, 64))
	}
	kind := "line"
	if len(group) == 1 {
		kind = "bar"
	}
	fmt.Fprintf(output, "```mermaid\nxychart-beta\n    x-axis \"Run\" [%s]\n    y-axis %q\n    %s [%s]\n```\n\n",
		strings.Join(labels, ", "), metric, kind, strings.Join(values, ", "))
	fmt.Fprintf(output, "| Run | UTC | Crumb revision / build | %s |\n| --- | --- | --- | --- |\n", metric)
	for i, p := range group {
		fmt.Fprintf(output, "| %d | %s | %s | %.6g |\n", i+1, p.Started.UTC().Format("2006-01-02 15:04:05"),
			unsafeLabel.ReplaceAllString(p.label(), "-"), *p.value(metric))
	}
	fmt.Fprintln(output, "")
}
