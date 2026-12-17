package viewer

import (
	"strings"

	"github.com/dense-analysis/crumb/internal/viewer/syntax"
)

// syntaxSpans falls back to a plain row when the grammar supplies no tokens.
func syntaxSpans(path, source string) []syntax.Token {
	if tokens := syntax.Tokens(path, source); len(tokens) > 0 {
		return tokens
	}
	return []syntax.Token{{Text: source}}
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
		case syntax.Keyword:
			color = "38;2;204;165;249"
		case syntax.Literal:
			color = "38;2;157;223;182"
		case syntax.Comment:
			color = "38;2;151;168;160"
		case syntax.Symbol:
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
