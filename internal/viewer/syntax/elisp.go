package syntax

var elispRules = rules{
	lexer:  "EmacsLisp",
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
