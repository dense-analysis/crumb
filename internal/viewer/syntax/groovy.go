package syntax

var groovyRules = rules{
	aliases: []string{".gradle", ".gvy", ".gy", ".gsh", "jenkinsfile"},
	wrapper: wrapper{"def preview() {\n", "\n}"},
}
