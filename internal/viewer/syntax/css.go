package syntax

var cssRules = rules{
	indent: "  ",
	groups: declarations,
}

var declarations = map[string]groupRule{
	"block": children(0, false),
}
