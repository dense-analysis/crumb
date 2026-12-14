// Package usage counts tokens across one review, including repairs and tool turns.
package usage

import (
	"encoding/json"
	"math"
)

// Totals is the final JSON line on stderr when crumb runs with -usage.
// Cached is a subset of Input. Reasoning is a subset of Output.
type Totals struct {
	Turns      int   `json:"turns"`                        // Number of replies, including those with missing usage.
	Input      int64 `json:"input_tokens"`                 // All input tokens including cache reads and writes.
	Cached     int64 `json:"cached_input_tokens"`          // Input tokens served from the prompt cache.
	Written    int64 `json:"cache_write_tokens,omitempty"` // Input tokens written to the prompt cache.
	Output     int64 `json:"output_tokens"`                // All generated tokens including reasoning.
	Reasoning  int64 `json:"reasoning_tokens"`             // Output tokens used for reasoning.
	Incomplete bool  `json:"incomplete,omitempty"`         // Whether any usage was missing or invalid.
	Failed     bool  `json:"failed,omitempty"`             // Whether configuration or a provider call failed.
}

// ParseTotals reads crumb's -usage line. Missing or null counts must stay
// distinguishable from an explicit report of zero tokens.
func ParseTotals(raw []byte) (Totals, error) {
	u := Totals{Input: -1, Output: -1}
	if err := json.Unmarshal(raw, &u); err != nil {
		return Totals{}, err
	}
	if !u.validTokens() {
		return Totals{Turns: u.Turns, Failed: u.Failed, Incomplete: true}, nil
	}
	return u, nil
}

// validTokens checks that token subsets fit their totals and the combined count fits in int64.
func (t Totals) validTokens() bool {
	return t.Cached >= 0 && t.Written >= 0 && t.Reasoning >= 0 &&
		t.Input >= t.Cached && t.Input-t.Cached >= t.Written && t.Output >= t.Reasoning &&
		t.Input <= math.MaxInt64-t.Output
}

// details decodes the token subsets reported for one side of a turn.
type details struct {
	Cached    int64 `json:"cached_tokens"`      // Input tokens read from cache.
	Written   int64 `json:"cache_write_tokens"` // Input tokens used to populate the cache.
	Reasoning int64 `json:"reasoning_tokens"`   // Output tokens spent on reasoning.
}

// Record counts one Responses or Chat Completions reply and flags missing or invalid usage.
func (t *Totals) Record(raw json.RawMessage) {
	t.Turns++
	// Accept the token field names used by both supported APIs.
	var u struct {
		Input             *int64  `json:"input_tokens"`              // Responses input count, nil if absent.
		Output            *int64  `json:"output_tokens"`             // Responses output count, nil if absent.
		InputDetails      details `json:"input_tokens_details"`      // Responses cache read and write counts.
		OutputDetails     details `json:"output_tokens_details"`     // Responses reasoning count.
		Prompt            *int64  `json:"prompt_tokens"`             // Chat Completions input count, nil if absent.
		Completion        *int64  `json:"completion_tokens"`         // Chat Completions output count, nil if absent.
		PromptDetails     details `json:"prompt_tokens_details"`     // Chat Completions cache read and write counts.
		CompletionDetails details `json:"completion_tokens_details"` // Chat Completions reasoning count.
	}
	if json.Unmarshal(raw, &u) != nil {
		t.Incomplete = true
		return
	}
	if u.Input == nil && u.Output == nil {
		u.Input, u.Output = u.Prompt, u.Completion
		u.InputDetails, u.OutputDetails = u.PromptDetails, u.CompletionDetails
	}
	if u.Input == nil || u.Output == nil {
		t.Incomplete = true
		return
	}
	t.Add(Totals{
		Input: *u.Input, Output: *u.Output,
		Cached: u.InputDetails.Cached, Written: u.InputDetails.Written, Reasoning: u.OutputDetails.Reasoning,
	})
}

// Add merges usage and flags invalid or overflowing counts as incomplete.
func (t *Totals) Add(u Totals) {
	t.Turns += u.Turns
	t.Failed = t.Failed || u.Failed
	if !u.validTokens() || t.Input+t.Output > math.MaxInt64-u.Input-u.Output {
		t.Incomplete = true
		return
	}
	t.Input += u.Input
	t.Output += u.Output
	t.Cached += u.Cached
	t.Written += u.Written
	t.Reasoning += u.Reasoning
	t.Incomplete = t.Incomplete || u.Incomplete
}
