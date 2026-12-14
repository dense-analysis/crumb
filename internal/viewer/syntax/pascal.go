package syntax

var pascalRules = rules{
	aliases:  []string{".dpr", ".dpk", ".lpr"},
	lexer:    "ObjectPascal",
	redirect: puppetManifest,
	wrapper:  wrapper{"program Preview;\nbegin\n", ";\nend."},
}
