package syntax

var janetRules = rules{
	lexer:  "Janet",
	indent: "  ",
	groups: map[string]groupRule{
		"par_tup_lit": children(1, true),
	},
}
