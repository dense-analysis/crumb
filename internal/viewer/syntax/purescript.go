package syntax

var purescriptRules = rules{
	lexer:   "Haskell",
	wrapper: wrapper{"module Preview where\npreview = ", "\n"},
	indent:  "  ",
}
