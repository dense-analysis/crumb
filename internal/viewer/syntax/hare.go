package syntax

var hareRules = rules{
	lexer:   "Hare",
	wrapper: wrapper{"fn preview() void = {\n", ";\n};"},
}
