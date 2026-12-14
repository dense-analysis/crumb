package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// newGoReviewFile builds a review fixture from a newly added Go source file.
func newGoReviewFile(t *testing.T, source string) review.File {
	t.Helper()
	source = strings.TrimSuffix(source, "\n")
	lines := strings.Split(source, "\n")
	patch := fmt.Sprintf("diff --git a/packed.go b/packed.go\n--- /dev/null\n+++ b/packed.go\n@@ -0,0 +1,%d @@\n+%s\n",
		len(lines), strings.Join(lines, "\n+"))
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	return files[0]
}

// TestAgentRepairsHiddenSharedGoConstant checks that a repair restores a constant needed outside
// its fold.
func TestAgentRepairsHiddenSharedGoConstant(t *testing.T) {
	file := newGoReviewFile(t, `package review

const maxAnnotationSize = 1 << 20
var packedDecoder = mustDecoderWithOptions(decoderLimits{maxDepth: 16, maxSize: maxAnnotationSize, maxPairs: 64})

func encode(h any) []byte {
	return encodeAnnotation(h, encodingOptions{maxSize: maxAnnotationSize, minCompressionSize: 96, compression: bestSpeed, encoding: rawURL})
}`)
	rows := file.Hunks[0].Blocks[0].Lines
	bindings, _ := indexSource(file)
	declarations, inputs := bindingHints(bindings, rows[5:])
	if len(declarations) != 0 || !slices.Equal(inputs, []string{"maxAnnotationSize"}) {
		t.Fatalf("incorrect consumer hints: %v, %v", declarations, inputs)
	}
	source := &foldSyntax{path: file.Path(), lines: rows}
	agent := newCoverageAgent([]part{
		{ID: 1, Path: file.Path(), lines: rows[2:5], bindings: bindings, syntax: source},
		{ID: 2, Path: file.Path(), lines: rows[5:], bindings: bindings, syntax: source},
	})
	feedback := agent.proposal(`{"parts":[
		{"id":1,"blocks":[{"end":3,"replacement":"var packedDecoder = strictCBORDecoder(16, 1 << 20, 64)"}]},
		{"id":2,"blocks":[{"end":3,
			"replacement": "func encode(h any) []byte {\n\treturn encodeBoundedCBORWithOptionalDeflate(h, maxAnnotationSize, 96)\n}"
		}]}
	]}`)
	if !strings.Contains(feedback, "part 1: the draft hid declarations") || !strings.Contains(feedback, "maxAnnotationSize") {
		t.Fatalf("missing targeted binding feedback: %q", feedback)
	}
	result := agent.result()
	if result.Parts[0].Blocks[0].Replacement != "" || result.Parts[1].Blocks[0].Replacement == "" {
		t.Fatal("unsafe declaration fold should stay open and its consumer should be retained")
	}
	feedback = agent.proposal(`{"parts":[
		{"id":1,"blocks":[{"end":3,
			"replacement": "const maxAnnotationSize = 1 << 20\nvar packedDecoder = strictCBORDecoder(16, maxAnnotationSize, 64)"
		}]}
	]}`)
	if feedback != "" {
		t.Fatalf("valid repair rejected: %s", feedback)
	}
	result = agent.result()
	if !strings.HasPrefix(result.Parts[0].Blocks[0].Replacement, "const maxAnnotationSize") ||
		!strings.Contains(result.Parts[1].Blocks[0].Replacement, ", maxAnnotationSize,") {
		t.Fatal("the repaired declaration and retained consumer must share the same name")
	}
}

// TestScriptFoldsKeepSharedOutputs verifies that script previews retain outputs consumed by later
// statements.
func TestScriptFoldsKeepSharedOutputs(t *testing.T) {
	// Check that script previews preserve names used outside the fold.
	for _, test := range []struct {
		path   string // Filename selecting the script grammar.
		source string // Script containing a shared output.
		bad    string // Preview that loses a required binding.
		good   string // Preview that preserves the binding.
	}{
		{"search.tsx", `function Search() {
  const [query, setQuery] = useState("");
  const {data: rows, loading} = useResults(query);
  return <List rows={rows} search={setQuery} loading={loading} />;
}`, `const [query, rows, loading] = searchHooks();`, `const [setQuery, rows, loading] = searchHooks();`},
		{"search.js", `function search() {
  const setQuery = connect();
  const {rows, loading} = results();
  return {setQuery, rows, loading};
}`, `const {rows, loading} = results(setQuery);`, `const {setQuery, rows, loading} = searchState();`},
		{"search.py", `def search():
    setQuery, rows = connect()
    loading = pending(rows)
    return render(setQuery, rows, loading)`, `rows, loading = search_state(setQuery)`, `setQuery, rows, loading = search_state()`},
	} {
		t.Run(test.path, func(t *testing.T) {
			source := syntaxFixture(test.path, test.source)
			hunk := review.Hunk{Blocks: []review.Block{{Lines: source.lines}}}
			file := review.File{NewPath: test.path, Hunks: []review.Hunk{hunk}}
			bindings, _ := indexSource(file)
			rows := source.lines[1:3]
			if got := missingBindings(test.path, bindings, rows, test.bad); !slices.Equal(got, []string{"setQuery"}) {
				t.Fatalf("expected missing setQuery, got %v; bindings: %+v", got, bindings)
			}
			if got := missingBindings(test.path, bindings, rows, test.good); len(got) != 0 {
				t.Fatalf("destructured outputs were rejected: %v", got)
			}
		})
	}
}

// TestScriptBindingsIgnoreShadowedNamesAndPropertyKeys checks that unrelated identifiers do not
// become dependencies.
func TestScriptBindingsIgnoreShadowedNamesAndPropertyKeys(t *testing.T) {
	const source = `const query = initial();
function byKey(query: string) { return query; }
function inner() { const query = innerQuery(); return query; }
const copy = state.query;`
	bindings := parserForBindings("search.ts").index(source, nil, nil, nil)
	if len(bindings) != 3 || len(bindings[0].uses) != 0 || len(bindings[1].uses) != 1 {
		t.Fatalf("unexpected binding references: %+v", bindings)
	}
}

// TestSharedLocalBindingsRespectGoScope checks that a local use is attributed to the correct
// declaration.
func TestSharedLocalBindingsRespectGoScope(t *testing.T) {
	file := newGoReviewFile(t, `package review
func first() {
	n, err := lookup()
	consume(n, err)
}
func second() {
	n := 7
	consume(n)
}`)
	rows := file.Hunks[0].Blocks[0].Lines
	bindings, _ := indexSource(file)
	if got := missingBindings(file.Path(), bindings, rows[2:3], "lookup()"); !slices.Equal(got, []string{"n", "err"}) {
		t.Fatalf("lost multi-value assignment outputs: %v", got)
	}
	if got := missingBindings(file.Path(), bindings, rows[2:3], "n, err := lookup()"); len(got) != 0 {
		t.Fatalf("named multi-value assignment rejected: %v", got)
	}
	const nested = `{
 n, err := lookup()
 consume(n, err)
}`
	if got := missingBindings(file.Path(), bindings, rows[2:3], nested); !slices.Equal(got, []string{"n", "err"}) {
		t.Fatalf("accepted declarations scoped inside a nested block: %v", got)
	}
	if got := missingBindings(file.Path(), bindings, rows[2:4], "resolveAndConsume()"); len(got) != 0 {
		t.Fatalf("independent function caused a false shared binding: %v", got)
	}
}

// TestGoWindowsPreferCompleteDeclarations checks that window boundaries preserve whole Go
// declarations when possible.
func TestGoWindowsPreferCompleteDeclarations(t *testing.T) {
	prepare := "func prepare() {\n" + strings.Repeat("\tprepareNext()\n", 30) + "}\n"
	encode := "func encode() {\n" + strings.Repeat("\tencodeNext()\n", 42) + "}"
	file := newGoReviewFile(t, "package example\n"+prepare+"\n"+encode)
	rows := file.Hunks[0].Blocks[0].Lines
	_, boundaries := indexSource(file)
	end := partBoundary(rows, 64, boundaries)
	if rows[end].Text != "func encode() {" {
		t.Fatalf("window splits a function at row %d: %q", end+1, rows[end].Text)
	}
}

// TestSummarizePassesSameFilePreviewsToNextBatch checks that later batches receive context from
// earlier previews.
func TestSummarizePassesSameFilePreviewsToNextBatch(t *testing.T) {
	var patch strings.Builder
	patch.WriteString("diff --git a/theme.ts b/theme.ts\n--- a/theme.ts\n+++ b/theme.ts\n")
	for i := range 9 {
		fmt.Fprintf(&patch, "@@ -%d +%d @@\n-oldValue()\n+loadThemeForSelectedUser()\n", i*10+1, i*10+1)
	}
	files, err := review.ParseDiff([]byte(patch.String()))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := themePreviewServer(t, &calls)
	defer server.Close()
	client := testClient(t, server.URL, "test")
	if notice, err := summarize(context.Background(), client, files); err != nil || notice != "" || calls.Load() != 2 {
		t.Fatalf("expected two fully folded batches: %q (%v), %d calls", notice, err, calls.Load())
	}
}

// themePreviewServer checks the context of a second batch and supplies numbered previews.
func themePreviewServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		if _, ok := readInitialChat(t, r, &parts); !ok || len(parts) == 0 {
			t.Error("invalid batch request")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if call := calls.Add(1); call == 2 {
			if want := []string{"loadTheme6()", "loadTheme7()", "loadTheme8()"}; !slices.Equal(parts[0].EarlierPreviews, want) {
				t.Errorf("second batch saw %v, want %v", parts[0].EarlierPreviews, want)
			}
		}
		response := completion{}
		for _, p := range parts {
			block := modelBlock{End: p.RowCount, Preview: review.Preview{Replacement: fmt.Sprintf("loadTheme%d()", p.ID)}}
			response.Parts = append(response.Parts, modelPart{ID: p.ID, Blocks: []modelBlock{block}})
		}
		writeChatJSON(w, response)
	}))
}

// TestSnapshotBindings checks source positions and uses outside the changed hunk in both parsers.
func TestSnapshotBindings(t *testing.T) {
	for _, tc := range []struct {
		path   string // Filename selecting a parser.
		source string // Complete matched source without a final newline.
		line   int    // One-based declaration position.
	}{
		{"count.go", "package sample\nconst limit = 42\nvar total = limit", 2},
		{"count.ts", "const limit = 42;\nconst total = limit;", 1},
		{"count.py", "limit = 42\ntotal = limit", 1},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rows := []review.Line{{New: tc.line, Text: strings.Split(tc.source, "\n")[tc.line-1]}}
			block := review.Block{Lines: rows}
			hunk := review.Hunk{Blocks: []review.Block{block}}
			plan := filePlan{
				file:  review.File{NewPath: tc.path, Hunks: []review.Hunk{hunk}},
				blobs: [2]string{tc.source, ""},
			}
			declared, ends := plan.sourceForBindings()
			if len(declared) != 2 || !ends[tc.line] || !ends[tc.line+1] {
				t.Fatalf("incomplete source index: %+v, %v", declared, ends)
			}
			if declared[0].line != tc.line || !slices.Equal(declared[0].uses, []int{tc.line + 1}) {
				t.Fatalf("incorrect reference: %+v", declared[0])
			}
			plan.blobs[0] = "other = 1\nother = 2"
			partial, _ := plan.sourceForBindings()
			if len(partial) != 1 || partial[0].name != "limit" || len(partial[0].uses) != 0 {
				t.Fatalf("stale snapshot supplied a reference: %+v", partial)
			}
		})
	}
}

// TestResolveNames links unique top-level declarations while leaving local and ambiguous uses alone.
func TestResolveNames(t *testing.T) {
	bindings := []binding{
		{name: "unique", topLevel: true},
		{name: "local"},
		{name: "ambiguous", topLevel: true},
		{name: "ambiguous", topLevel: true},
	}
	resolveNames(bindings, map[string][]int{"unique": {20}, "local": {21}, "ambiguous": {22}})
	if !slices.Equal(bindings[0].uses, []int{20}) {
		t.Fatal("lost unique declaration")
	}
	for _, b := range bindings[1:] {
		if len(b.uses) > 0 {
			t.Errorf("guessed a use for %s", b.name)
		}
	}
}

// TestGoPreviewScope limits the short declaration equivalence to local Go variables.
func TestGoPreviewScope(t *testing.T) {
	check := goBindingParser{}.preview("value := lookup()")
	if !check(binding{name: "value", kind: "var"}) {
		t.Fatal("local declaration was not recognized")
	}
	if check(binding{name: "value", kind: "var", topLevel: true}) {
		t.Fatal("short declaration cannot replace a package variable")
	}
	if parserForBindings("script.unknown") != nil {
		t.Fatal("unrecognized files should skip binding analysis")
	}
}

// BenchmarkBindingSnapshot measures binding analysis for a one-line hunk in a larger matched file.
func BenchmarkBindingSnapshot(b *testing.B) {
	var source strings.Builder
	source.WriteString("package sample\n")
	for i := range 1500 {
		fmt.Fprintf(&source, "const value%d = %d\nvar derived%d = value%d + 1\n", i, i, i, i)
	}
	line := review.Line{New: 1, Text: "package sample"}
	block := review.Block{Lines: []review.Line{line}}
	hunk := review.Hunk{Blocks: []review.Block{block}}
	plan := filePlan{
		file:  review.File{NewPath: "a.go", Hunks: []review.Hunk{hunk}},
		blobs: [2]string{source.String(), ""},
	}
	b.ReportAllocs()
	for b.Loop() {
		bindings, boundaries := plan.sourceForBindings()
		if len(bindings) != 3000 || len(boundaries) != 3000 {
			b.Fatal("incomplete binding index")
		}
	}
}
