package syntax

var dRules = rules{
	aliases: []string{".di"},
	lexer:   "D",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
