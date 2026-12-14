package syntax

var erlangRules = rules{
	aliases: []string{".escript"},
	lexer:   "Erlang",
	wrapper: wrapper{"preview() ->\n", ".\n"},
}
