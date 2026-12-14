package syntax

var commonlispRules = rules{
	lexer:  "Common Lisp",
	indent: "  ",
	groups: map[string]groupRule{
		"list_lit": children(1, true),
	},
}
