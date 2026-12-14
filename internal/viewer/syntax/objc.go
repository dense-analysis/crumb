package syntax

import "github.com/odvcencio/gotreesitter"

var objcRules = rules{
	aliases: []string{".mm"},
	lexer:   "Objective-C",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
	groups:  map[string]groupRule{"message_expression": messageArguments},
}

// messageArguments keeps each Objective-C selector component beside its argument.
func messageArguments(s *scan, n *gotreesitter.Node) {
	var g group
	for i := 2; i < n.ChildCount()-1; i++ {
		if n.Child(i).Type(s.lang) != ":" {
			continue
		}
		pos := s.end(n.Child(i - 2))
		if g.start == 0 {
			g.start = pos
		} else {
			g.cuts = append(g.cuts, pos)
		}
	}
	g.end = s.start(n.Child(n.ChildCount() - 1))
	g.inlineEnd = true
	s.add(g)
}
