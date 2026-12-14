package syntax

var scalaRules = rules{
	aliases: []string{".sbt", ".sc"},
	lexer:   "Scala",
	wrapper: wrapper{"object Preview { def run() = {\n", "\n} }"},
	indent:  "  ",
}
