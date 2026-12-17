package syntax

var watRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"expr1_plain": children(1, true),
	},
}
