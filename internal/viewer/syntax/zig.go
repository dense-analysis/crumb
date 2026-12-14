package syntax

var zigRules = rules{
	lexer:   "Zig",
	wrapper: wrapper{"fn preview() void {\n", ";\n}"},
}
