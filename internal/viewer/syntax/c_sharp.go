package syntax

var csharpRules = rules{
	aliases: []string{".csx", ".cake"},
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
