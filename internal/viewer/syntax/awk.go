package syntax

var awkRules = rules{
	aliases: []string{".gawk", ".mawk"},
	wrapper: wrapper{"BEGIN {\n", "\n}"},
}
