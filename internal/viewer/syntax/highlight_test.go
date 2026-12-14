package syntax

import (
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
)

// TestSyntaxHighlighting checks both lexer and grammar colours without losing source characters.
func TestSyntaxHighlighting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path    string // Language selected by this filename.
		line    string // One diff row.
		keyword string // A word with a visible keyword colour.
	}{
		{"go.mod", "module github.com/dense-analysis/crumb", "module"},
		{"card.tsx", "const label = \"café ☕\"", "const"},
		{"scripts/preflight.ps1", "return 0", "return"},
		{"Main.csx", "return true;", "return"},
		{"app.vb", "Return \"π\"", "Return"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			var source strings.Builder
			var found bool
			for _, token := range Tokens(tc.path, tc.line) {
				source.WriteString(token.Value)
				if token.Type.Category() == chroma.Keyword && token.Value == tc.keyword {
					found = true
				}
			}
			if !found || source.String() != tc.line {
				t.Errorf("expected %q keyword and exact text in %+v", tc.keyword, Tokens(tc.path, tc.line))
			}
		})
	}
}

// TestOversizedRows verifies that large diff rows bypass tokenization.
func TestOversizedRows(t *testing.T) {
	if tokens := Tokens("large.js", strings.Repeat("x", maxBytes+1)); len(tokens) > 0 {
		t.Fatal("oversized row was highlighted")
	}
}
