package syntax

import (
	"bytes"
	"encoding/json"
)

var jsonRules = rules{
	aliases:  []string{".ipynb", ".jsonld", ".ndjson", ".geojson", ".topojson", ".har"},
	lexer:    "JSON",
	layout:   formatJSON,
	redirect: callPreview,
}

// formatJSON indents valid JSON without re-encoding numbers, keys or escaped strings.
func formatJSON(source string) string {
	var formatted bytes.Buffer
	if json.Indent(&formatted, []byte(source), "", "  ") != nil {
		return source
	}
	return formatted.String()
}
