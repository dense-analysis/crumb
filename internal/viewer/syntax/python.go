package syntax

var pythonRules = rules{
	aliases: []string{".pyi", ".pyw", ".gyp", ".gypi"},
	lexer:   "Python",
	wrapper: wrapper{"def preview():\n    ", "\n"},
}
