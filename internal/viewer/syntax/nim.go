package syntax

var nimRules = rules{
	aliases: []string{".nimble"},
	wrapper: wrapper{"proc preview() =\n  ", "\n"},
	indent:  "  ",
}
