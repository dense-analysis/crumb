package syntax

import (
	"strings"
	"testing"
)

// TestGoLists verifies trailing commas for declarations, composite literals and type arguments.
func TestGoLists(t *testing.T) {
	for _, tc := range []struct {
		source string // Single-line Go fragment.
		last   string // Last item immediately before the closing delimiter.
	}{
		{
			source: "func visit(primary PrimarySelection, backup SecondarySelection, options ViewerOptions) {}",
			last:   "options ViewerOptions",
		},
		{
			source: `names := []string{"one,two", "viewer editing modes", "supported input formats", "available commands",}`,
			last:   `"available commands"`,
		},
		{
			source: "type Mapping = OrderedMap[primarySelectionIdentifier, secondarySelectionIdentifier]",
			last:   "secondarySelectionIdentifier",
		},
	} {
		got := Format("viewer.go", tc.source)
		if !strings.Contains(got, "\n    "+tc.last+",\n") {
			t.Errorf("unexpected layout %q", got)
		}
	}
}
