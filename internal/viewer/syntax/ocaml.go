package syntax

var ocamlRules = rules{
	aliases: []string{".ml", ".mli"},
	lexer:   "OCaml",
	wrapper: wrapper{"let preview = ", "\n"},
	indent:  "  ",
	groups: map[string]groupRule{
		"list_expression":  semicolons,
		"array_expression": semicolons,
	},
}
