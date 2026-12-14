package syntax

var juliaRules = rules{
	lexer:   "Julia",
	wrapper: wrapper{"function preview()\n", "\nend"},
}
