package syntax

// Module and checksum previews can contain generated calls in place of directives.
var gomodRules = rules{
	aliases:     []string{"go.mod", "go.sum", "go.work", "go.work.sum"},
	redirect:    callPreview,
	grammarOnly: true,
}
