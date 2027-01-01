package viewer

import (
	"strings"
	"unicode/utf16"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/viewer/syntax"
)

// webRow is a searchable row delivered to the browser.
// Each fold owns the next Count rows, even across hunk and viewport boundaries.
// Keep the text intact so a search can match across syntax colours.
type webRow struct {
	Kind   string       `json:"kind"`             // Diff marker or display classes for the row.
	Text   string       `json:"text"`             // Complete row text before syntax styling.
	Old    int          `json:"old,omitempty"`    // One-based original line number when present.
	New    int          `json:"new,omitempty"`    // One-based resulting line number when present.
	Count  int          `json:"count,omitempty"`  // Number of following rows controlled by this fold.
	Focus  review.Focus `json:"focus,omitempty"`  // Optional review hint for the preview.
	Styles []webStyle   `json:"styles,omitempty"` // Highlight ranges within the row text.
}

// webStyle applies a syntax class to a range of browser text.
type webStyle struct {
	Start int          `json:"start"` // First UTF-16 code unit of the styled range.
	End   int          `json:"end"`   // UTF-16 offset immediately after the range.
	Class syntax.Class `json:"class"` // Syntax class used to select the token colour.
}

// highlight appends syntax ranges in UTF-16 units for the browser.
func (row *webRow) highlight(path string) {
	offset := 0
	for _, span := range syntaxSpans(path, row.Text) {
		start := offset
		// JavaScript indexes strings in UTF-16 code units.
		for _, r := range span.Text {
			offset += utf16.RuneLen(r)
		}
		if span.Class != "" {
			row.Styles = append(row.Styles, webStyle{start, offset, span.Class})
		}
	}
}

// webRows returns searchable browser rows with previews followed by their original lines.
func webRows(file review.File, sections []review.Section) []webRow {
	rows := metadataRows(file)

	last := ""
	for _, section := range sections {
		if len(section.Segments) == 0 {
			continue
		}
		if header := section.Segments[0].Header; header != last {
			rows = append(rows, webRow{Kind: "header", Text: header})
			last = header
		}
		fold := len(rows)
		if section.IsBrief {
			rows = append(rows, webPreview(file.Path(), section))
		}
		for _, line := range sourceRows(section) {
			row := webRow{Kind: string(line.Kind), Text: line.Text, Old: line.Old, New: line.New}
			if line.Kind == headerRow {
				last = line.Text
			} else if line.Kind != newlineNote {
				row.highlight(file.Path())
			}
			rows = append(rows, row)
		}
		if section.IsBrief {
			rows[fold].Count = len(rows) - fold - 1
		}
	}
	return rows
}

// webPreview prepares the text and display classes for a browser fold button.
func webPreview(path string, section review.Section) webRow {
	row := webRow{Kind: "prose", Text: section.Label, Focus: section.Focus}
	if section.Replacement != "" {
		row.Kind = "code"
		row.Text = previewCode(path, section.Replacement)
		row.highlight(path)
	}
	if foldMarker(section) == review.Removed {
		row.Kind += " removal"
	}
	if row.Focus != "" {
		row.Kind += " focused"
	}
	return row
}

// metadataRows returns a searchable fold for the extended file headers.
func metadataRows(file review.File) []webRow {
	var rows []webRow
	if metadata := file.Metadata(); metadata != "" {
		lines := strings.Split(metadata, "\n")
		rows = append(rows, webRow{Kind: "metadata", Text: "File metadata", Count: len(lines)})
		for _, line := range lines {
			rows = append(rows, webRow{Kind: "meta", Text: line})
		}
	}
	return rows
}
