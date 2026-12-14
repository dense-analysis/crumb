// Package compression measures how much source a CRUMB preview saves.
package compression

import (
	"path/filepath"
	"strings"
	"text/scanner"
	"unicode"

	"github.com/dense-analysis/crumb/internal/review"
)

// Size counts non-whitespace Unicode characters in a snippet.
func Size(text string) int {
	size := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			size++
		}
	}
	return size
}

// SavesSpace requires a preview to remove at least a quarter of the original characters.
func SavesSpace(original int, preview string) bool {
	return original > 0 && 4*Size(preview) <= 3*original
}

// SourceSize measures the code in the changed core on the new side or, for a deletion, the old side.
func SourceSize(path string, lines []review.Line) int {
	core := review.FoldCore(lines, true, true)
	old := review.DeletionFold(core)
	marker := commentMarker(path)
	size := 0
	for _, row := range core {
		if !row.OnSide(old) {
			continue
		}
		if marker != 0 && strings.IndexByte(row.Text, marker) >= 0 {
			return scanSize(review.Source(core, old), marker == '#')
		}
		size += Size(row.Text)
	}
	return size
}

// commentMarker identifies the first byte of a possible comment or returns zero for plain text.
func commentMarker(path string) byte {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".c", ".h", ".cpp", ".hpp", ".cc", ".java", ".cs", ".kt", ".swift", ".rs",
		".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return '/'
	case ".py", ".pyi", ".pyw", ".rb":
		return '#'
	}
	return 0
}

// scanSize counts quoted literals in full and skips comments outside them in a patch fragment.
func scanSize(source string, hashComments bool) int {
	var s scanner.Scanner
	s.Init(strings.NewReader(source))
	s.Error = func(*scanner.Scanner, string) {} // A fragment can end inside a literal or comment.
	if hashComments {
		s.Mode &^= scanner.ScanComments
	}
	size := 0
	for token := s.Scan(); token != scanner.EOF; token = s.Scan() {
		if hashComments && token == '#' {
			for ch := s.Next(); ch != '\n' && ch != scanner.EOF; ch = s.Next() {
			}
			continue
		}
		size += Size(source[s.Offset:s.Pos().Offset])
	}
	return size
}
