package syntax

var typescriptRules = rules{
	aliases: []string{".mts", ".cts"},
	lexer:   "TypeScript",
	wrapper: wrapper{"function preview() {\n", "\n}"},
}
