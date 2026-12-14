package syntax

import "regexp"

var javascriptRules = rules{
	aliases: []string{".es", ".es6", ".esm", ".jsm"},
	groups:  jsxElements,
}

var jsxElements = map[string]groupRule{
	"jsx_opening_element":      children(1, false),
	"jsx_self_closing_element": children(1, false),
}

var callNotation = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]*\(`)

// callPreview selects JavaScript for call-shaped summaries of configuration changes.
func callPreview(source string) string {
	if callNotation.MatchString(source) {
		return "preview.js"
	}
	return ""
}
