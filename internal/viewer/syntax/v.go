package syntax

import "strings"

var vRules = rules{
	aliases:  []string{".vsh"},
	redirect: vDialect,
	wrapper:  wrapper{"fn main() {\n", "\n}"},
	ignore:   func(kind, text string) bool { return kind == "\n" && text == "\n" },
}

// vDialect distinguishes Verilog modules from V code in .v files.
func vDialect(source string) string {
	keyword, _, _ := strings.Cut(source, " ")
	switch keyword {
	case "assign", "wire", "reg", "always", "endmodule", "initial", "input", "output":
		return "preview.sv"
	case "module":
		if strings.ContainsAny(source, "(;") {
			return "preview.sv"
		}
	}
	return ""
}
