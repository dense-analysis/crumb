package syntax

var htmlRules = rules{
	aliases: []string{".htm", ".xhtml"},
	lexer:   "HTML",
	indent:  "  ",
	groups:  tagAttributes,
}

var tagAttributes = map[string]groupRule{
	"start_tag":        children(1, false),
	"self_closing_tag": children(1, false),
}
