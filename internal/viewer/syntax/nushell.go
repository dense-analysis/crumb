package syntax

var nushellRules = rules{
	lexer:  "Nu",
	indent: "  ",
	groups: map[string]groupRule{
		"list_body": children(0, false),
	},
}
