package syntax

var odinRules = rules{
	lexer:   "Odin",
	wrapper: wrapper{"package preview\npreview :: proc() {\n", "\n}"},
}
