package syntax

var protoRules = rules{
	lexer:  "Protocol Buffer",
	indent: "  ",
	groups: map[string]groupRule{
		"message_body": children(0, false),
		"enum_body":    children(0, false),
		"service":      children(1, false),
	},
}
