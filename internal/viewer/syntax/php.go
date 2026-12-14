package syntax

var phpRules = rules{
	aliases: []string{".phtml", ".php3", ".php4", ".php5", ".php7", ".php8"},
	lexer:   "PHP",
	wrapper: wrapper{"<?php\n", ";\n"},
}
