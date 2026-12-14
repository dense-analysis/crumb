package syntax

// COBOL copybooks and fixed-format source can reserve columns for continuation and sequence numbers.
var cobolRules = rules{
	aliases: []string{".cobol", ".cbl", ".cpy"},
	lexer:   "COBOL",
	layout:  preserve,
}
