package syntax

var perlRules = rules{
	aliases: []string{".t", ".psgi"},
	wrapper: wrapper{"sub preview {\n", ";\n}"},
}
