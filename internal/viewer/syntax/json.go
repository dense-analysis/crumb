package syntax

import (
	"bytes"
	"encoding/json"

	"github.com/dense-analysis/crumb/internal/review"
)

var jsonRules = rules{
	aliases:  []string{".ipynb", ".jsonld", ".ndjson", ".geojson", ".topojson", ".har"},
	layout:   formatJSON,
	redirect: callPreview,
}

// formatJSON indents valid JSON without re-encoding numbers, keys or escaped strings.
func formatJSON(source string) string {
	var formatted bytes.Buffer
	prefix := review.Indent(source)
	formatted.WriteString(prefix)
	if json.Indent(&formatted, []byte(source), prefix, "  ") != nil {
		return source
	}
	return formatted.String()
}
