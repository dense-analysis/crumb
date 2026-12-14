package syntax

var markdownRules = rules{
	layout:  preserve,
	aliases: []string{".mdx", ".rmd", ".qmd", ".markdown", ".mdown", ".mkd"},
	lexer:   "markdown",
}
