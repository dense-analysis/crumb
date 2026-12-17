package syntax

var elispRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
