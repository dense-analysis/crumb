package syntax

var xmlRules = rules{
	aliases: []string{
		".xaml", ".axaml", ".svg", ".xsd", ".xslt", ".xsl",
		".csproj", ".fsproj", ".vbproj", ".props", ".targets", ".resx", ".plist", ".pom", ".ui",
	},
	lexer:  "XML",
	indent: "  ",
	groups: map[string]groupRule{
		"STag":         children(1, false),
		"EmptyElemTag": children(1, false),
	},
}
