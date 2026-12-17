package syntax

var nushellRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list_body": children(0, false),
	},
}
