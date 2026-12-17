package syntax

var elixirRules = rules{
	aliases: []string{".elixir"},
	wrapper: wrapper{"defmodule Preview do\ndef run do\n", "\nend\nend"},
	indent:  "  ",
}
