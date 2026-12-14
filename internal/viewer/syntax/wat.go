package syntax

var watRules = rules{
	lexer:  "WebAssembly Text Format",
	indent: "  ",
	groups: map[string]groupRule{
		"expr1_plain": children(1, true),
	},
}
