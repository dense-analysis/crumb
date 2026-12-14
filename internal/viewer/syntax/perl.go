package syntax

var perlRules = rules{
	aliases: []string{".t", ".psgi"},
	lexer:   "Perl",
	wrapper: wrapper{"sub preview {\n", ";\n}"},
}
