package syntax

var verilogRules = rules{
	aliases: []string{".sv", ".svh", ".vh"},
	wrapper: wrapper{"module preview; initial begin\n", ";\nend endmodule"},
}
