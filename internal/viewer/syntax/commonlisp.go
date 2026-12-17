package syntax

var commonlispRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list_lit": children(1, true),
	},
}
