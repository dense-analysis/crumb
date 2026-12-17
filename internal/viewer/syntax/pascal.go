package syntax

var pascalRules = rules{
	aliases:  []string{".dpr", ".dpk", ".lpr"},
	redirect: puppetManifest,
	wrapper:  wrapper{"program Preview;\nbegin\n", ";\nend."},
}
