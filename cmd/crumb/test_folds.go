package main

import (
	"context"
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// testCaseSpan marks a complete test that can be folded locally.
type testCaseSpan struct {
	first   int    // Zero-based source row where the test starts.
	last    int    // Final source row of the test, inclusive.
	preview string // Test signature or name with the body elided.
}

// foldTests replaces complete test bodies with local previews while retaining their original
// rows.
func foldTests(ctx context.Context, f review.File, git bool) {
	if !strings.HasSuffix(f.Path(), ".go") && grammars.DetectLanguage(f.Name()) == nil {
		return
	}
	cases := fileTestCases(ctx, f, git)
	for i := range f.Hunks {
		h := &f.Hunks[i]
		rows := h.Blocks[0].Lines
		labels := make([]string, len(rows))
		for side, suite := range cases {
			suite.label(ctx, f.Path(), rows, side == 1, labels)
		}
		h.Blocks = testBlocks(f.Path(), rows, labels)
	}
}

// testSuite holds known test ranges for one side of the patch.
type testSuite struct {
	whole bool           // Whether the complete source matched the diff.
	spans []testCaseSpan // Detected tests in file coordinates.
}

// fileTestCases parses matching complete snapshots once for all hunks of the file.
func fileTestCases(ctx context.Context, f review.File, git bool) [2]testSuite {
	var cases [2]testSuite
	if git && f.OldPath != "" && f.NewPath != "" {
		// A large test suite may have many small hunks. Match and parse
		// each complete source just once, then project cases onto each hunk.
		var rows []review.Line
		for _, h := range f.Hunks {
			rows = append(rows, h.Blocks[0].Lines...)
		}
		for side, blob := range syntaxBlobs(ctx, f) {
			if matchingSource(blob, rows, side == 1) != nil {
				cases[side].whole = true
				cases[side].spans = caseSpans(ctx, f.Path(), blob)
			}
		}
	}
	return cases
}

// label maps recognized tests back to changed rows, falling back to hunk-local parsing.
func (suite testSuite) label(ctx context.Context, name string, rows []review.Line, old bool, labels []string) {
	spans := suite.spans
	lines, positions := suite.project(rows, old)
	if len(positions) == 0 {
		return
	}
	start := 0
	if suite.whole {
		start = rows[positions[0]].Number(old) - 1
	} else {
		spans = caseSpans(ctx, name, strings.Join(lines, "\n")+"\n")
	}
	for _, span := range spans {
		for k := max(0, span.first-start); k <= min(len(positions)-1, span.last-start); k++ {
			index := positions[k]
			if labels[index] == "" {
				labels[index] = span.preview
			}
		}
	}
}

// project selects the rows for one side and collects text when there is no full snapshot.
func (suite testSuite) project(rows []review.Line, old bool) ([]string, []int) {
	var lines []string
	var positions []int
	for j, row := range rows {
		if row.Number(old) > 0 {
			if !suite.whole {
				lines = append(lines, row.Text)
			}
			positions = append(positions, j)
		}
	}
	return lines, positions
}

// testBlocks folds useful test labels and merges adjacent rows left open.
func testBlocks(path string, rows []review.Line, labels []string) []review.Block {
	var blocks []review.Block
	for at := 0; at < len(rows); {
		end := at + 1
		for end < len(rows) && labels[end] == labels[at] {
			end++
		}
		block := review.Block{Lines: rows[at:end]}
		if labels[at] != "" && compression.SavesSpace(compression.SourceSize(path, block.Lines), labels[at]) {
			block.Replacement = labels[at]
		}
		if n := len(blocks); block.Replacement == "" && n > 0 && !blocks[n-1].Folded() {
			prev := &blocks[n-1]
			prev.Lines = rows[at-len(prev.Lines) : end]
		} else {
			blocks = append(blocks, block)
		}
		at = end
	}
	return blocks
}

var goCase = regexp.MustCompile(`^(Test|Benchmark|Fuzz|Example)([^a-z]|$)`)
var caseCall = regexp.MustCompile(`^(?:(?:Deno|Bun)\.)?(?:test|it|specify)(?:\.(?:only|skip|todo|concurrent|each))*\s*\(`)

// caseSpans returns the inclusive row ranges and previews of recognized test cases.
func caseSpans(ctx context.Context, name, source string) []testCaseSpan {
	if strings.HasSuffix(name, ".go") {
		return goCaseSpans(source)
	}
	entry := grammars.DetectLanguage(path.Base(name))
	if entry == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data := []byte(source)
	tree, err := entry.ParseStrict(ctx, data)
	if tree == nil {
		return nil
	}
	defer tree.Release()
	if err != nil || tree.RootNode().HasErrorOrMissing() {
		return nil
	}
	suite := testSyntax{language: tree.Language(), name: entry.Name, data: data, source: source}
	suite.visit(tree.RootNode())
	return suite.spans
}

// goCaseSpans locates Go tests, benchmarks, fuzz targets and examples with complete bodies.
func goCaseSpans(source string) []testCaseSpan {
	var spans []testCaseSpan
	file, fs, offset := parseGoFragment(source)
	if file == nil {
		return nil
	}
	lines := strings.Split(source, "\n")
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || !goCase.MatchString(fn.Name.Name) || fn.Name.Name == "TestMain" {
			continue
		}
		if span, ok := goCaseSpan(fn, fs, offset, lines); ok {
			spans = append(spans, span)
		}
	}
	return spans
}

// goCaseSpan preserves the test signature including its opening brace.
func goCaseSpan(fn *ast.FuncDecl, fs *token.FileSet, offset int, lines []string) (testCaseSpan, bool) {
	first := fs.PositionFor(fn.Pos(), false).Line - offset - 1
	last := fs.PositionFor(fn.End(), false).Line - offset - 1
	if first < 0 || last <= first {
		return testCaseSpan{}, false
	}
	brace := fs.PositionFor(fn.Body.Lbrace, false)
	signatureEnd := brace.Line - offset - 1
	if last >= len(lines) || signatureEnd < first || brace.Column > len(lines[signatureEnd]) {
		return testCaseSpan{}, false
	}
	signature := strings.Join(lines[first:signatureEnd], " ") + " " + lines[signatureEnd][:brace.Column]
	preview := review.Indent(lines[first]) + strings.Join(strings.Fields(signature), " ") + " /* … */ }"
	return testCaseSpan{first, last, preview}, true
}

// testSyntax collects recognized tests from a single parsed source fragment.
type testSyntax struct {
	language *gotreesitter.Language // Grammar used by the parser.
	name     string                 // Language name for framework-specific test forms.
	data     []byte                 // Input bytes for node text.
	source   string                 // Original text for slicing signatures and indentation.
	spans    []testCaseSpan         // Discovered tests in source order.
}

// visit finds named tests and callback tests without separately folding their nested bodies.
func (s *testSyntax) visit(n *gotreesitter.Node) {
	lang, source := s.language, s.source
	kind := n.Type(lang)
	first, last := int(n.StartPoint().Row), int(n.EndPoint().Row)
	if last <= first {
		return
	}
	var preview string
	switch kind {
	case "function_definition", "method_declaration", "function_item", "function_declaration":
		preview = s.functionPreview(n)
	case "expression_statement":
		if caseCall.MatchString(n.Text(s.data)) {
			var valid bool
			preview, valid = s.callbackPreview(n)
			if !valid {
				return
			}
		}
	}
	if preview != "" {
		indent := strings.LastIndexByte(source[:n.StartByte()], '\n') + 1
		prefix := source[indent:n.StartByte()]
		if strings.TrimSpace(prefix) == "" {
			s.spans = append(s.spans, testCaseSpan{first, last, prefix + strings.TrimSpace(preview)})
		}
		return
	}
	for i := range n.NamedChildCount() {
		s.visit(n.NamedChild(i))
	}
}

// functionPreview recognizes language-specific test signatures and annotations.
func (s *testSyntax) functionPreview(n *gotreesitter.Node) string {
	lang := s.language
	body, id := n.ChildByFieldName("body", lang), n.ChildByFieldName("name", lang)
	if body == nil || id == nil {
		return ""
	}
	head := s.source[n.StartByte():body.StartByte()]
	label := id.Text(s.data)
	switch {
	case s.name == "python" && strings.HasPrefix(label, "test"):
		return strings.TrimSpace(head) + " ..."
	case s.name == "rust":
		prefix := strings.TrimSpace(s.source[:n.StartByte()])
		if strings.HasSuffix(prefix, "#[test]") || strings.HasSuffix(prefix, "::test]") {
			return head + "{ /* … */ }"
		}
	case annotatedTest(head) || strings.HasPrefix(label, "test"):
		return head + "{ /* … */ }"
	}
	return ""
}

// annotatedTest recognizes Java and .NET test attributes in a function header.
func annotatedTest(head string) bool {
	return strings.Contains(head, "@Test") || strings.Contains(head, "[Test") ||
		strings.Contains(head, "[Fact") || strings.Contains(head, "[Theory")
}

// callbackPreview elides the body of a test callback and reports whether the call is well formed.
func (s *testSyntax) callbackPreview(n *gotreesitter.Node) (string, bool) {
	lang, source := s.language, s.source
	call := n.NamedChild(0)
	if call == nil {
		return "", false
	}
	args := call.ChildByFieldName("arguments", lang)
	if args == nil {
		return "", false
	}
	for i := range args.NamedChildCount() {
		cb := args.NamedChild(i)
		if body := cb.ChildByFieldName("body", lang); body != nil && body.Type(lang) == "statement_block" {
			return source[n.StartByte():body.StartByte()] + "{ /* … */ }" + source[body.EndByte():n.EndByte()], true
		}
	}
	return "", true
}
