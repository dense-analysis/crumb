package syntax

import "github.com/odvcencio/gotreesitter"

var fsharpRules = rules{
	aliases: []string{".fs", ".fsi", ".fsx", ".fsharp"},
	lexer:   "FSharp",
	wrapper: wrapper{"let preview = ", "\n"},
	indent:  "  ",
	groups: map[string]groupRule{
		"tuple_expression": fsharpTuple,
		"list_expression":  semicolons,
		"array_expression": semicolons,
	},
}

// fsharpTuple keeps the right-associated members of one tuple at the same indentation.
func fsharpTuple(s *scan, n *gotreesitter.Node) {
	if parent := n.Parent(); parent != nil && parent.Type(s.lang) == "tuple_expression" {
		return
	}
	g := group{start: s.start(n), end: s.end(n)}
	for n.Type(s.lang) == "tuple_expression" && n.ChildCount() == 3 && n.Child(1).Type(s.lang) == "," {
		g.cuts = append(g.cuts, s.end(n.Child(1)))
		n = n.Child(2)
	}
	s.add(g)
}
