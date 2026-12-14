package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
)

// TestCodeCompression exercises the size threshold across source languages.
func TestCodeCompression(t *testing.T) {
	const cache = `class Cache:
    def get(self, key):
        return self.store.get(key)
    def put(self, key, value):
        self.store[key] = value
    def clear(self):
        self.store.clear()`
	const methods = `class Cache:
    def get(self, key): ...
    def put(self, key, value): ...
    def clear(self): ...`

	// Each scenario exercises the minimum saving for one language.
	for _, tc := range []struct {
		name        string // Compression scenario.
		path        string // Filename selecting the language.
		source      string // Original code before folding.
		replacement string // Proposed shorter code.
		fold        bool   // Whether the replacement should be accepted.
	}{
		{"imports", "math.py", "from math import sin, cos, tan", "from math import sin, cos", false},
		{"fields", "user.go", "type User struct {\n Name string\n Age int\n}", "type User struct { Name string; Age int }", false},
		{"class", "user.ts", "class User {\n name: string;\n age: number;\n}", "class User {name:string; age:number}", false},
		{"methods", "cache.py", cache, methods, true},
		{"expanded", "a.js", "run()", "runEvenMore()", false},
		{"boundary", "a.js", "abcdefgh", "abcdef", true},
		{"unicode", "a.py", "éééééééé", "abcdefg", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := syntaxFixture(tc.path, tc.source)
			window := part{ID: 1, Path: tc.path, lines: source.lines, syntax: source}
			a := newCoverageAgent([]part{window})
			block := modelBlock{End: len(source.lines), Preview: review.Preview{Replacement: tc.replacement}}
			proposed := modelPart{ID: 1, Blocks: []modelBlock{block}}
			draft, err := json.Marshal(completion{Parts: []modelPart{proposed}})
			if err != nil {
				t.Fatal(err)
			}
			if feedback := a.proposal(string(draft)); feedback != "" {
				t.Fatalf("unnecessary repair: %s", feedback)
			}
			if b := a.result().Parts[0].Blocks[0]; (b.Replacement != "") != tc.fold {
				t.Fatalf("unexpected fold: %+v", b)
			}
		})
	}
}

// TestSizeUsesOnlyRepresentedSource checks that unrelated context cannot inflate a fold's saving.
func TestSizeUsesOnlyRepresentedSource(t *testing.T) {
	rows := []review.Line{
		{Kind: " ", Text: strings.Repeat("edge", 100)},
		{Kind: "-", Text: strings.Repeat("removed", 100)},
		{Kind: "+", Text: "  newValue()"},
		{Kind: " ", Text: "end"},
	}
	if compression.SourceSize("a.go", rows) != 10 || compression.SourceSize("a.go", rows[:2]) != 700 {
		t.Fatal("other side or visible context affected preview size")
	}
	if compression.SavesSpace(10, "newVal()") || !compression.SavesSpace(10, "value()") {
		t.Fatal("incorrect compression threshold")
	}
}

// TestMarginalFoldsStayOpenWithoutCoverageRepairs verifies that a small saving leaves code
// visible without another turn.
func TestMarginalFoldsStayOpenWithoutCoverageRepairs(t *testing.T) {
	rows := syntaxFixture("a.js", "a()\nb()\nc()\nd()\ne()\nf()\nrunLongOperation()").lines
	a := newCoverageAgent([]part{{ID: 1, lines: rows}})
	const draft = `{"parts":[{"id":1,"blocks":[
  {"end":6,"replacement":"a();b();c();d();e()"},
  {"end":7,"replacement":"run()"}
]}]}`
	if feedback := a.proposal(draft); feedback != "" {
		t.Fatalf("shortening a near-copy should not be requested: %q", feedback)
	}
	b := a.result().Parts[0].Blocks
	if len(b) != 2 || b[0].Replacement != "" || b[1].Replacement != "run()" {
		t.Fatalf("wrong neighbor retained: %+v", b)
	}
}

// TestCompressionAcrossGroups checks the size rule for a preview spanning several hunks.
func TestCompressionAcrossGroups(t *testing.T) {
	parts := []part{
		{ID: 1, Path: "app.py", Whole: true, lines: []review.Line{{Kind: "+", Text: "foo() # first task"}}},
		{ID: 2, Path: "app.py", Whole: true, hunkIndex: 1, lines: []review.Line{{Kind: "+", Text: "bar() # second task"}}},
	}
	for _, text := range []string{"runAll()", "both()"} {
		a := newCoverageAgent(parts)
		feedback := a.proposal(`{"groups":[{"first":1,"last":2,"replacement":"` + text + `"}]}`)
		if feedback != "" || (len(a.result().Groups) == 1) != (text == "both()") {
			t.Fatalf("group %s: %s, %+v", text, feedback, a.result())
		}
		if text == "runAll()" {
			decisions := a.result().decisions()
			for _, p := range parts {
				if blocks := decisions[p.ID]; len(blocks) != 1 || !blocks[0].Keep {
					t.Fatalf("expected part %d to stay open without a coverage gap", p.ID)
				}
			}
		}
	}
}

// TestReusedCodeGroupSavings checks that reused groups meet the same threshold as fresh groups.
func TestReusedCodeGroupSavings(t *testing.T) {
	const patch = "--- a/app.py\n+++ b/app.py\n" +
		"@@ -1 +1 @@\n-old()\n+foo() # first task\n" +
		"@@ -8 +8 @@\n-last()\n+bar() # second task\n"
	for _, preview := range []string{"runAll()", "both()"} {
		old := review.Review{Model: "example", Files: parseFixture(t, patch)}
		old.Files[0].Hunks[0].Group = &review.Group{Count: 2, Replacement: preview}
		files := parseFixture(t, patch)
		pending, reused := reuseHunks(files, old)
		reused.apply()
		if len(pending) != 0 || old.Files[0].Hunks[0].Group.Replacement != preview {
			t.Fatal("reuse scheduled a new request or changed the previous group")
		}
		hunks := files[0].Hunks
		if preview == "both()" {
			if hunks[0].Group == nil || hunks[0].Group.Replacement != preview {
				t.Fatal("lost a compact preview spanning two hunks")
			}
			continue
		}
		for _, h := range hunks {
			if h.Group != nil || h.Blocks[0].Open != review.Kept {
				t.Fatalf("expected both members to stay open, found %+v", h)
			}
		}
	}
}
