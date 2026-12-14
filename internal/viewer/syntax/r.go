package syntax

var rRules = rules{
	aliases: []string{".r", ".rprofile"},
	lexer:   "R",
	wrapper: wrapper{"preview <- function() {\n", "\n}"},
	indent:  "  ",
}
