package syntax

var hclRules = rules{
	wrapper: wrapper{before: "preview = "},
	aliases: []string{".tfvars", ".tftest.hcl", ".tf", ".hcl"},
	lexer:   "HCL",
	groups:  map[string]groupRule{"tuple": bracketed, "object": bracketed},
	indent:  "  ",
}
