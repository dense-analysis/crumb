package syntax

import "strings"

var matlabRules = rules{
	lexer:        "Matlab",
	redirect:     objectiveC,
	wrapper:      wrapper{after: "\n"},
	ignore:       func(kind, text string) bool { return kind == "line_continuation" },
	continuation: " ...",
}

// objectiveC disambiguates Objective-C messages, directives and literals in .m files.
func objectiveC(source string) string {
	message := strings.HasPrefix(source, "[") && strings.HasSuffix(source, "];") && strings.Contains(source, ":")
	if message || strings.HasPrefix(source, "#import") || strings.HasPrefix(source, "@") || strings.Contains(source, `@"`) {
		return "preview.mm"
	}
	return ""
}
