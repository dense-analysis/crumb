package syntax

var nimRules = rules{
	aliases: []string{".nimble"},
	lexer:   "Nim",
	wrapper: wrapper{"proc preview() =\n  ", "\n"},
	indent:  "  ",
}
