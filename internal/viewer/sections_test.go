package viewer

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestFoldMarker checks every segment while ignoring headers, context and newline notes.
func TestFoldMarker(t *testing.T) {
	context := review.Segment{Header: "@@ -1 +1 @@", Lines: []review.Line{{Kind: review.Context}}}
	removed := review.Segment{Header: "@@ -5 +4,0 @@", Lines: []review.Line{
		{Kind: review.Removed, NoNewline: true},
	}}
	added := review.Segment{Header: "@@ -8,0 +8 @@", Lines: []review.Line{{Kind: review.Added}}}
	for _, tc := range []struct {
		segments []review.Segment // Source runs hidden by one fold.
		want     review.LineKind  // Expected sign in the diff gutter.
	}{
		{nil, "~"},
		{[]review.Segment{context}, "~"},
		{[]review.Segment{added}, "~"},
		{[]review.Segment{removed, added}, "~"},
		{[]review.Segment{added, removed}, "~"},
		{[]review.Segment{removed, context, removed}, "-"},
	} {
		section := review.Section{IsBrief: true, Segments: tc.segments}
		if got := foldMarker(section); got != tc.want {
			t.Errorf("foldMarker(%+v) = %q, want %q", tc.segments, got, tc.want)
		}
	}
}

// TestDependencyGuide verifies the open rows and collapsed columns in every published example.
func TestDependencyGuide(t *testing.T) {
	const path = "../../examples/dependencies.crumb.diff"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := review.ReadArtifact(data, path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../docs/dependency-examples.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := string(doc)
	for _, file := range result.Files {
		if !strings.Contains(guide, dependencyExample(file)) {
			t.Errorf("%s: before and after examples differ from the viewer", file.Path())
		}
	}
}

// dependencyExample gives the preview marker exactly the same column as a diff sign.
func dependencyExample(file review.File) string {
	var before, after strings.Builder
	for _, section := range inlineSections(file) {
		if section.IsBrief {
			text := previewCode(file.Path(), section.Replacement)
			fmt.Fprintln(&after, "▸"+strings.ReplaceAll(text, "\n", "\n "))
		}
		for _, row := range sourceRows(section) {
			line := string(row.Kind) + row.Text
			fmt.Fprintln(&before, line)
			if !section.IsBrief {
				fmt.Fprintln(&after, line)
			}
		}
	}
	return fmt.Sprintf("### `%s`\n\n```diff\n%s```\n\n```text\n%s```", file.Path(), before.String(), after.String())
}
