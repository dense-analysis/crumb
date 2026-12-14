package syntax

var haskellRules = rules{
	aliases: []string{".hs-boot"},
	lexer:   "Haskell",
	wrapper: wrapper{"preview = ", "\n"},
}
