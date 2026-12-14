package compression

import (
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestSourceComments checks that removing comments earns no savings while quoted markers still count.
func TestSourceComments(t *testing.T) {
	const raw = "tag := `json:\"x//y/*z*/\"`"
	const url = `const url = "https://example.org/path/*literal*/";`
	const python = `value = 'a#b' + str(n // 2)`
	for _, tc := range []struct {
		path   string // Filename selecting a comment convention.
		source string // Added text, including any comments.
		code   string // Text that should count toward the source size.
	}{
		{"types.go", "// docs\n" + raw + " // inline", raw},
		{"main.go", "/* my\n comment */\nrun()", "run()"},
		{"app.ts", url + " // endpoint", url},
		{"math.py", python + " # quotient", python},
		{"main.rs", "// only comments", ""},
		{"other.unknown", "a // b", "a // b"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var rows []review.Line
			for line := range strings.SplitSeq(tc.source, "\n") {
				rows = append(rows, review.Line{Kind: "+", Text: line})
			}
			got := SourceSize(tc.path, rows)
			if got != Size(tc.code) || SavesSpace(got, tc.code) {
				t.Fatalf("expected %d code characters, got %d for %q", Size(tc.code), got, tc.source)
			}
		})
	}
}

// TestDeletionSavings checks that comments in a deleted range do not inflate its size.
func TestDeletionSavings(t *testing.T) {
	rows := []review.Line{
		{Kind: " ", Text: "untouched()"},
		{Kind: "-", Text: "abcdef() // no longer needed"},
		{Kind: " ", Text: "unchanged()"},
	}
	size := SourceSize("example.go", rows)
	if !SavesSpace(size, "abcd()") || SavesSpace(size, "abcd() // too long") {
		t.Fatal("expected exactly 25% savings before the preview comment")
	}
}
