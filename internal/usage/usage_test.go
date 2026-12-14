package usage

import (
	"encoding/json"
	"math"
	"testing"
)

// TestParseTotals checks that missing or impossible counts remain distinct from reported zeros.
func TestParseTotals(t *testing.T) {
	for _, raw := range []string{
		`{"turns":1}`,
		`{"turns":1,"input_tokens":null,"output_tokens":0}`,
		`{"turns":1,"input_tokens":1,"output_tokens":-1}`,
		`{"turns":1,"input_tokens":10,"output_tokens":3,"cached_input_tokens":9,"cache_write_tokens":2}`,
		`{"turns":1,"input_tokens":10,"output_tokens":3,"reasoning_tokens":4}`,
		`{"turns":1,"input_tokens":9223372036854775807,"output_tokens":1}`,
	} {
		if got, err := ParseTotals([]byte(raw)); err != nil || got != (Totals{Turns: 1, Incomplete: true}) {
			t.Errorf("%s: got %+v, %v", raw, got, err)
		}
	}
	got, err := ParseTotals([]byte(`{"turns":1,"input_tokens":0,"output_tokens":0}`))
	if err != nil || got != (Totals{Turns: 1}) {
		t.Fatalf("explicit zero counts: %+v, %v", got, err)
	}
}

// TestUsageOverflow verifies that an overflowing turn leaves earlier token counts intact.
func TestUsageOverflow(t *testing.T) {
	u := Totals{Turns: 1, Input: math.MaxInt64 - 1}
	u.Record(json.RawMessage(`{"input_tokens":1,"output_tokens":1}`))
	if u != (Totals{Turns: 2, Input: math.MaxInt64 - 1, Incomplete: true}) {
		t.Fatalf("overflow corrupted totals: %+v", u)
	}
}

// TestUsageAcrossTurns checks cumulative usage across both API formats and incomplete turns.
func TestUsageAcrossTurns(t *testing.T) {
	var u Totals
	u.Record(json.RawMessage(`{
		"prompt_tokens": 100,
		"completion_tokens": 8,
		"prompt_tokens_details": {"cached_tokens": 70},
		"completion_tokens_details": {"reasoning_tokens": 3}
	}`))
	u.Record(json.RawMessage(`{
		"input_tokens": 200,
		"output_tokens": 40,
		"input_tokens_details": {"cached_tokens": 150},
		"output_tokens_details": {"reasoning_tokens": 20}
	}`))
	if u != (Totals{Turns: 2, Input: 300, Cached: 220, Output: 48, Reasoning: 23}) {
		t.Fatalf("wrong usage: %+v", u)
	}
	for _, raw := range []string{
		"", "null", "{}",
		`{"input_tokens":10}`,
		`{"input_tokens":10,"output_tokens":1,"input_tokens_details":{"cached_tokens":11}}`,
	} {
		check := u
		check.Record(json.RawMessage(raw))
		if !check.Incomplete || check.Turns != 3 || check.Input != 300 {
			t.Fatalf("ignored invalid usage: %+v", check)
		}
	}
}
