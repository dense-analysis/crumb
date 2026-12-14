package syntax

import (
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

var visualBasicRules = rules{
	aliases: []string{".vb", ".vbnet"},
	lexer:   "VB.net",
	layout:  formatVisualBasic,
}

// formatVisualBasic allows implicit continuation inside calls only when every non-space token survives.
func formatVisualBasic(source string) string {
	lexer := lexers.Get("VB.net")
	tokens := tokenize(lexer, source)
	l := layout{source: source}
	var stack []group
	pos := 0
	for _, token := range tokens {
		if token.Type.Category() == chroma.Comment || token.Type == chroma.Error || !strings.HasPrefix(source[pos:], token.Value) {
			return source
		}
		pos += len(token.Value)
		if token.Type == chroma.Punctuation && !l.vbPunctuation(&stack, token.Value, pos) {
			return source
		}
	}
	if pos != len(source) || len(stack) > 0 {
		return source
	}
	formatted := l.format()
	if !slices.Equal(vbTokens(tokens), vbTokens(tokenize(lexer, formatted))) {
		return source
	}
	return formatted
}

// vbPunctuation pairs Visual Basic call delimiters with the commas directly inside them.
func (l *layout) vbPunctuation(stack *[]group, punct string, pos int) bool {
	depth := len(*stack)
	switch punct {
	case "(":
		*stack = append(*stack, group{start: pos})
	case ",":
		if depth > 0 {
			g := &(*stack)[depth-1]
			g.cuts = append(g.cuts, pos)
		}
	case ")":
		if depth == 0 {
			return false
		}
		g := (*stack)[depth-1]
		g.end = pos - 1
		l.add(g)
		*stack = (*stack)[:depth-1]
	default:
		return false
	}
	return true
}

// vbTokens discards only the lexical whitespace between Visual Basic tokens.
func vbTokens(tokens []chroma.Token) []chroma.Token {
	var result []chroma.Token
	for _, token := range tokens {
		if token.Type.Category() != chroma.Text || strings.TrimSpace(token.Value) != "" {
			result = append(result, token)
		}
	}
	return result
}
