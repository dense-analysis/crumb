package syntax

import (
	"strings"

	"github.com/odvcencio/gotreesitter"
)

var powershellRules = rules{
	lexer:        "PowerShell",
	ignore:       func(kind, text string) bool { return kind == "command_argument_sep" },
	continuation: " \x60",
	groups:       map[string]groupRule{"command_elements": parameters},
}

// parameters keeps each PowerShell switch with its value when breaking a command.
func parameters(s *scan, n *gotreesitter.Node) {
	g := group{start: s.start(n), end: s.end(n), inlineEnd: true}
	for i := 1; i < n.ChildCount(); i++ {
		if n.Child(i).Type(s.lang) != "command_parameter" {
			continue
		}
		pos := s.start(n.Child(i))
		if strings.TrimSpace(s.source[g.start:pos]) != "" {
			g.cuts = append(g.cuts, s.end(n.Child(i-1)))
		}
	}
	s.add(g)
}
