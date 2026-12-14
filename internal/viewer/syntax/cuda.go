package syntax

var cudaRules = rules{
	aliases: []string{".cu", ".cuh"},
	lexer:   "C++",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
