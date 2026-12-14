package syntax

import (
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// Tokens selects a highlighter for one row and skips oversized inputs before language detection.
func Tokens(path, source string) []chroma.Token {
	if len(source) == 0 || len(source) > maxBytes {
		return nil
	}
	lang := forFile(path, source)
	if lang.lexerImpl == nil {
		return grammarTokens(lang.entry, source)
	}
	return tokenize(lang.lexerImpl, source)
}

// tokenize extracts one snippet with the supplied lexer and leaves failures unstyled.
func tokenize(lexer chroma.Lexer, source string) []chroma.Token {
	tokens, err := lexer.Tokenise(&chroma.TokeniseOptions{State: "root"}, source)
	if err != nil {
		return nil
	}
	return tokens.Tokens()
}

// highlighter serializes access to a grammar's reusable parser and highlight buffers.
type highlighter struct {
	mu     sync.Mutex                // Guards both initialization and mutable query results.
	once   sync.Once                 // Compiles the query on its first use.
	engine *gotreesitter.Highlighter // Nil if the grammar has no usable highlight query.
}

var highlighters sync.Map // Grammar name to lazily compiled highlighter.

// grammarTokens uses the bundled highlight query for languages without a Chroma lexer.
func grammarTokens(entry *grammars.LangEntry, source string) []chroma.Token {
	if entry == nil || entry.HighlightQuery == "" {
		return nil
	}
	value, _ := highlighters.LoadOrStore(entry.Name, &highlighter{})
	h := value.(*highlighter)
	h.once.Do(func() {
		h.engine, _ = gotreesitter.NewHighlighter(entry.Language(), entry.HighlightQuery,
			gotreesitter.WithHighlighterTimeoutMicros(20000))
	})
	if h.engine == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return captureTokens(source, h.engine.Highlight([]byte(source)))
}

// captureTokens fills unstyled gaps so a grammar's captures preserve every byte of the row.
func captureTokens(source string, ranges []gotreesitter.HighlightRange) []chroma.Token {
	var tokens []chroma.Token
	pos := 0
	for _, span := range ranges {
		start, end := int(span.StartByte), int(span.EndByte)
		if start < pos || end <= start || end > len(source) {
			return nil
		}
		if pos < start {
			tokens = append(tokens, chroma.Token{Type: chroma.Text, Value: source[pos:start]})
		}
		tokens = append(tokens, chroma.Token{Type: captureType(span.Capture), Value: source[start:end]})
		pos = end
	}
	if pos < len(source) {
		tokens = append(tokens, chroma.Token{Type: chroma.Text, Value: source[pos:]})
	}
	return tokens
}

// captureType maps related grammar capture names to the viewer's shared colour categories.
func captureType(capture string) chroma.TokenType {
	kind, _, _ := strings.Cut(capture, ".")
	switch kind {
	case "keyword", "conditional", "repeat", "include", "exception", "storage":
		return chroma.Keyword
	case "comment":
		return chroma.Comment
	case "string", "number", "character", "boolean", "float", "constant":
		return chroma.Literal
	case "function", "method", "constructor", "type", "tag", "property", "attribute":
		return chroma.NameFunction
	}
	return chroma.Text
}
