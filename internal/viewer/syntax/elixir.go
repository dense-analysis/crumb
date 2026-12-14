package syntax

var elixirRules = rules{
	lexer:   "Elixir",
	aliases: []string{".elixir"},
	wrapper: wrapper{"defmodule Preview do\ndef run do\n", "\nend\nend"},
	indent:  "  ",
}
