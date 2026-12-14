package syntax

import "github.com/odvcencio/gotreesitter"

var sqlRules = rules{
	aliases: []string{".psql", ".pgsql", ".mysql", ".ddl", ".dml", ".sqlite", ".hql", ".sqlx"},
	wrapper: wrapper{"SELECT ", ";"},
	groups:  map[string]groupRule{"select_clause_body": columns},
}

// columns aligns the projected expressions between SELECT and the next clause.
func columns(s *scan, n *gotreesitter.Node) {
	start, end := s.start(n), s.end(n)
	if start <= 0 || end > len(s.source) {
		return
	}
	g := group{start: start, end: end, cuts: s.separators(n, 0, n.ChildCount(), ",")}
	g.inlineEnd = end == len(s.source) || s.source[end] == ';'
	s.add(g)
}
