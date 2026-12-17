// Package syntax selects syntax colouring and checks display-only layouts for review previews.
package syntax

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/odvcencio/gotreesitter/grammars"
)

const (
	width    = 76   // Maximum display columns before a preview is considered for reflow.
	maxBytes = 8192 // Maximum input size for parsing a single snippet.
)

// rules supplements the filename and syntax information supplied by the bundled grammars.
type rules struct {
	aliases      []string                     // Extra filenames or extensions, including overrides for ambiguous matches.
	redirect     func(string) string          // Alternate filename for recognizable snippets in mixed-use files.
	wrapper      wrapper                      // Surrounding declaration or statement needed to parse a fragment.
	layout       func(string) string          // Dedicated formatter for languages with their own validation.
	groups       map[string]groupRule         // Additional breakable constructs keyed by grammar node type.
	continuation string                       // Text required before a newline inside an argument list.
	ignore       func(kind, text string) bool // Grammar node representing a line continuation or argument whitespace.
	indent       string                       // Indentation per level, defaulting to four spaces.
}

// language shares the grammar and preview rules selected for a file.
type language struct {
	rules                     // Layout and detection policy for this syntax.
	entry *grammars.LangEntry // Grammar for highlighting and layout, nil for plain text.
}

var files sync.Map // Basename to resolved language, including unknown file types.

// forFile selects the filename rules once and accounts for ambiguous or embedded preview syntax.
func forFile(path, source string) *language {
	lang := lookup(filepath.Base(path))
	if lang.redirect != nil {
		if name := lang.redirect(strings.TrimSpace(source)); name != "" {
			return lookup(name)
		}
	}
	return lang
}

// lookup caches filename resolution without retaining any text from the review.
func lookup(base string) *language {
	if found, ok := files.Load(base); ok {
		return found.(*language)
	}
	found, _ := files.LoadOrStore(base, detect(base))
	return found.(*language)
}

// detect combines explicit filename overrides with the bundled grammar catalogue.
func detect(base string) *language {
	lower := strings.ToLower(base)
	var entry *grammars.LangEntry
	if name := fileRule(lower); name != "" {
		entry = grammars.DetectLanguageByName(name)
	} else if !fixedFormFortran(lower) {
		entry = grammars.DetectLanguage(base)
		if entry == nil {
			entry = grammars.DetectLanguage(lower)
		}
	}
	if entry == nil {
		return &language{}
	}
	return &language{entry: entry, rules: byName[entry.Name]}
}

// Format lays out long single-line previews and preserves the original text on uncertainty.
func Format(path, source string) string {
	if len(source) > maxBytes || strings.ContainsAny(source, "\r\n") || ansi.StringWidth(source) <= width {
		return source
	}
	return forFile(path, source).format(source)
}

// preserve keeps prose and line-oriented data intact even when punctuation looks like code.
func preserve(source string) string { return source }

// format tries a dedicated formatter or compares syntax trees for a proposed layout.
func (l *language) format(source string) string {
	if l.layout != nil {
		return l.layout(source)
	}
	if l.entry == nil || !l.canBreak(source) {
		return source
	}
	return l.formatTree(source)
}

// canBreak avoids loading a parser for text with no possible line break.
func (l *language) canBreak(source string) bool {
	return len(l.groups) > 0 || (strings.Contains(source, ",") && strings.ContainsAny(source, "([{"))
}
