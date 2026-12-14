package syntax

var thriftRules = rules{
	lexer:  "Thrift",
	indent: "  ",
	groups: map[string]groupRule{
		"struct_definition": children(1, false),
	},
}
