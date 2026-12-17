package syntax

var hlslRules = rules{
	aliases: []string{".fxh", ".hlsli"},
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
