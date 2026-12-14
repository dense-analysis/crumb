package syntax

import "github.com/odvcencio/gotreesitter"

var prologRules = rules{
	aliases: []string{".pro", ".prolog"},
	lexer:   "Prolog",
	wrapper: wrapper{after: ".\n"},
	groups:  map[string]groupRule{"functional_notation": prologArguments},
}

// prologArguments skips the predicate name preceding the bracket nodes.
func prologArguments(s *scan, n *gotreesitter.Node) {
	if n.ChildCount() >= 4 {
		s.between(n, 1, n.ChildCount()-1)
	}
}
