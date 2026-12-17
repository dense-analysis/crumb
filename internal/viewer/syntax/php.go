package syntax

var phpRules = rules{
	aliases: []string{".phtml", ".php3", ".php4", ".php5", ".php7", ".php8"},
	wrapper: wrapper{"<?php\n", ";\n"},
}
