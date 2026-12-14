package syntax

var gdscriptRules = rules{
	lexer:   "GDScript",
	wrapper: wrapper{"func preview():\n    ", "\n"},
}
