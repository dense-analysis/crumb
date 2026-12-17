package syntax

var cudaRules = rules{
	aliases: []string{".cu", ".cuh"},
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
