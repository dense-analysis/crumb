package syntax

var apexRules = rules{
	aliases: []string{".trigger"},
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
