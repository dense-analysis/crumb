package syntax

var luaRules = rules{
	lexer:   "Lua",
	wrapper: wrapper{"function preview()\n", "\nend"},
}
