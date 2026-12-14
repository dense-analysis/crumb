package syntax

var groovyRules = rules{
	aliases: []string{".gradle", ".gvy", ".gy", ".gsh", "jenkinsfile"},
	lexer:   "Groovy",
	wrapper: wrapper{"def preview() {\n", "\n}"},
}
