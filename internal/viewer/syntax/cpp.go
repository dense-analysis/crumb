package syntax

var cppRules = rules{
	aliases: []string{".hh", ".hxx", ".cxx", ".ipp", ".inl", ".tpp", ".ixx", ".cppm", ".cc", ".hpp"},
	lexer:   "C++",
	wrapper: wrapper{"void preview() {\n", ";\n}"},
}
