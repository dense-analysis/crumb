package syntax

var arduinoRules = rules{
	aliases: []string{".pde"},
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
