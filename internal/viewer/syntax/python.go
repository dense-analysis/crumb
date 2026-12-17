package syntax

var pythonRules = rules{
	aliases: []string{".pyi", ".pyw", ".gyp", ".gypi"},
	wrapper: wrapper{"def preview():\n    ", "\n"},
}
