package syntax

import (
	"context"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// wrapper supplies the surrounding syntax for fragments extracted from a larger file.
type wrapper struct {
	before string // Text preceding the fragment during parsing only.
	after  string // Text following the fragment during parsing only.
}

// parse returns an error-free syntax tree that the caller must release.
func parse(entry *grammars.LangEntry, source string) *gotreesitter.Tree {
	// Loading a grammar can take longer than parsing a short preview.
	entry.Language()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tree, err := entry.ParseStrict(ctx, []byte(source))
	if tree == nil {
		return nil
	}
	if err != nil || tree.RootNode() == nil || tree.RootNode().HasErrorOrMissing() {
		tree.Release()
		return nil
	}
	return tree
}

// formatTree tries a complete snippet first, then the language's enclosing declaration.
func (l *language) formatTree(source string) string {
	if formatted := l.tryLayout(source, wrapper{}); formatted != source || l.wrapper == (wrapper{}) {
		return formatted
	}
	return l.tryLayout(source, l.wrapper)
}

// tryLayout accepts line breaks only when the original parse tree and all leaf text survive.
func (l *language) tryLayout(source string, w wrapper) string {
	before := w.before + source + w.after
	tree := parse(l.entry, before)
	if tree == nil {
		return source
	}
	defer tree.Release()
	s := scan{
		layout: layout{source: source, indent: l.indent, continuation: l.continuation},
		lang:   tree.Language(),
		prefix: len(w.before),
		extra:  l.groups,
	}
	if !s.walk(tree.RootNode()) {
		return source
	}
	formatted := s.format()
	if formatted == source || !l.matches(tree, before, w.before+formatted+w.after) {
		return source
	}
	return formatted
}

// matches compares an edited preview with its original tree, releasing the temporary parse.
func (l *language) matches(tree *gotreesitter.Tree, before, after string) bool {
	other := parse(l.entry, after)
	if other == nil {
		return false
	}
	defer other.Release()
	comparison := comparison{
		lang:   tree.Language(),
		before: []byte(before),
		after:  []byte(after),
		ignore: l.ignore,
	}
	return comparison.equal(tree.RootNode(), other.RootNode())
}

// comparison checks two trees in one grammar, allowing explicit continuation markers.
type comparison struct {
	lang   *gotreesitter.Language       // Shared grammar of both trees.
	before []byte                       // Original preview with any required wrapper.
	after  []byte                       // Wrapped, formatted preview.
	ignore func(kind, text string) bool // Optional continuation node to skip while comparing child lists.
}

// equal reports whether both subtrees have the same structure and token text.
func (c comparison) equal(a, b *gotreesitter.Node) bool {
	kind := a.Type(c.lang)
	if kind != b.Type(c.lang) {
		return false
	}
	// Some grammars include trailing whitespace in a semicolon token.
	if kind == ";" {
		return strings.TrimSpace(a.Text(c.before)) == strings.TrimSpace(b.Text(c.after))
	}
	if a.ChildCount() == 0 || b.ChildCount() == 0 || isLiteral(kind) {
		return a.Text(c.before) == b.Text(c.after)
	}
	i, j := 0, 0
	for {
		left, right := c.next(a, &i, c.before), c.next(b, &j, c.after)
		if left == nil || right == nil {
			return left == right
		}
		if !c.equal(left, right) {
			return false
		}
	}
}

// next returns the next token-bearing child, excluding only recognized line continuations.
func (c comparison) next(parent *gotreesitter.Node, index *int, text []byte) *gotreesitter.Node {
	for *index < parent.ChildCount() {
		child := parent.Child(*index)
		*index++
		if c.ignore == nil || !c.ignore(child.Type(c.lang), child.Text(text)) {
			return child
		}
	}
	return nil
}

// groupRule records breakpoints specific to a named grammar construct.
type groupRule func(*scan, *gotreesitter.Node)

// scan translates syntax node positions into offsets in the displayed text.
type scan struct {
	layout                        // Potential lists in the unwrapped source.
	lang   *gotreesitter.Language // Grammar used for node names.
	prefix int                    // Number of synthetic bytes preceding the original snippet.
	extra  map[string]groupRule   // Language-specific breakpoints.
}

// isLiteral protects the full byte range even if the grammar exposes only the surrounding quotes.
func isLiteral(kind string) bool {
	switch kind {
	case "string", "string_literal", "string_value", "string_lit", "raw_string", "template_string",
		"regex", "heredoc_body", "char_literal", "quoted_attribute_value":
		return true
	}
	return false
}

// walk collects list delimiters and language-specific groups while excluding comments and literals.
func (s *scan) walk(n *gotreesitter.Node) bool {
	kind := n.Type(s.lang)
	if strings.Contains(kind, "comment") {
		return false
	}
	if isLiteral(kind) {
		return true
	}
	if rule := s.extra[kind]; rule != nil {
		rule(s, n)
	}
	if n.ChildCount() >= 3 {
		s.delimited(n)
	}
	for i := range n.ChildCount() {
		if !s.walk(n.Child(i)) {
			return false
		}
	}
	return true
}

// start returns the position before a node relative to the unwrapped preview.
func (s *scan) start(n *gotreesitter.Node) int { return int(n.StartByte()) - s.prefix }

// end returns the position after a node relative to the unwrapped preview.
func (s *scan) end(n *gotreesitter.Node) int { return int(n.EndByte()) - s.prefix }
