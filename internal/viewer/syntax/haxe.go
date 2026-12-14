package syntax

var haxeRules = rules{
	lexer:   "Haxe",
	wrapper: wrapper{"class Preview { function run() {\n", ";\n} }"},
}
