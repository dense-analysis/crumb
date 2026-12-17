package syntax

import "path/filepath"

var fortranRules = rules{
	wrapper:      wrapper{"program preview\n", "\nend program preview\n"},
	ignore:       func(kind, text string) bool { return kind == "&" },
	continuation: " &",
}

// fixedFormFortran excludes column-sensitive files from the free-form grammar.
func fixedFormFortran(name string) bool {
	switch filepath.Ext(name) {
	case ".f", ".for", ".ftn", ".f77":
		return true
	}
	return false
}
