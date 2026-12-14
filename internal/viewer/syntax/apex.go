package syntax

var apexRules = rules{
	aliases: []string{".trigger"},
	lexer:   "Java",
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
