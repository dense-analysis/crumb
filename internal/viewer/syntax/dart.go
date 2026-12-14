package syntax

var dartRules = rules{
	lexer:   "Dart",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
	indent:  "  ",
}
