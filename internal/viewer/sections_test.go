package viewer

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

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
