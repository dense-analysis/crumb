package syntax

var cmakeRules = rules{
	aliases: []string{"cmakelists.txt"},
	lexer:   "CMake",
	indent:  "  ",
	groups: map[string]groupRule{
		"argument_list": children(0, false),
	},
}
