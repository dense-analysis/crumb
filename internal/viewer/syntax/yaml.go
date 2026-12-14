package syntax

var yamlRules = rules{
	aliases: []string{".yml", ".yaml", ".clang-format", ".clang-tidy"},
	lexer:   "YAML",
	indent:  "  ",
}
