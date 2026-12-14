package syntax

var schemeRules = rules{
	lexer:  "Scheme",
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
