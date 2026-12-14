package main

import (
	"context"
	"path"
	"strings"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
)

// stepSpan identifies one operation eligible for a preview.
// Ranges are zero-based, half-open and local to a hunk. The provider never
// needs to compute them or reproduce the surrounding open rows.
type stepSpan struct {
	first  int      // Zero-based first row of the operation.
	end    int      // First row after the operation.
	scope  string   // Enclosing declaration or heading.
	inputs []string // Names read from outside the operation.
	call   *goCall  // Optional Go call site inferred from the syntax tree.
}

// statement records the boundaries and grouping hints for one statement.
type statement struct {
	first       int  // Zero-based first source row.
	end         int  // First row after the statement.
	define      bool // Whether the statement introduces a binding.
	control     bool // Whether it contains control flow.
	visible     bool // Whether the statement must remain outside a fold.
	guard       bool // Whether this is a conditional early return.
	branch      bool // Whether the statement starts a separate operation.
	initializer bool // Whether the statement initializes an empty collection.
}

// stepRanges returns foldable operations in hunk coordinates for a supported insertion.
func stepRanges(ctx context.Context, name string, rows []review.Line) []stepSpan {
	// An insertion in an existing file can contain a complete new function.
	// Leave unchanged edges and mixed edits to the normal patch machinery.
	trimmed := review.FoldCore(rows, true, false)
	first := len(rows) - len(trimmed)
	rows = review.FoldCore(trimmed, false, true)
	if len(rows) == 0 {
		return nil
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		if row.Kind != review.Added {
			return nil
		}
		lines[i] = row.Text
	}
	var steps []stepSpan
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		steps = proseSteps(lines)
	case ".go":
		steps = goSteps(lines)
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".py", ".rs":
		steps = treeSteps(ctx, name, lines)
	}
	for i := range steps {
		steps[i].first += first
		steps[i].end += first
	}
	return steps
}

// bodySteps groups each declaration with its guards and the statements that populate it.
func bodySteps(lines []string, scope string, body []statement) []stepSpan {
	var result []stepSpan
	for i := 0; i < len(body); {
		s := body[i]
		i++
		if s.visible {
			continue
		}
		end := s.end
		for i < len(body) {
			if !s.extend(end, body[i:]) {
				break
			}
			end = body[i].end
			i++
		}
		if end-s.first >= 3 && end-s.first <= 64 && compression.Size(strings.Join(lines[s.first:end], "")) >= 48 {
			result = append(result, stepSpan{first: s.first, end: end, scope: scope})
		}
	}
	return result
}

// extend accepts a related statement and records any binding introduced after a guard.
func (s *statement) extend(end int, remaining []statement) bool {
	next := remaining[0]
	if next.visible || next.branch || !s.adjacent(next, end) {
		return false
	}
	if next.define {
		if s.guard && end == s.end {
			// Treat validation followed by its transformation as one declaration.
			s.define = true
		} else if !s.sharedInitializer(end, remaining) {
			return false
		}
	}
	return s.define || !next.control || end-s.first < 4
}

// adjacent checks the line gap and size limit for extending one operation.
func (s statement) adjacent(next statement, end int) bool {
	return next.first == end && next.end-s.first <= 32
}

// sharedInitializer recognizes adjacent empty collections populated by the same loop.
func (s statement) sharedInitializer(end int, remaining []statement) bool {
	return end == s.end && s.initializer && remaining[0].initializer && len(remaining) > 1 && remaining[1].control
}

// prosePlan collects complete paragraphs under their nearest heading.
type prosePlan struct {
	lines   []string   // Original document rows.
	heading string     // Current heading for model context.
	start   int        // First row of the open paragraph, or -1.
	steps   []stepSpan // Paragraphs worth shortening, in source order.
}

// flush closes the current paragraph and keeps it if a preview could save space.
func (p *prosePlan) flush(end int) {
	if worthProsePreview(p.lines, p.start, end) {
		p.steps = append(p.steps, stepSpan{first: p.start, end: end, scope: p.heading})
	}
	p.start = -1
}

// proseSteps finds prose ranges that can be summarized without crossing structural boundaries.
func proseSteps(lines []string) []stepSpan {
	// An empty plan still handles the file. Do not send headings, fences
	// or already concise paragraphs to the numbered fallback.
	plan := prosePlan{lines: lines, start: -1, steps: []stepSpan{}}
	var fence string
	for i, line := range lines {
		text := strings.TrimSpace(line)
		if insideFence(text, &fence) {
			continue
		}
		marker := markdownMarker.FindString(text)
		switch opening := openingFence(text); {
		case opening != "":
			plan.flush(i)
			fence = opening
		case text == "":
			if !tableCaption(lines, plan.start, i) {
				plan.flush(i)
			}
		case strings.HasPrefix(marker, "#"):
			plan.flush(i)
			plan.heading = text
		default:
			if marker != "" {
				plan.flush(i)
			}
			if plan.start < 0 {
				plan.start = i
			}
		}
	}
	plan.flush(len(lines))
	return plan.steps
}

// openingFence returns the full run of backticks or tildes introducing a code block.
func openingFence(text string) string {
	if !strings.HasPrefix(text, "```") && !strings.HasPrefix(text, "~~~") {
		return ""
	}
	return text[:len(text)-len(strings.TrimLeft(text, string(text[0])))]
}

// insideFence skips fenced code and clears the active marker at its closing delimiter.
func insideFence(text string, fence *string) bool {
	if *fence == "" {
		return false
	}
	if strings.HasPrefix(text, *fence) && strings.Trim(text, string((*fence)[0])) == "" {
		*fence = ""
	}
	return true
}

// tableCaption reports whether the short line before a blank belongs to the following table.
func tableCaption(lines []string, start, blank int) bool {
	return start == blank-1 && start >= 0 && blank+1 < len(lines) &&
		strings.HasPrefix(strings.TrimSpace(lines[blank+1]), "|") && compression.Size(lines[start]) < 75
}

// worthProsePreview skips empty or already concise paragraphs.
func worthProsePreview(lines []string, start, end int) bool {
	return start >= 0 && compression.Size(strings.Join(lines[start:end], "")) >= 75
}
