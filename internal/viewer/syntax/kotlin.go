package syntax

var kotlinRules = rules{
	aliases: []string{".kts"},
	wrapper: wrapper{"fun preview() {\n", "\n}"},
}
