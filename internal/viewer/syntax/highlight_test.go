package syntax

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/gotreesitter"
)

// TestSyntaxHighlighting checks grammar colours without losing source characters.
func TestSyntaxHighlighting(t *testing.T) {
	t.Parallel()
	// Race instrumentation can take longer than the interactive time limit even on short rows.
	cache := highlighterCache{timeout: time.Second}
	for _, tc := range []struct {
		path    string // Language selected by this filename.
		line    string // One diff row.
		keyword string // A word with a visible keyword colour.
	}{
		{"go.mod", "module github.com/dense-analysis/crumb", "module"},
		{"card.tsx", "const label = \"café ☕\"", "const"},
		{"scripts/preflight.ps1", "return 0", "return"},
		{"Main.csx", "return true;", "return"},
		{"main.go", "return \"π\"", "return"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			var source strings.Builder
			var found bool
			tokens := cache.tokens(tc.path, tc.line)
			for _, token := range tokens {
				source.WriteString(token.Text)
				if token.Class == Keyword && token.Text == tc.keyword {
					found = true
				}
			}
			if !found || source.String() != tc.line {
				t.Errorf("expected %q keyword and exact text in %+v", tc.keyword, tokens)
			}
		})
	}
}

// TestTokenClasses checks the shared viewer styles on a fragment with gaps between captures.
func TestTokenClasses(t *testing.T) {
	tokens := Tokens("main.go", "var number int = 42 // π")
	for _, want := range []Token{
		{Class: Keyword, Text: "var"},
		{Class: Symbol, Text: "int"},
		{Class: Literal, Text: "42"},
		{Class: Comment, Text: "// π"},
	} {
		if !slices.Contains(tokens, want) {
			t.Errorf("missing %+v in %+v", want, tokens)
		}
	}
}

// TestInvalidCaptures rejects incomplete results when a grammar returns inconsistent byte ranges.
func TestInvalidCaptures(t *testing.T) {
	first := gotreesitter.HighlightRange{StartByte: 0, EndByte: 6, Capture: "keyword"}
	for _, bad := range []gotreesitter.HighlightRange{
		{StartByte: 5, EndByte: 8},
		{StartByte: 6, EndByte: 6},
		{StartByte: 7, EndByte: 9},
	} {
		if tokens := captureTokens("return 1", []gotreesitter.HighlightRange{first, bad}); tokens != nil {
			t.Errorf("accepted invalid range %+v", bad)
		}
	}
}

// TestOversizedRows verifies that large diff rows bypass tokenization.
func TestOversizedRows(t *testing.T) {
	if tokens := Tokens("large.js", strings.Repeat("x", maxBytes+1)); len(tokens) > 0 {
		t.Fatal("oversized row was highlighted")
	}
}
