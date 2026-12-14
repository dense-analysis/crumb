package syntax

var glslRules = rules{
	aliases: []string{".geom", ".tesc", ".tese", ".comp", ".vs", ".fs.glsl", ".vert", ".frag"},
	lexer:   "GLSL",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
