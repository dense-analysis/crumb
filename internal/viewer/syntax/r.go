package syntax

var rRules = rules{
	aliases: []string{".r", ".rprofile"},
	wrapper: wrapper{"preview <- function() {\n", "\n}"},
	indent:  "  ",
}
