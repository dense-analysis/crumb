package syntax

import (
	"strings"

	"github.com/odvcencio/gotreesitter/grammars"
)

var dockerfileRules = rules{
	aliases: []string{"dockerfile", "containerfile", ".dockerfile"},
	lexer:   "Docker",
	layout:  formatDockerfile,
}

// formatDockerfile wraps only shell-form RUN instructions that parse as one simple command.
func formatDockerfile(source string) string {
	word, command, ok := strings.Cut(source, " ")
	if !ok || !strings.EqualFold(word, "RUN") || strings.HasPrefix(strings.TrimSpace(command), "[") {
		return source
	}
	shell := language{rules: bashRules, entry: grammars.DetectLanguageByName("bash")}
	return word + " " + shell.format(command)
}

// dockerVariant recognizes environment-specific build files such as Dockerfile.dev.
func dockerVariant(name string) bool {
	return strings.HasPrefix(name, "dockerfile.") || strings.HasPrefix(name, "containerfile.")
}
