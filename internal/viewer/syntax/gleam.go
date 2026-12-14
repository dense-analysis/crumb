package syntax

var gleamRules = rules{
	lexer:   "Gleam",
	wrapper: wrapper{"pub fn preview() {\n", "\n}"},
	indent:  "  ",
}
