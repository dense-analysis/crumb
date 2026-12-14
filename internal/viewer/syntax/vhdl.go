package syntax

var vhdlRules = rules{
	aliases: []string{".vhd"},
	lexer:   "VHDL",
	wrapper: wrapper{"entity demo is end demo;\narchitecture rtl of demo is begin\nprocess begin\n", ";\nend process; end rtl;"},
}
