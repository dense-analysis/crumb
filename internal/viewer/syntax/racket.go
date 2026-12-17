package syntax

var racketRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
