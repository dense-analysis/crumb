package syntax

import "github.com/odvcencio/gotreesitter"

var graphqlRules = rules{
	aliases: []string{".gql", ".graphqls"},
	lexer:   "GraphQL",
	indent:  "  ",
	groups: map[string]groupRule{
		"selection_set": graphqlFields,
		"arguments":     graphqlFields,
	},
}

// graphqlFields keeps optional commas attached to the preceding argument or field.
func graphqlFields(s *scan, n *gotreesitter.Node) {
	if n.ChildCount() < 4 {
		return
	}
	g := group{start: s.end(n.Child(0)), end: s.start(n.Child(n.ChildCount() - 1))}
	for i := 1; i < n.ChildCount()-2; i++ {
		if n.Child(i+1).Type(s.lang) != "comma" {
			g.cuts = append(g.cuts, s.end(n.Child(i)))
		}
	}
	s.add(g)
}
