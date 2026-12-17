package syntax

var javaRules = rules{
	aliases: []string{".jsh"},
	wrapper: wrapper{"class Preview { void preview() {\n", ";\n} }"},
}
