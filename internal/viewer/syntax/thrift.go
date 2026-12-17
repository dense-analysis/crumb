package syntax

var thriftRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"struct_definition": children(1, false),
	},
}
