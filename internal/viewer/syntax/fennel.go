package syntax

var fennelRules = rules{
	lexer:  "Fennel",
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
