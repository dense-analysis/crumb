package main

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/review"

	"github.com/odvcencio/gotreesitter/grammars"
)

// foldSyntax keeps the original source context for validating a hunk's previews.
type foldSyntax struct {
	path  string        // File path used to choose the parser.
	lines []review.Line // Diff rows mapped back to their source positions.
	blobs [2]string     // Optional complete source snapshots, new side first.
	new   syntaxSide    // Parser state for the post-change source.
	old   syntaxSide    // Parser state for the pre-change source.
}

// syntaxSide checks replacements against one side of the diff.
type syntaxSide struct {
	initialized bool              // Whether parser setup has already been attempted.
	rows        []string          // Source lines from a matching snapshot or hunk excerpt.
	positions   map[int]int       // One-based file line numbers mapped to zero-based row indices.
	parse       func(string) bool // Syntax check for the selected language.
	wrapper     sourceWrapper     // Scaffolding that made the original excerpt parse.
	valid       bool              // Whether the original source parsed successfully.
	accepted    []syntaxEdit      // Earlier edits to include when testing further replacements.
}

// syntaxEdit replaces an inclusive range on one side of a hunk.
type syntaxEdit struct {
	first       int    // Zero-based index of the first source row to replace.
	last        int    // Index of the final source row to replace.
	replacement string // Preview code aligned with the original indentation.
}

// syntaxFold pairs a proposed preview with the rows it would hide.
type syntaxFold struct {
	source      *foldSyntax   // Parser state shared with other folds in the hunk.
	rows        []review.Line // Original diff lines covered by the preview.
	replacement string        // Code to validate in place of those lines.
}

// sourceWrapper supplies the missing context for parsing a source fragment.
type sourceWrapper struct {
	prefix string // Synthetic source before the fragment.
	suffix string // Synthetic source after the fragment.
	indent string // Extra indentation applied to each line of the fragment.
}

// wrap returns a fragment with the surrounding source and indentation needed for parsing.
func (w sourceWrapper) wrap(source string) string {
	if w.indent != "" {
		source = w.indent + strings.ReplaceAll(source, "\n", "\n"+w.indent)
	}
	return w.prefix + source + w.suffix
}

// side initializes and caches parser state for the requested side of the patch.
func (s *foldSyntax) side(old bool) *syntaxSide {
	side := &s.new
	if old {
		side = &s.old
	}
	if side.initialized {
		return side
	}
	whole := side.indexRows(s, old)
	if len(side.rows) == 0 {
		return side
	}
	wrappers := side.configureParser(s.path)
	if side.parse == nil {
		return side
	}
	source := strings.Join(side.rows, "\n") + "\n"
	if whole {
		wrappers = nil
	}
	for _, wrapper := range append([]sourceWrapper{{}}, wrappers...) {
		if side.parse(wrapper.wrap(source)) {
			side.wrapper, side.valid = wrapper, true
			break
		}
	}
	return side
}

// indexRows maps file lines to parser rows and reports whether a complete snapshot matched.
func (side *syntaxSide) indexRows(s *foldSyntax, old bool) bool {
	side.initialized = true
	side.positions = make(map[int]int)
	for _, row := range s.lines {
		line := row.Number(old)
		if line != 0 {
			side.positions[line] = len(side.rows)
			side.rows = append(side.rows, row.Text)
		}
	}
	index := 0
	if old {
		index = 1
	}
	whole := matchingSource(s.blobs[index], s.lines, old)
	if whole != nil {
		side.rows = whole
		for i := range whole {
			side.positions[i+1] = i
		}
	}
	return whole != nil
}

// configureParser selects the parser and returns candidate scopes for a partial file.
func (side *syntaxSide) configureParser(path string) []sourceWrapper {
	var wrappers []sourceWrapper
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		side.parse = func(source string) bool {
			_, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
			return err == nil
		}
		wrappers = []sourceWrapper{
			{prefix: "package preview\n"},
			{prefix: "package preview\nfunc _() {\n", suffix: "\n}"},
			{prefix: "package preview\nfunc _() {\n"},
		}
	case ".json":
		side.parse = func(source string) bool { return json.Valid([]byte(source)) }
	default:
		return side.configureGrammar(path)
	}
	return wrappers
}

// configureGrammar selects a tree-sitter grammar from the file path or interpreter line.
func (side *syntaxSide) configureGrammar(path string) []sourceWrapper {
	language := grammars.DetectLanguage(filepath.Base(path))
	if _, startsAtTop := side.positions[1]; language == nil && startsAtTop && strings.HasPrefix(side.rows[0], "#!") {
		language = grammars.DetectLanguageByShebang(side.rows[0])
	}
	if language == nil {
		return nil
	}
	side.parse = func(source string) bool { return validFragment(language, source) }
	return fragmentWrappers(language.Name)
}

// validFragment checks a fragment within the parser deadline and releases its tree.
func validFragment(language *grammars.LangEntry, source string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tree, err := language.ParseStrict(ctx, []byte(source))
	if tree == nil {
		return false
	}
	defer tree.Release()
	return err == nil && !tree.RootNode().HasErrorOrMissing()
}

// fragmentWrappers returns language-specific scopes for statements outside a complete file.
func fragmentWrappers(name string) []sourceWrapper {
	var wrappers []sourceWrapper
	switch name {
	case "javascript", "typescript", "tsx", "rust", "c", "cpp", "c_sharp", "kotlin", "swift":
		prefix := "function preview() {\n"
		switch name {
		case "rust":
			prefix = "fn preview() {\n"
		case "c", "cpp", "c_sharp":
			prefix = "void preview() {\n"
		case "kotlin":
			prefix = "fun preview() {\n"
		case "swift":
			prefix = "func preview() {\n"
		}
		wrappers = []sourceWrapper{{prefix: prefix, suffix: "\n}"}, {prefix: prefix}}
	case "java":
		wrappers = []sourceWrapper{{prefix: "class Preview { void preview() {\n", suffix: "\n}}"}}
	case "python":
		wrappers = []sourceWrapper{{prefix: "def preview():\n"}, {prefix: "def preview():\n", indent: "    "}}
	}
	return wrappers
}

// check parses the proposed replacement inside the same excerpt and scaffold
// as the source. Synthetic stand-in calls need valid syntax, not definitions.
func (s *foldSyntax) check(lines []review.Line, replacement string, old bool) (string, bool) {
	side, edit, ok := s.edit(lines, replacement, old)
	if !ok || side != nil && !side.parses(append(slices.Clone(side.accepted), edit)) {
		return "", false
	}
	return edit.replacement, true
}

// edit maps a replacement to source rows and returns its indentation-adjusted edit.
func (s *foldSyntax) edit(lines []review.Line, replacement string, old bool) (*syntaxSide, syntaxEdit, bool) {
	side := s.side(old)
	if !side.valid {
		return nil, syntaxEdit{}, false
	}
	first, last := -1, -1
	for _, row := range lines {
		line := row.Number(old)
		if index, ok := side.positions[line]; ok {
			if first == -1 {
				first = index
			}
			last = index
		}
	}
	if first == -1 {
		// A grouped deletion has no source rows to remove on the new side.
		return nil, syntaxEdit{}, replacement == ""
	}
	replacement = alignFoldIndent(replacement, side.rows[first])
	return side, syntaxEdit{first, last, replacement}, true
}

// parses sorts edits in source order and checks that the combined result parses.
func (s *syntaxSide) parses(edits []syntaxEdit) bool {
	slices.SortFunc(edits, func(a, b syntaxEdit) int { return a.first - b.first })
	var source strings.Builder
	start := 0
	write := func(rows []string) {
		for _, row := range rows {
			source.WriteString(row)
			source.WriteByte('\n')
		}
	}
	for _, edit := range edits {
		if edit.first < start {
			return false
		}
		write(s.rows[start:edit.first])
		if edit.replacement != "" {
			write([]string{edit.replacement})
		}
		start = edit.last + 1
	}
	write(s.rows[start:])
	return s.parse(s.wrapper.wrap(source.String()))
}

// Check related edits together, preserving previously accepted folds. Commit
// the complete set only after every affected source side still parses.
func validateSyntaxFolds(folds []syntaxFold, retain bool) (string, bool) {
	var first string
	projected := make(map[*syntaxSide][]syntaxEdit)
	for i, fold := range folds {
		side, edit, ok := fold.source.edit(fold.rows, fold.replacement, review.DeletionFold(fold.rows))
		if !ok {
			return "", false
		}
		if i == 0 {
			first = edit.replacement
		}
		if side != nil {
			if _, ok := projected[side]; !ok {
				projected[side] = slices.Clone(side.accepted)
			}
			projected[side] = append(projected[side], edit)
		}
	}
	for side, edits := range projected {
		if !side.parses(edits) {
			return "", false
		}
	}
	if retain {
		for side, edits := range projected {
			side.accepted = edits
		}
	}
	return first, true
}

// alignFoldIndent adjusts preview indentation to match the first replaced source line.
func alignFoldIndent(replacement, original string) string {
	if replacement == "" || strings.TrimSpace(original) == "" {
		return replacement
	}
	indent := func(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }
	lines := strings.Split(replacement, "\n")
	if len(lines) > 1 && strings.ContainsAny(replacement, "`'\"") {
		// An indentation shift may change the contents of a multiline literal.
		// Let the model repair indentation rather than rewriting its text.
		return replacement
	}
	old, want := indent(lines[0]), indent(original)
	if old == want {
		return replacement
	}
	return shiftIndent(lines, old, want, replacement)
}

// matchingSource returns the snapshot's lines only when they agree with the selected diff side.
func matchingSource(blob string, rows []review.Line, old bool) []string {
	if blob == "" {
		return nil
	}
	source := strings.Split(strings.TrimSuffix(blob, "\n"), "\n")
	for _, row := range rows {
		line := row.Number(old)
		if line > 0 && (line > len(source) || source[line-1] != row.Text) {
			return nil
		}
	}
	return source
}

// patchedSource applies the file's hunks to the original source or returns empty text on a
// mismatch.
func patchedSource(original string, file review.File) string {
	if original == "" || file.NewPath == "" {
		return ""
	}
	patch := sourcePatch{base: strings.SplitAfter(original, "\n"), oldLine: 1, newLine: 1}
	for _, hunk := range file.Hunks {
		rows := hunk.Blocks[0].Lines
		if !patch.copyGap(rows[0]) {
			return ""
		}
		for _, row := range rows {
			if !patch.apply(row) {
				return ""
			}
		}
	}
	for _, line := range patch.base[patch.oldLine-1:] {
		patch.result.WriteString(line)
	}
	if patch.result.Len() > 1<<20 {
		return ""
	}
	return patch.result.String()
}

// sourcePatch reconstructs new source only when the patch and original snapshot agree.
type sourcePatch struct {
	base    []string        // Original lines including newline characters.
	result  strings.Builder // New snapshot up through the last validated row.
	oldLine int             // Next one-based position in the base file.
	newLine int             // Next one-based position in the output.
}

// copyGap copies the unchanged lines leading up to the next hunk.
func (p *sourcePatch) copyGap(first review.Line) bool {
	gap := first.Old - p.oldLine
	if first.Old == 0 {
		gap = first.New - p.newLine
	}
	if gap < 0 || gap > len(p.base)-p.oldLine+1 {
		return false
	}
	for _, line := range p.base[p.oldLine-1 : p.oldLine-1+gap] {
		p.result.WriteString(line)
	}
	p.oldLine += gap
	p.newLine += gap
	return true
}

// apply validates one diff row and appends its new side to the reconstructed file.
func (p *sourcePatch) apply(row review.Line) bool {
	text := row.Text
	if !row.NoNewline {
		text += "\n"
	}
	if row.Old != 0 {
		if row.Old != p.oldLine || p.oldLine > len(p.base) || p.base[p.oldLine-1] != text {
			return false
		}
		p.oldLine++
	}
	if row.New != 0 {
		if row.New != p.newLine {
			return false
		}
		p.result.WriteString(text)
		p.newLine++
	}
	return true
}

// syntaxBlobs returns available new and old source snapshots for the file.
// git diff identifies exact blobs by object ID. Use them locally for syntax
// checks only when the patch was produced in this checkout.
func syntaxBlobs(ctx context.Context, file review.File) [2]string {
	var result [2]string
	if len(file.Hunks) == 0 {
		return result
	}
	for _, header := range file.Header {
		if !strings.HasPrefix(header, "index ") {
			continue
		}
		fields := strings.Fields(header)
		if len(fields) < 2 {
			return result
		}
		old, new, ok := strings.Cut(fields[1], "..")
		if !ok {
			return result
		}
		for i, oid := range []string{new, old} {
			result[i] = syntaxBlob(ctx, oid)
		}
		if result[0] == "" {
			result[0] = patchedSource(result[1], file)
		}
		return result
	}
	return result
}

// syntaxBlob returns the text of a bounded Git blob or an empty string when unavailable.
func syntaxBlob(ctx context.Context, oid string) string {
	if len(oid) < 7 || strings.Trim(oid, "0123456789abcdef") != "" || strings.Trim(oid, "0") == "" {
		return ""
	}
	size, err := gitOutput(ctx, "cat-file", "-s", oid)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(size)))
	if err != nil || n > 1<<20 {
		return ""
	}
	text, err := gitOutput(ctx, "cat-file", "blob", oid)
	if err != nil {
		return ""
	}
	return string(text)
}

// shiftIndent realigns lines only when they all share the original indentation.
func shiftIndent(lines []string, old, want, replacement string) string {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, old) {
			return replacement
		}
	}
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			lines[i] = want + strings.TrimPrefix(line, old)
		}
	}
	return strings.Join(lines, "\n")
}
