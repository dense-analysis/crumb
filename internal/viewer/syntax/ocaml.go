package syntax

var ocamlRules = rules{
	aliases: []string{".ml", ".mli"},
	wrapper: wrapper{"let preview = ", "\n"},
	indent:  "  ",
	groups: map[string]groupRule{
		"list_expression":  semicolons,
		"array_expression": semicolons,
	},
}
