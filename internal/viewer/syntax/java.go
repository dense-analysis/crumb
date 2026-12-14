package syntax

var javaRules = rules{
	aliases: []string{".jsh"},
	lexer:   "Java",
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
