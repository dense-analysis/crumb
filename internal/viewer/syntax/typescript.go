package syntax

var typescriptRules = rules{
	aliases: []string{".mts", ".cts"},
	wrapper: wrapper{"function preview() {\n", "\n}"},
}
