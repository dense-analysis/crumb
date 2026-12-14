package syntax

var racketRules = rules{
	lexer:  "Racket",
	indent: "  ",
	groups: map[string]groupRule{
		"list": children(1, true),
	},
}
