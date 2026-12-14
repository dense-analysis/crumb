package syntax

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// group describes where the viewer can break one list without changing its contents.
type group struct {
	start         int   // Byte immediately after the opener or command name.
	end           int   // Byte before the closer or the end of the last argument.
	cuts          []int // Byte boundaries between consecutive items.
	inlineEnd     bool  // Keep the closer, if any, beside the final item.
	trailingComma bool  // Insert a comma required by Go's multiline syntax.
}

// layout holds the possible breakpoints in one unwrapped preview.
type layout struct {
	source       string  // Original single-line preview.
	indent       string  // Indentation for one level of nesting.
	continuation string  // Optional line continuation before each break.
	groups       []group // Syntactically complete lists within this preview.
}

// add records a list with at least two nonempty items and preserves any trailing separator.
func (l *layout) add(g group) {
	if g.start < 0 || g.end > len(l.source) || g.start >= g.end {
		return
	}
	l.includeSpaces(&g)
	pos := g.start
	end := len(strings.TrimRight(l.source[:g.end], " \t"))
	for i, cut := range g.cuts {
		if cut <= pos || cut > g.end {
			return
		}
		if cut >= end {
			g.cuts = g.cuts[:i]
			break
		}
		pos = cut
	}
	if len(g.cuts) > 0 {
		l.groups = append(l.groups, g)
	}
}

// includeSpaces absorbs the existing padding around a list before applying indentation.
func (l *layout) includeSpaces(g *group) {
	for g.start > 0 && l.source[g.start-1] == ' ' {
		g.start--
	}
	for g.end < len(l.source) && l.source[g.end] == ' ' {
		g.end++
	}
}

// format lays out the widest group while preserving the snippet's original indentation.
func (l *layout) format() string {
	if l.indent == "" {
		l.indent = "    "
	}
	indent := l.source[:len(l.source)-len(strings.TrimLeft(l.source, " \t"))]
	return l.render(0, len(l.source), indent, 0)
}

// widest finds the largest complete list within the current item.
func (l *layout) widest(start, end int) group {
	var best group
	for _, g := range l.groups {
		if g.start >= start && g.end <= end && g.end-g.start > best.end-best.start {
			best = g
		}
	}
	return best
}

// render recursively lays out long items without re-parsing fragments out of context.
func (l *layout) render(start, end int, indent string, depth int) string {
	text := l.source[start:end]
	if depth >= 4 || (depth > 0 && ansi.StringWidth(text)+len(indent) <= width) {
		return text
	}
	best := l.widest(start, end)
	if len(best.cuts) == 0 {
		return text
	}
	var out strings.Builder
	out.WriteString(l.source[start:best.start])
	pos := best.start
	for _, cut := range best.cuts {
		l.item(&out, pos, cut, indent+l.indent, depth)
		pos = cut
	}
	l.item(&out, pos, best.end, indent+l.indent, depth)
	if best.trailingComma && !strings.HasSuffix(strings.TrimSpace(l.source[pos:best.end]), ",") {
		out.WriteByte(',')
	}
	if !best.inlineEnd {
		out.WriteString(l.continuation + "\n" + indent)
	}
	out.WriteString(l.source[best.end:end])
	return out.String()
}

// item writes one indented argument, trimming only whitespace at the insertion points.
func (l *layout) item(out *strings.Builder, start, end int, indent string, depth int) {
	text := l.source[start:end]
	start += len(text) - len(strings.TrimLeft(text, " \t"))
	end -= len(text) - len(strings.TrimRight(text, " \t"))
	out.WriteString(l.continuation + "\n" + indent)
	if start < end {
		out.WriteString(l.render(start, end, indent, depth+1))
	}
}
