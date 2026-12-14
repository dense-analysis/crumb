package syntax

import "github.com/odvcencio/gotreesitter"

var bashRules = rules{
	aliases:      []string{".bash", ".sh", ".zsh", ".ksh", ".bashrc", ".zshrc", ".profile"},
	lexer:        "Bash",
	continuation: " \\",
	groups:       map[string]groupRule{"program": shellCommand},
}

// shellCommand breaks only a single command with a name and at least two separate arguments.
func shellCommand(s *scan, root *gotreesitter.Node) {
	if root.NamedChildCount() != 1 {
		return
	}
	cmd := root.NamedChild(0)
	if cmd.Type(s.lang) != "command" || cmd.ChildCount() < 3 || cmd.Child(0).Type(s.lang) != "command_name" {
		return
	}
	g := group{start: s.end(cmd.Child(0)), end: s.end(cmd), inlineEnd: true}
	for i := 1; i < cmd.ChildCount()-1; i++ {
		g.cuts = append(g.cuts, s.end(cmd.Child(i)))
	}
	s.add(g)
}
