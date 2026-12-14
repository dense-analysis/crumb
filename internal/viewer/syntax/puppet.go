package syntax

import "strings"

var puppetRules = rules{
	aliases: []string{".puppet"},
	lexer:   "Puppet",
	indent:  "  ",
}

// puppetManifest recognizes resource attributes in files that also use the Pascal extension.
func puppetManifest(source string) string {
	if strings.Contains(source, "=>") || strings.HasPrefix(source, "class ") || strings.HasPrefix(source, "include ") {
		return "preview.puppet"
	}
	return ""
}
