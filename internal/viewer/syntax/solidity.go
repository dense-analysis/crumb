package syntax

var solidityRules = rules{
	lexer:   "Solidity",
	wrapper: wrapper{"contract Preview { function run() public {\n", ";\n} }"},
}
