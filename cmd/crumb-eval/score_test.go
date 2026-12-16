package main

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// TestPreviewOrder checks that only displayed summary text contributes, once per fold.
func TestPreviewOrder(t *testing.T) {
	changes := []review.Line{{Kind: "-"}, {Kind: "+"}, {Kind: "+"}}
	first := review.Hunk{Blocks: []review.Block{
		{Preview: review.Preview{Replacement: "first()", Focus: "ignored"}, Lines: changes},
		{Lines: changes},
		{Preview: review.Preview{Replacement: " \u00a0"}, Lines: changes},
		{Preview: review.Preview{Replacement: "unchanged"}, Lines: []review.Line{{Kind: " "}}},
	}}
	second := review.Hunk{Blocks: []review.Block{
		{Preview: review.Preview{Brief: "Two facts. One preview."}, Lines: changes[:1]},
		{Preview: review.Preview{Replacement: "first()"}, Lines: changes},
	}}
	r := review.Review{Title: "ignored", Files: []review.File{
		{Hunks: []review.Hunk{first}},
		{Hunks: []review.Hunk{second}},
	}}
	want := []string{"first()", "Two facts. One preview.", "first()"}
	if got := contexts(r); !slices.Equal(got, want) {
		t.Fatalf("contexts %q, want %q", got, want)
	}
}

// TestGroupedContext checks that a group contributes one ranked context across multiple hunks.
func TestGroupedContext(t *testing.T) {
	const patch = `--- a/code.js
+++ b/code.js
@@ -1,2 +1,2 @@
 context
-before()
+after()
@@ -10 +10 @@
-x()
+y()
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	r := review.Review{Files: files}
	open := contexts(r)
	for _, h := range files[0].Hunks {
		h.Blocks[0].Replacement = "update()"
	}
	split := contexts(r)
	if len(open) != 0 || !slices.Equal(split, []string{"update()", "update()"}) {
		t.Fatalf("open %q, split %q", open, split)
	}
	files[0].Hunks[0].Group = &review.Group{Count: 2, Replacement: "update ( )"}
	if got := contexts(r); !slices.Equal(got, []string{"update ( )"}) {
		t.Fatalf("unexpected group %q", got)
	}
}

// TestDocumentedTypePreview compares a comment-stripped copy and its reference over identical source.
func TestDocumentedTypePreview(t *testing.T) {
	const reference = "testdata/details-reference.crumb.diff"
	const copyPath = "testdata/details-copy.crumb.diff"
	cases, err := loadCases([]string{reference})
	if err != nil {
		t.Fatal(err)
	}
	check := func(path string) error {
		t.Helper()
		data, err := readDiff(path)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := cases[0].candidate(data)
		if err != nil {
			t.Fatal(err)
		}
		return checkSavings(candidate)
	}
	if err := check(reference); err != nil {
		t.Fatal(err)
	}
	if err := check(copyPath); err == nil || !strings.Contains(err.Error(), "usage.go") || !strings.Contains(err.Error(), "25%") {
		t.Fatalf("expected the near-copy to fail the size check, got %v", err)
	}
}

// TestWeightsAndAccounting checks weight validation and when missing usage prevents scoring.
func TestWeightsAndAccounting(t *testing.T) {
	for _, raw := range []string{"1,2", "0,0,0,0,0", "-1,2,3,4,5", "0,NaN,2,3,4", "1,1,1,1,Inf"} {
		if _, err := parseWeights(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	w, err := parseWeights("40,20,20,10,10")
	if err != nil {
		t.Fatal(err)
	}
	s := scoring{Weights: w, TimeMS: 100, Tokens: 300}
	q := Quality{1, 1, 1}
	u := usage.Totals{Turns: 2, Input: 200, Output: 100}
	if n := s.score(q, 100, u, nil); n == nil || math.Abs(*n-.9) > 1e-9 {
		t.Fatalf("wrong weighted score: %v", n)
	}
	u.Incomplete = true
	if s.score(q, 100, u, nil) != nil {
		t.Fatal("counted missing tokens as free")
	}
	s.Weights = [5]float64{1}
	if n := s.score(q, 100, u, nil); n == nil || *n != 1 {
		t.Fatal("quality-only score needs no usage")
	}
}

// TestExtremeTargets checks half credit without overflowing very large finite measurements.
func TestExtremeTargets(t *testing.T) {
	for _, n := range []float64{math.SmallestNonzeroFloat64, 1, math.MaxFloat64} {
		if credit, ok := targetCredit(n, n); !ok || credit != .5 {
			t.Fatalf("credit at target %g was %g", n, credit)
		}
	}
	if credit, ok := targetCredit(math.MaxFloat64/2, math.MaxFloat64); !ok || credit != 1.0/3 {
		t.Fatalf("expected one third credit, got %g", credit)
	}
}

// TestRelativeWeightsAndCostUnits checks normalization and the choice of token or USD targets.
func TestRelativeWeightsAndCostUnits(t *testing.T) {
	w, err := parseWeights("1,2,3,4,5")
	if err != nil {
		t.Fatal(err)
	}
	s := scoring{Weights: w, TimeMS: 10000, Tokens: 10000}
	q := Quality{Similarity: .9, Precision: .6, Recall: .3}
	u := usage.Totals{Turns: 2, Input: 9000, Cached: 6000, Written: 2000, Output: 1000, Reasoning: 500}
	usd := .018
	// Quality contributes 3/15 and speed 1/15. Prices alone leave token scoring enabled.
	if got := s.score(q, 30000, u, &usd); got == nil || math.Abs(*got-6.5/15) > 1e-14 {
		t.Fatalf("expected half the token points, got %v", got)
	}
	s.USD = .002
	if got := s.score(q, 30000, u, &usd); got == nil || math.Abs(*got-4.5/15) > 1e-14 {
		t.Fatalf("expected one tenth of the USD points, got %v", got)
	}
	if s.score(q, 30000, u, nil) != nil {
		t.Fatal("missing USD estimate fell back to token scoring")
	}
	for _, bad := range []usage.Totals{{}, {Turns: 1, Failed: true}, {Turns: 1, Incomplete: true}} {
		if s.score(q, 30000, bad, &usd) != nil {
			t.Fatal("scored invalid usage")
		}
	}
}

// TestExampleChoices verifies that alternative previews share one patch while preserving distinct reference texts.
func TestExampleChoices(t *testing.T) {
	t.Chdir("../..")
	choices := []string{
		"examples/a-outline.crumb.diff",
		"examples/ground-truth/b-steps.crumb.diff",
		"examples/c-guards.crumb.diff",
		"examples/d-contract.crumb.diff",
	}
	cases, err := loadCases(choices)
	if err != nil || len(cases) != 1 || len(cases[0].references) != 4 {
		t.Fatalf("examples must share one patch: %v", err)
	}
	seen := make(map[string]bool)
	for _, ref := range cases[0].references {
		if seen[ref.want] || ref.question != summaryTask+string(cases[0].patch) {
			t.Fatal("unexpected reference or question")
		}
		seen[ref.want] = true
	}
	if review.IsArtifact(cases[0].patch) {
		t.Fatal("leaked annotations to generator")
	}
}

// TestCandidateComparison checks a perfect match and rejection of a different patch.
func TestCandidateComparison(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	reference := filepath.Join(root, "examples/ground-truth/b-steps.crumb.diff")
	judge, _ := perfectJudge(t, reference)
	isolateSettings(t)
	writeSettings(t, "CRUMB_BASE_URL="+judge.URL+"/v1/responses\n"+
		"CRUMB_API_KEY=synthetic-judge\nCRUMB_JUDGE_MODEL=grader\nCRUMB_EVAL_ROUNDS=unused\n")
	args := []string{"-candidate", reference, reference}
	var output strings.Builder
	if err := evaluate(t.Context(), args, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "similarity 1.000  precision 1.000  recall 1.000") {
		t.Fatalf("self comparison: %s", output.String())
	}
	args = []string{"-candidate", filepath.Join(root, "cmd/crumb/testdata/search.crumb.diff"), reference}
	if err := evaluate(t.Context(), args, &output); err == nil {
		t.Fatal("accepted unrelated patch")
	}
}

// TestPriceBreaksOutCacheWrites checks that cache writes replace the ordinary input charge.
func TestPriceBreaksOutCacheWrites(t *testing.T) {
	prices := map[string]rates{}
	if err := setPrice(prices, "demo=2,0.1,8,2.5"); err != nil {
		t.Fatal(err)
	}
	p := point{}
	p.Model = "demo"
	p.Usage = usage.Totals{Turns: 1, Input: 1000, Output: 10, Cached: 600, Written: 300}
	p.measure(prices)
	if p.USD == nil || math.Abs(*p.USD-0.00109) > 1e-10 {
		t.Fatalf("cache writes should replace the input price: %v", p.USD)
	}
}
