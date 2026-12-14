package syntax

var awkRules = rules{
	aliases: []string{".gawk", ".mawk"},
	lexer:   "Awk",
	wrapper: wrapper{"BEGIN {\n", "\n}"},
}
