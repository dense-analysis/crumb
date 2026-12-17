package syntax

var clojureRules = rules{
	indent: "  ",
	groups: map[string]groupRule{
		"list_lit": children(1, true),
		"vec_lit":  children(0, false),
	},
}
