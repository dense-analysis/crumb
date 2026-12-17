package syntax

var nixRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list_expression": children(0, false),
		"binding_set":     children(0, false),
	},
}
