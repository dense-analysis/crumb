package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"strings"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/dependency"
	"github.com/dense-analysis/crumb/internal/review"
)

// metadataFile identifies configuration and dependency files excluded from model requests.
func metadataFile(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
	base := path.Base(name)
	switch base {
	case ".gitignore", ".gitattributes", ".golangci.yml", ".golangci.yaml",
		".npmrc", ".pypirc", ".netrc", ".yarnrc", ".yarnrc.yml", "pnpm-workspace.yaml",
		"bun.lockb", "go.work", "poetry.toml", "flake.nix":
		return true
	}
	return isDotenv(name) || strings.HasSuffix(base, ".lock") || strings.HasPrefix(base, ".env.") ||
		dependency.Detect(base) != ""
}

var testPath = regexp.MustCompile(
	`(?i)(^|/)(__tests__|tests?|specs?|testdata|fixtures|__fixtures__|__snapshots__)/` +
		`|(^|/)(test_[^/]*|tests?|conftest|spec_helper)\.[^/]+$` +
		`|[._-](tests?|specs?)\.[^/]+$|\.snap$`,
)
var suiteName = regexp.MustCompile(`(Test(s|Case)?|Spec|IT)\.(java|kt|scala|cs|php|swift|cpp|cc|h)$`)
var embeddedTests = regexp.MustCompile(`(?m)^\s*#\[\s*(cfg\s*\(\s*test\s*\)|(?:\w+::)?test)\s*\]`)

// testFile recognizes test suites and fixture paths that should stay local.
func testFile(name string) bool {
	name = strings.ReplaceAll(name, `\`, "/")
	return testPath.MatchString(name) || suiteName.MatchString(name)
}

// recordFile recognizes review artifacts and evaluation histories handled locally.
func recordFile(name string) bool {
	name = strings.ReplaceAll(name, `\`, "/")
	return strings.HasSuffix(name, ".crumb.diff") ||
		strings.HasPrefix(name, "evals/") && path.Base(name) == "history.jsonl"
}

// Return only files with work for the model. The hunk slices still point at
// the original review. Locally handled files never enter a batch or tool.
func modelFiles(ctx context.Context, files []review.File, git bool) []review.File {
	var result []review.File
	for _, f := range files {
		if len(f.Hunks) == 0 || f.IsPrompt() {
			continue
		}
		if foldLocalFile(ctx, f, git) {
			continue
		}
		if strings.HasSuffix(f.Path(), ".go") && goAlreadyConcise(f) {
			continue
		}
		result = append(result, f)
	}
	return result
}

// foldLocalFile handles dependency changes, records and tests without a model request.
func foldLocalFile(ctx context.Context, f review.File, git bool) bool {
	if metadataFile(f.OldPath) || metadataFile(f.NewPath) {
		foldDependencies(ctx, f, git)
		return true
	}
	if recordFile(f.OldPath) || recordFile(f.NewPath) {
		if recordFile(f.Path()) {
			foldRecords(f)
		}
		return true
	}
	if testFile(f.OldPath) || testFile(f.NewPath) || inlineTests(f) {
		foldTests(ctx, f, git)
		return true
	}
	return false
}

// foldDependencies uses verified Git snapshots to resolve scopes outside partial hunks.
func foldDependencies(ctx context.Context, f review.File, git bool) {
	format := dependency.Detect(f.Path())
	if format == "" || f.OldPath != "" && dependency.Detect(f.OldPath) != format {
		return
	}
	var sources [2][]string
	if git && format.NeedsContext() && f.OldPath != "" && f.NewPath != "" {
		var rows []review.Line
		for _, h := range f.Hunks {
			rows = append(rows, h.Blocks[0].Lines...)
		}
		for side, blob := range syntaxBlobs(ctx, f) {
			sources[side] = matchingSource(blob, rows, side == 1)
		}
	}
	format.Fold(f, sources)
}

// goAlreadyConcise recognizes patches limited to imports, structs and short new functions.
// A new file of short accessors has little to shorten once its signatures
// stay open. Preserve review of small edits to existing functions.
func goAlreadyConcise(f review.File) bool {
	for _, h := range f.Hunks {
		for _, old := range []bool{true, false} {
			text := review.Source(h.Blocks[0].Lines, old)
			if text != "" && !conciseGoSource(text, f.OldPath == "") {
				return false
			}
		}
	}
	return true
}

// conciseGoSource accepts structural declarations and short functions in newly added files.
func conciseGoSource(source string, newFile bool) bool {
	file, fset, offset := parseGoFragment(source)
	if file == nil || offset > 1 || len(file.Decls) == 0 {
		return false
	}
	for _, decl := range file.Decls {
		if !conciseGoDeclaration(decl, fset, source, newFile && offset == 0) {
			return false
		}
	}
	return true
}

// conciseGoDeclaration leaves structural declarations and eligible short functions visible.
func conciseGoDeclaration(decl ast.Decl, fset *token.FileSet, source string, allowFunctions bool) bool {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return allowFunctions && shortGoFunction(d, fset, source)
	case *ast.GenDecl:
		return structuralDeclaration(d)
	}
	return false
}

// shortGoFunction checks the body size without counting a long signature.
func shortGoFunction(fn *ast.FuncDecl, fset *token.FileSet, source string) bool {
	if fn.Body == nil {
		return false
	}
	first := fset.PositionFor(fn.Body.Lbrace, false).Offset + 1
	last := fset.PositionFor(fn.Body.Rbrace, false).Offset
	return compression.Size(source[first:last]) <= 48
}

// structuralDeclaration recognizes Go imports and declarations containing only struct types.
func structuralDeclaration(g *ast.GenDecl) bool {
	if g.Tok == token.IMPORT {
		return true
	}
	if g.Tok != token.TYPE {
		return false
	}
	for _, spec := range g.Specs {
		if _, ok := spec.(*ast.TypeSpec).Type.(*ast.StructType); !ok {
			return false
		}
	}
	return true
}

// inlineTests reports whether a Rust patch contains embedded test attributes.
func inlineTests(f review.File) bool {
	if !strings.HasSuffix(f.Path(), ".rs") {
		return false
	}
	for _, h := range f.Hunks {
		for _, r := range h.Blocks[0].Lines {
			if embeddedTests.MatchString(r.Text) {
				return true
			}
		}
	}
	return false
}

// foldRecords replaces recognized history or artifact rows with local count previews.
// Never submit serialized reviews (which may contain arbitrary diffs) or
// the evaluator's machine-generated observations to the model.
func foldRecords(f review.File) {
	for i := range f.Hunks {
		block := &f.Hunks[i].Blocks[0]
		core := review.FoldCore(block.Lines, true, true)
		var preview string
		if f.Name() == "history.jsonl" {
			preview = historyPreview(core)
		} else {
			preview = artifactPreview(core, f.Name())
		}
		if preview != "" && compression.SavesSpace(compression.SourceSize("", core), preview) {
			block.Replacement = review.FoldIndent(core, review.DeletionFold(core)) + preview
		}
	}
}

// historyPreview counts evaluation outcomes only when every selected row is a complete record.
func historyPreview(core []review.Line) string {
	old := review.DeletionFold(core)
	count, failures := 0, 0
	for _, row := range core {
		if !row.OnSide(old) {
			continue
		}
		// Read the fields needed to count evaluation outcomes locally.
		var r struct {
			Model  string // Model ID identifying an evaluation record.
			Status string // Outcome used to count failed reviews.
		}
		if json.Unmarshal([]byte(row.Text), &r) != nil || r.Model == "" || r.Status == "" {
			return ""
		}
		if r.Status == "failed" {
			failures++
		}
		count++
	}
	if count == 0 {
		return ""
	}
	return fmt.Sprintf(`{"reviews":%d,"failed":%d}`, count, failures)
}

// artifactPreview summarizes a nested review only after decoding and verifying the artifact.
func artifactPreview(core []review.Line, name string) string {
	data := review.Artifact(review.Source(core, review.DeletionFold(core)))
	if !review.IsArtifact(data) {
		return ""
	}
	nested, _, err := review.ReadArtifact(data, name)
	if err != nil {
		return ""
	}
	return artifactCounts(nested)
}

// artifactCounts describes the number of files and folded sections in a review.
func artifactCounts(nested review.Review) string {
	n := 0
	for _, file := range nested.Files {
		for _, section := range file.Sections() {
			if section.IsBrief {
				n++
			}
		}
	}
	files := len(nested.Files)
	return fmt.Sprintf("# CRUMB review · %d %s · %d %s",
		files, review.Plural(files, "file", "files"), n, review.Plural(n, "fold", "folds"))
}
