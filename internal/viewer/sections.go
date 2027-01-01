package viewer

import (
	"iter"

	"github.com/dense-analysis/crumb/internal/dependency"
	"github.com/dense-analysis/crumb/internal/review"
)

// The viewers supplement the source diff with previews, headers and newline notes.
const (
	previewMarker review.LineKind = "~"
	headerRow     review.LineKind = "header"
	newlineNote   review.LineKind = "note"
)

// foldMarker marks a fold as removed only if it contains deletions and no additions.
func foldMarker(section review.Section) review.LineKind {
	marker := previewMarker
	for _, line := range sourceRows(section) {
		switch line.Kind {
		case review.Added:
			return previewMarker
		case review.Removed:
			marker = review.Removed
		}
	}
	return marker
}

// Leave the surrounding unchanged rows visible when the changed core is folded.
func inlineSections(file review.File) []review.Section {
	var sections []review.Section
	format := dependency.Detect(file.Path())
	for _, section := range file.Sections() {
		if !section.IsBrief || len(section.Segments) == 0 {
			sections = append(sections, section)
			continue
		}

		first := section.Segments[0]
		last := section.Segments[len(section.Segments)-1]
		start := len(first.Lines) - len(review.FoldCore(first.Lines, true, false))
		end := len(review.FoldCore(last.Lines, false, true))
		if len(section.Segments) == 1 {
			start, end = format.Enclose(first.Lines, start, end)
		}
		if len(section.Segments) == 1 && start >= end {
			sections = append(sections, section)
			continue
		}

		section.Segments = append([]review.Segment(nil), section.Segments...)
		if start > 0 {
			sections = append(sections, review.Section{
				Segments: []review.Segment{{Header: first.Header, Lines: first.Lines[:start]}},
			})
			section.Segments[0].Lines = first.Lines[start:]
		}
		section.Segments[len(section.Segments)-1].Lines = last.Lines[:end]
		if len(section.Segments) == 1 {
			section.Segments[0].Lines = first.Lines[start:end]
		}
		sections = append(sections, section)
		if end < len(last.Lines) {
			sections = append(sections, review.Section{
				Segments: []review.Segment{{Header: last.Header, Lines: last.Lines[end:]}},
			})
		}
	}
	return sections
}

// sourceRows yields numbered display rows, including internal headers and newline markers.
// Both viewers use the same positions for grouped hunks, source and notes.
// The first hunk header sits outside the fold.
func sourceRows(s review.Section) iter.Seq2[int, review.Line] {
	return func(yield func(int, review.Line) bool) {
		n := 0
		for i, segment := range s.Segments {
			if i > 0 && segment.Header != s.Segments[i-1].Header {
				if !yield(n, review.Line{Kind: headerRow, Text: segment.Header}) {
					return
				}
				n++
			}
			for _, line := range segment.Lines {
				if !yield(n, line) {
					return
				}
				n++
				if line.NoNewline {
					if !yield(n, review.Line{Kind: newlineNote, Text: `\ No newline at end of file`}) {
						return
					}
					n++
				}
			}
		}
	}
}
