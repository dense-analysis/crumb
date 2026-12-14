package syntax

var hlslRules = rules{
	aliases: []string{".fxh", ".hlsli"},
	lexer:   "HLSL",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
