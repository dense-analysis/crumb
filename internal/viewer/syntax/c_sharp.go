package syntax

var csharpRules = rules{
	aliases: []string{".csx", ".cake"},
	lexer:   "C#",
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
