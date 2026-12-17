package syntax

var rubyRules = rules{
	aliases: []string{".ru", ".gemspec", "gemfile", "rakefile", "vagrantfile", "podfile"},
	wrapper: wrapper{"def preview\n", "\nend"},
}
