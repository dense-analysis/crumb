package syntax

var arduinoRules = rules{
	aliases: []string{".pde"},
	lexer:   "Arduino",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
