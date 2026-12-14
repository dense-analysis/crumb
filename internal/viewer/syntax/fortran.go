package syntax

var fortranRules = rules{
	wrapper:      wrapper{"program preview\n", "\nend program preview\n"},
	ignore:       func(kind, text string) bool { return kind == "&" },
	continuation: " &",
}

// Fixed-form Fortran reserves specific columns for continuation and statement text.
var fixedFortranRules = rules{
	aliases: []string{".f", ".for", ".ftn", ".f77"},
	lexer:   "FortranFixed",
}
