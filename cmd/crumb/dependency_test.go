package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// TestDependencyExamples regenerates the published previews without a provider or cached decisions.
func TestDependencyExamples(t *testing.T) {
	const path = "../../examples/dependencies.crumb.diff"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, patch, err := review.ReadArtifact(data, path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := reviewCommand{input: path, noCache: true}
	plan, err := cmd.plan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.pending) != 0 || plan.result.Status != review.Complete {
		t.Fatal("dependency examples require a model")
	}
	got := roundTripFixture(t, plan.result, patch, path)
	if !reflect.DeepEqual(got.Files, want.Files) {
		t.Fatal("dependency previews changed, check the examples and their guide")
	}
}

// TestDependencyReview checks real npm records, offline generation and exact patch recovery.
func TestDependencyReview(t *testing.T) {
	lock, err := os.ReadFile("../../integration/package-lock.json")
	if err != nil {
		t.Fatal(err)
	}
	isolateDotenv(t)
	patch := addedSource("integration/package-lock.json", string(lock)) +
		"--- a/requirements.txt\n+++ b/requirements.txt\n@@ -1 +1 @@\n-oldpkg==1\n+oldpkg==2\n\\ No newline at end of file\n" +
		addedSource("prompts/go.sum", "sample.org/module v1.0.0 h1:abc") +
		"--- a/go.sum\n+++ /dev/null\n@@ -1 +0,0 @@\n-sample.org/module v1.0.0 h1:abc\n"
	cmd := reviewCommand{input: "updates.diff"}
	if err := os.WriteFile(cmd.input, []byte(patch), 0600); err != nil {
		t.Fatal(err)
	}
	previous := review.Review{Files: parseFixture(t, patch), Status: review.Complete}
	previous.Files[1].Hunks[0].Blocks[0].Brief = "stale"
	plan, err := cmd.prepare(t.Context(), previous)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.pending)+len(plan.reused) != 0 {
		t.Fatal("dependency patch queued model work or used saved previews")
	}
	if err := plan.generate(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if plan.result.Status != review.Complete || plan.result.Notice != "" || plan.totals != (usage.Totals{}) {
		t.Fatalf("local review did not complete cleanly: %+v %q", plan.totals, plan.result.Notice)
	}
	files := roundTripFixture(t, plan.result, []byte(patch), "dependencies").Files
	checkPackageRecords(t, files[0])
	checkOtherDependencies(t, files[1:])
}

// checkOtherDependencies checks text replacements, prompt precedence and deleted files.
func checkOtherDependencies(t *testing.T, files []review.File) {
	t.Helper()
	for i, want := range []string{"oldpkg==1 → ==2", "", "- sample.org/module v1.0.0"} {
		if got := files[i].Sections()[0].Replacement; got != want {
			t.Errorf("file %d: got %q, want %q", i+1, got, want)
		}
	}
}

// checkPackageRecords verifies that only packages with matching previews hide downloaded archives.
func checkPackageRecords(t *testing.T, file review.File) {
	t.Helper()
	archives := 0
	for _, s := range file.Sections() {
		if strings.Contains(s.Replacement, "https://") || strings.Contains(s.Replacement, "sha512") {
			t.Errorf("archive details in replacement %q", s.Replacement)
		}
		for _, line := range s.Segments[0].Lines {
			switch {
			case strings.Contains(line.Text, `"resolved":`), strings.Contains(line.Text, `"integrity":`):
				archives++
				if !s.IsBrief {
					t.Errorf("unexpected archive section %q", s.Replacement)
				}
			case strings.Contains(line.Text, `"license":`), strings.Contains(line.Text, `"cpu":`):
				if s.IsBrief {
					t.Error("package policy was hidden")
				}
			}
		}
	}
	if archives == 0 {
		t.Fatal("fixture has no archives")
	}
}

// TestDependencyGitContext uses the index to distinguish similarly shaped TOML arrays.
func TestDependencyGitContext(t *testing.T) {
	git := initTestRepo(t)
	const name = "pyproject.toml"
	const source = `[project]
dependencies = [
    "one",
    "two",
    "three",
    "four",
    "example==1",
]

[tool.some_tool]
patterns = [
    "one",
    "two",
    "three",
    "four",
    "example==1",
]
`
	writePluginFile(t, name, source)
	git("add", name)
	commitFixture(t, git)
	writePluginFile(t, name, strings.ReplaceAll(source, "example==1", "example==2"))
	git("add", name)
	writePluginFile(t, name, strings.ReplaceAll(source, "example==1", "example==3"))
	cmd := reviewCommand{source: "staged", noCache: true}
	plan, err := cmd.plan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	file := plan.result.Files[0]
	var folds []string
	for _, s := range file.Sections() {
		if s.IsBrief {
			folds = append(folds, s.Replacement)
		}
	}
	if len(folds) != 1 || folds[0] != "    example==1 → ==2" {
		t.Fatalf("unexpected staged folds: %q", folds)
	}
	if len(plan.pending) != 0 {
		t.Fatal("manifest scheduled a model call")
	}
}

// TestMixedDependencyReview keeps local edits out of requests for other source files.
func TestMixedDependencyReview(t *testing.T) {
	isolateDotenv(t)
	patch := "--- a/requirements.txt\n+++ b/requirements.txt\n@@ -1 +1 @@\n-excluded-rows==1\n+excluded-rows==2\n" +
		addedSource("src/work.go", "package work\nfunc Work() {doExpensiveWorkWithConfiguration(defaultSettings(), loadEnvironment())}")
	files := parseFixture(t, patch)
	checkProviderInput(t, files)
	if got := files[0].Sections()[0].Replacement; got != "excluded-rows==1 → ==2" {
		t.Fatalf("missing local fold in mixed patch: %q", got)
	}
}
