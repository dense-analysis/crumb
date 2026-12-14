package viewer

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/dense-analysis/crumb/internal/viewer/syntax"
)

// syntaxSpan is a contiguous stretch of text with one highlight style.
type syntaxSpan struct {
	Class string // Token style, empty for unstyled text.
	Text  string // Original characters covered by this style.
}

// syntaxSpans returns styled spans that preserve the original text in order.
func syntaxSpans(path, source string) []syntaxSpan {
	var spans []syntaxSpan
	var content strings.Builder
	for _, t := range syntax.Tokens(path, source) {
		class := ""
		switch t.Type.Category() {
		case chroma.Keyword:
			class = "kw"
		case chroma.Comment:
			class = "comment"
		case chroma.Literal:
			class = "literal"
		case chroma.Name:
			if t.Type == chroma.NameFunction || t.Type == chroma.NameBuiltin || t.Type == chroma.NameClass {
				class = "symbol"
			}
		}
		content.WriteString(t.Value)
		spans = append(spans, syntaxSpan{class, t.Value})
	}
	if content.String() != source {
		return []syntaxSpan{{Text: source}}
	}
	return spans
}

// previewCode returns the display layout for a code preview without changing the saved review.
func previewCode(path, source string) string {
	return syntax.Format(path, source)
}

// terminalSyntax renders highlighted terminal text with the supplied base colour.
func terminalSyntax(path, source, base string) string {
	if base == "" {
		base = "39"
	}
	var text strings.Builder
	for _, span := range syntaxSpans(path, source) {
		var color string
		switch span.Class {
		case "kw":
			color = "38;2;204;165;249"
		case "literal":
			color = "38;2;157;223;182"
		case "comment":
			color = "38;2;151;168;160"
		case "symbol":
			color = "38;2;145;193;244"
		}
		if color != "" {
			text.WriteString("\x1b[" + color + "m" + span.Text + "\x1b[" + base + "m")
		} else {
			text.WriteString(span.Text)
		}
	}
	return text.String()
}
