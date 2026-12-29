package main

import (
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// syntaxFixture builds a syntax-checking fixture with every source line marked as added.
func syntaxFixture(path, source string) *foldSyntax {
	var rows []review.Line
	for i, line := range strings.Split(source, "\n") {
		rows = append(rows, review.Line{Kind: "+", New: i + 1, Text: line})
	}
	return &foldSyntax{path: path, lines: rows}
}

// TestFoldReplacementsParseInTheirSourceContext checks that replacements parse in context with
// the expected indentation.
func TestFoldReplacementsParseInTheirSourceContext(t *testing.T) {
	// Check candidate snippets in their surrounding source.
	for _, tc := range []struct {
		path   string // Filename selecting the language.
		source string // Original source to parse.
		start  int    // Zero-based first row of the proposed fold.
		end    int    // First row after the fold.
		bad    string // Replacement that should fail in context.
		good   string // Replacement that should parse in context.
		result string // Expected code after indentation is restored.
	}{
		{"sample.go", "package sample\nfunc sample() int {\n\treturn original()\n}",
			1, 4, "return summarized()", "func sample() int { return summarized() }", "func sample() int { return summarized() }"},
		{"sample.py", "def sample():\n    return original()",
			1, 2, "return (", "return summarized()", "    return summarized()"},
		{"blank.py", "def sample():\n\n    return original()",
			1, 3, "return (", "return summarized()", "    return summarized()"},
		{"nested.go", "package sample\nfunc sample() {\n\tif ready() {\n\t\twork()\n\t}\n}",
			2, 5, "if {", "if ready() {\n\tsummarize()\n}", "\tif ready() {\n\t\tsummarize()\n\t}"},
		{"sample.tsx", "const config = {\n  enabled: oldValue(),\n  extra: true,\n};",
			1, 2, "return summarize()", "enabled: summarize(),", "  enabled: summarize(),"},
		{"sample.rs", "fn sample() -> i32 {\n    let number = old_value();\n    number\n}",
			1, 2, "let number =", "let number = summarize();", "    let number = summarize();"},
		{"package.json", "{\n  \"enabled\": true,\n  \"count\": 1\n}",
			1, 2, "setEnabled(true)", "\"enabled\": false,", "  \"enabled\": false,"},
		{"go.mod", "module sample.test\n\ngo 1.27.5\n\nrequire sample.test/foo v1.0.0",
			4, 5, "requireDependency(foo)", "require sample.test/foo v1.2.0", "require sample.test/foo v1.2.0"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			source := syntaxFixture(tc.path, tc.source)
			rows := source.lines[tc.start:tc.end]
			if _, ok := source.check(rows, tc.bad, false); ok {
				t.Fatalf("accepted invalid in-context fold: %q", tc.bad)
			}
			if got, ok := source.check(rows, tc.good, false); !ok || got != tc.result {
				t.Fatalf("valid fold was not contextualized, got %q, valid = %t", got, ok)
			}
		})
	}
}

// TestFoldIndent preserves literal content and indentation differences on both sides.
func TestFoldIndent(t *testing.T) {
	rows := []review.Line{
		{Kind: review.Context, Text: "func f() {"},
		{Kind: review.Removed, Text: "\t work()"},
		{Kind: review.Added, Text: "   "},
		{Kind: review.Added, Text: "    process()"},
		{Kind: review.Context, Text: "}"},
	}
	core := review.FoldCore(rows, true, true)
	if got := review.FoldIndent(core, true); got != "\t " {
		t.Errorf("lost the removed line's prefix: %q", got)
	}
	if got := review.FoldIndent(core, false); got != "    " {
		t.Errorf("lost the added line's prefix: %q", got)
	}
	for _, text := range []string{"print(\"\"\"first\n  second\"\"\")", "    work()\nfinish()"} {
		if got := alignFoldIndent(text, "\t"); got != text {
			t.Errorf("unsafe indentation shift from %q to %q", text, got)
		}
	}
}

// TestFoldSyntaxUsesMatchingSnapshotForPartialHunk checks that a partial hunk uses only a
// matching source snapshot.
func TestFoldSyntaxUsesMatchingSnapshotForPartialHunk(t *testing.T) {
	rows := []review.Line{{Kind: "+", New: 3, Text: "\tEnabled bool"}}
	source := &foldSyntax{path: "sample.go", lines: rows, blobs: [2]string{"package sample\ntype Settings struct {\n\tEnabled bool\n}\n"}}
	if _, ok := source.check(rows, "return summarize()", false); ok {
		t.Fatal("a function body statement was accepted inside a struct")
	}
	if got, ok := source.check(rows, "Enabled bool", false); !ok || got != "\tEnabled bool" {
		t.Fatalf("valid struct field did not fit snapshot: %q (%t)", got, ok)
	}
	stale := strings.Replace(source.blobs[0], "Enabled bool", "Enabled int", 1)
	if matchingSource(stale, rows, false) != nil {
		t.Fatal("used a local snapshot that did not match the patch")
	}
}

// TestStagedSyntaxUsesGitBlobsBeyondTheDiff verifies that staged syntax checks include unchanged
// code outside the diff.
func TestStagedSyntaxUsesGitBlobsBeyondTheDiff(t *testing.T) {
	git := initTestRepo(t)
	ctx := t.Context()
	write := func(source string) {
		t.Helper()
		if err := os.WriteFile("settings.go", []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const old = `package sample

type Settings struct {
	A int
	B int
	C int
	D int
	E int
	Enabled int
	F int
	G int
	H int
	I int
	J int
}
`
	new := strings.Replace(old, "Enabled int", "Enabled bool", 1)
	write(old)
	git("add", "--", "settings.go")
	commitFixture(t, git)
	write(new)
	git("add", "--", "settings.go")
	write(strings.Replace(new, "Enabled bool", "Enabled string", 1))
	file := singleGitDiff(t, "staged")
	rows := file.Hunks[0].Blocks[0].Lines
	source := &foldSyntax{path: file.Path(), lines: rows, blobs: syntaxBlobs(ctx, file)}
	if source.blobs != [2]string{new, old} {
		t.Fatal("did not find the exact old and staged snapshots")
	}
	core := review.FoldCore(rows, true, true)
	if _, ok := source.check(core, "return summarize()", false); ok {
		t.Fatal("a return statement was accepted in a struct")
	}
	if got, ok := source.check(core, "Enabled bool", false); !ok || got != "\tEnabled bool" {
		t.Fatalf("failed to validate a replacement in the staged struct: %q (%t)", got, ok)
	}
	workingFile := singleGitDiff(t, "working")
	write(old)
	want := strings.Replace(new, "Enabled bool", "Enabled string", 1)
	if got := syntaxBlobs(ctx, workingFile); got != [2]string{want, old} {
		t.Fatalf("missing working-tree context or used contents after diff: %q", got)
	}
}

// TestReconstructSourceAcrossHunks checks reconstruction of a file containing several separated
// edits.
func TestReconstructSourceAcrossHunks(t *testing.T) {
	const patch = `--- a/a.go
+++ b/a.go
@@ -1,0 +2 @@
+insert
@@ -4 +4,0 @@
-delete
@@ -6 +6 @@
-last
+end
\ No newline at end of file
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	base := "one\ntwo\nthree\ndelete\nfive\nlast\n"
	if got := patchedSource(base, files[0]); got != "one\ninsert\ntwo\nthree\nfive\nend" {
		t.Fatalf("wrong source: %q", got)
	}
	if patchedSource(strings.Replace(base, "delete", "stale", 1), files[0]) != "" {
		t.Fatal("reconstructed source using stale context")
	}
}

// TestAgentRequestsSyntaxRepairAndKeepsOriginalRows verifies that a failed syntax check requests
// repair without losing source rows.
func TestAgentRequestsSyntaxRepairAndKeepsOriginalRows(t *testing.T) {
	source := syntaxFixture("sample.go", "package sample\nfunc sample() int {\n\treturn original(computeFirst(), computeSecond())\n}")
	a := newCoverageAgent([]part{{ID: 1, lines: source.lines[1:], syntax: source}})
	feedback := a.proposal(`{"parts":[{"id":1,"blocks":[{"end":3,"replacement":"return summarized()"}]}]}`)
	if !strings.Contains(feedback, "did not parse in the surrounding source") ||
		a.result().Parts[0].Blocks[0].Replacement != "" {
		t.Fatalf("detached return was not retained as original rows: %q", feedback)
	}
	feedback = a.proposal(`{"parts":[{"id":1,"blocks":[{"end":3,"replacement":"func sample() int { return summarized() }"}]}]}`)
	if feedback != "" || a.result().Parts[0].Blocks[0].Replacement == "" {
		t.Fatalf("contextual repair failed: %q", feedback)
	}
}

// singleGitDiff reads the single modified file from the index or working tree.
func singleGitDiff(t *testing.T, source changeSource) review.File {
	t.Helper()
	_, patch, err := loadDiff(t.Context(), "", source, "")
	if err != nil {
		t.Fatal(err)
	}
	files, err := review.ParseDiff(patch)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one modified file: %v", err)
	}
	return files[0]
}
