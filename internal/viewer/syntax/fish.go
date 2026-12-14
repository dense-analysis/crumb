package syntax

import "github.com/odvcencio/gotreesitter"

var fishRules = rules{
	wrapper:      wrapper{after: "\n"},
	ignore:       func(kind, text string) bool { return kind == "escape_sequence" && text == "\\\n" },
	continuation: " \\",
	groups:       map[string]groupRule{"program": fishCommand},
}

// fishCommand leaves pipes and chained commands on their original line.
func fishCommand(s *scan, root *gotreesitter.Node) {
	if root.NamedChildCount() == 1 && root.NamedChild(0).Type(s.lang) == "command" {
		children(1, true)(s, root.NamedChild(0))
	}
}
