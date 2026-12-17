package syntax

var fennelRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
