package syntax

var haskellRules = rules{
	aliases: []string{".hs-boot"},
	wrapper: wrapper{"preview = ", "\n"},
}
