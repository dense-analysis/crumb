package syntax

var makeRules = rules{
	aliases:      []string{"makefile", "gnumakefile", "bsdmakefile", ".mak", ".mk"},
	lexer:        "Makefile",
	wrapper:      wrapper{after: "\n"},
	continuation: " \\",
	groups:       map[string]groupRule{"prerequisites": children(0, true)},
}
