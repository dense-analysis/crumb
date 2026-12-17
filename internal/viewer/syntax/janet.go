package syntax

var janetRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"par_tup_lit": children(1, true),
	},
}
