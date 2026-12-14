package syntax

var json5Rules = rules{
	aliases: []string{".jsonc", ".json5", ".eslintrc", ".babelrc", ".prettierrc", ".swcrc", ".webmanifest", ".code-workspace"},
	lexer:   "JSON",
	indent:  "  ",
}
