package syntax

var adaRules = rules{
	lexer:   "Ada",
	wrapper: wrapper{"procedure Preview is begin\n", ";\nend Preview;"},
}
