package syntax

var rubyRules = rules{
	aliases: []string{".ru", ".gemspec", "gemfile", "rakefile", "vagrantfile", "podfile"},
	lexer:   "Ruby",
	wrapper: wrapper{"def preview\n", "\nend"},
}
