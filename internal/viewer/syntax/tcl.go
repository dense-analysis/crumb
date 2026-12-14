package syntax

var tclRules = rules{
	aliases:      []string{".tk", ".itcl"},
	lexer:        "Tcl",
	wrapper:      wrapper{after: "\n"},
	continuation: " \\",
	groups:       map[string]groupRule{"word_list": children(0, true)},
}
