package syntax

import (
	"strings"
	"sync"
	"time"

	"github.com/odvcencio/gotreesitter"
)

// Class identifies a shared terminal and browser style, with the empty value for plain text.
type Class string

const (
	Keyword Class = "kw"
	Comment Class = "comment"
	Literal Class = "literal"
	Symbol  Class = "symbol"
)

// Token is a contiguous part of the original source with one highlight style.
type Token struct {
	Class Class  // Colour category selected by the grammar capture.
	Text  string // Exact source bytes covered by this token.
}

// highlighter serializes access to a grammar's reusable parser and highlight buffers.
type highlighter struct {
	mu     sync.Mutex                // Guards the parser and mutable query results.
	once   sync.Once                 // Compiles the query on its first use.
	engine *gotreesitter.Highlighter // Nil if the grammar has no usable highlight query.
}

// highlighterCache shares a parser per grammar with a common time limit for each row.
type highlighterCache struct {
	engines sync.Map      // Grammar name to lazily compiled highlighter.
	timeout time.Duration // Time limit for parsing a row.
}

var highlighters = highlighterCache{timeout: 20 * time.Millisecond}

// Tokens highlights a row with its bundled grammar and returns nil when highlighting is unavailable.
func Tokens(path, source string) []Token {
	return highlighters.tokens(path, source)
}

// tokens skips oversized inputs before loading a grammar and reuses its compiled query across rows.
func (c *highlighterCache) tokens(path, source string) []Token {
	if len(source) == 0 || len(source) > maxBytes {
		return nil
	}
	entry := forFile(path, source).entry
	if entry == nil || entry.HighlightQuery == "" {
		return nil
	}
	value, _ := c.engines.LoadOrStore(entry.Name, &highlighter{})
	h := value.(*highlighter)
	h.once.Do(func() {
		limit := gotreesitter.WithHighlighterTimeoutMicros(uint64(c.timeout.Microseconds()))
		h.engine, _ = entry.NewHighlighter(limit)
		if h.engine != nil {
			// Build lazy parser tables before they can exhaust the first row's time limit.
			h.engine.Highlight([]byte("x"))
		}
	})
	if h.engine == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return captureTokens(source, h.engine.Highlight([]byte(source)))
}

// captureTokens fills unstyled gaps so a grammar's captures preserve every byte of the row.
func captureTokens(source string, ranges []gotreesitter.HighlightRange) []Token {
	var tokens []Token
	pos := 0
	for _, span := range ranges {
		start, end := int(span.StartByte), int(span.EndByte)
		if start < pos || end <= start || end > len(source) {
			return nil
		}
		if pos < start {
			tokens = append(tokens, Token{Text: source[pos:start]})
		}
		tokens = append(tokens, Token{Class: captureClass(span.Capture), Text: source[start:end]})
		pos = end
	}
	if pos < len(source) {
		tokens = append(tokens, Token{Text: source[pos:]})
	}
	return tokens
}

// captureClass maps related grammar capture names to the viewer's shared colour categories.
func captureClass(capture string) Class {
	kind, _, _ := strings.Cut(capture, ".")
	switch kind {
	case "keyword", "conditional", "repeat", "include", "exception", "storage":
		return Keyword
	case "comment":
		return Comment
	case "string", "number", "character", "boolean", "float", "constant":
		return Literal
	case "function", "method", "constructor", "type", "tag", "property", "attribute":
		return Symbol
	}
	return ""
}
