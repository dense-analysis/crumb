package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dense-analysis/crumb/internal/usage"
)

// Quality measures the generated summary against one human reference.
type Quality struct {
	Similarity float64 `json:"answer_similarity"` // Cosine of the complete answer and reference embeddings.
	Precision  float64 `json:"context_precision"` // Average precision at useful preview ranks.
	Recall     float64 `json:"context_recall"`    // Fraction of reference claims supported by the previews.
}

// scoring sets the relative contribution and scale of each measurement.
type scoring struct {
	Embedding string     `json:"embedding,omitempty"`  // Pinned local model and tokenizer version.
	Judge     string     `json:"judge,omitempty"`      // Model used to judge usefulness and attribution.
	Rubric    string     `json:"rubric,omitempty"`     // Identifier for the judge instructions and endpoint.
	Weights   [5]float64 `json:"weights"`              // Normalized similarity, precision, recall, speed and cost weights.
	TimeMS    float64    `json:"time_target_ms"`       // Milliseconds earning half the speed points.
	Tokens    int64      `json:"token_target"`         // Total tokens earning half the cost points.
	USD       float64    `json:"usd_target,omitempty"` // Dollar target for half credit, zero to score tokens.
}

// parseWeights validates the five relative weights and scales them to sum to one.
func parseWeights(raw string) ([5]float64, error) {
	var w [5]float64
	parts := strings.Split(raw, ",")
	if len(parts) != len(w) {
		return w, fmt.Errorf("supply five weights for similarity, precision, recall, speed and token cost")
	}
	var total float64
	for i, part := range parts {
		n, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
			return w, fmt.Errorf("weights must be finite nonnegative numbers")
		}
		w[i] = n
		total += n
	}
	if total == 0 || math.IsInf(total, 0) {
		return w, fmt.Errorf("weight sum must be positive and finite")
	}
	for i := range w {
		w[i] /= total
	}
	return w, nil
}

// score returns the weighted result or nil when the trial lacks a required measurement.
func (s scoring) score(q Quality, ms float64, u usage.Totals, usd *float64) *float64 {
	if u.Failed || u.Turns <= 0 {
		return nil
	}
	w := s.Weights
	total := w[0]*q.Similarity + w[1]*q.Precision + w[2]*q.Recall
	if w[3] > 0 {
		speed, ok := targetCredit(s.TimeMS, ms)
		if !ok {
			return nil
		}
		total += w[3] * speed
	}
	if w[4] > 0 {
		cost, ok := s.costCredit(u, usd)
		if !ok {
			return nil
		}
		total += w[4] * cost
	}
	if math.IsNaN(total) || math.IsInf(total, 0) {
		return nil
	}
	return &total
}

// targetCredit awards half credit at the target and rejects invalid denominators.
func targetCredit(target, spent float64) (float64, bool) {
	if target <= 0 || !nonnegative(target) || !nonnegative(spent) {
		return 0, false
	}
	// Scale by the larger term so two finite measurements cannot overflow their sum.
	if spent > target {
		ratio := target / spent
		return ratio / (1 + ratio), true
	}
	return 1 / (1 + spent/target), true
}

// costCredit measures either token or dollar spend without rewarding incomplete accounting.
func (s scoring) costCredit(u usage.Totals, usd *float64) (float64, bool) {
	if u.Incomplete || !nonnegative(s.USD) {
		return 0, false
	}
	if s.USD > 0 {
		if usd == nil {
			return 0, false
		}
		return targetCredit(s.USD, *usd)
	}
	return targetCredit(float64(s.Tokens), float64(u.Input)+float64(u.Output))
}

// rates specifies USD per million tokens for each billing category.
type rates struct {
	Input  float64 `json:"input"`  // Ordinary input rate excluding cache reads and writes.
	Cached float64 `json:"cached"` // Discounted or custom rate for cache reads.
	Output float64 `json:"output"` // Rate for all output, including reasoning.
	Write  float64 `json:"write"`  // Cache write rate, defaulting to the input rate.
}

// nonnegative reports whether a number is finite and at least zero.
func nonnegative(n float64) bool {
	return n >= 0 && !math.IsInf(n, 0)
}

// setPrice validates a model's per-million token rates before updating the price table.
func setPrice(prices map[string]rates, raw string) error {
	name, values, ok := strings.Cut(raw, "=")
	parts := strings.Split(values, ",")
	if !ok || name == "" || (len(parts) != 3 && len(parts) != 4) {
		return fmt.Errorf("expected model=input,cached,output[,write]")
	}
	var r rates
	for i, field := range []*float64{&r.Input, &r.Cached, &r.Output, &r.Write}[:len(parts)] {
		n, err := strconv.ParseFloat(parts[i], 64)
		if err != nil || !nonnegative(n) {
			return fmt.Errorf("rates must be finite nonnegative numbers")
		}
		*field = n
	}
	if len(parts) == 3 {
		r.Write = r.Input
	}
	prices[name] = r
	return nil
}
