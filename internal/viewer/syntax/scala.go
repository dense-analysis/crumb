package syntax

var scalaRules = rules{
	aliases: []string{".sbt", ".sc"},
	wrapper: wrapper{"object Preview { def run() = {\n", "\n} }"},
	indent:  "  ",
}
