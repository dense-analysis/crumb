package syntax

var rustRules = rules{
	lexer:   "Rust",
	wrapper: wrapper{"fn preview() {\n", ";\n}"},
}
