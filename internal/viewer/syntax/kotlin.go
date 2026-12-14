package syntax

var kotlinRules = rules{
	aliases: []string{".kts"},
	lexer:   "Kotlin",
	wrapper: wrapper{"fun preview() {\n", "\n}"},
}
