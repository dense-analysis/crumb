package syntax

var wgslRules = rules{
	lexer:   "WebGPU Shading Language",
	wrapper: wrapper{"fn preview() {\nlet result = ", ";\n}"},
}
