package syntax

import "strings"

var vRules = rules{
	aliases:  []string{".vsh"},
	lexer:    "V",
	redirect: vDialect,
	wrapper:  wrapper{"fn main() {\n", "\n}"},
	ignore:   func(kind, text string) bool { return kind == "\n" && text == "\n" },
}

// vDialect distinguishes Verilog modules and Coq proofs from V code in .v files.
func vDialect(source string) string {
	keyword, _, _ := strings.Cut(source, " ")
	switch keyword {
	case "assign", "wire", "reg", "always", "endmodule", "initial", "input", "output":
		return "preview.sv"
	case "module":
		if strings.ContainsAny(source, "(;") {
			return "preview.sv"
		}
	case "Require", "Theorem", "Definition", "Lemma", "Inductive", "Proof.", "Qed.":
		return "preview.coq"
	}
	return ""
}
