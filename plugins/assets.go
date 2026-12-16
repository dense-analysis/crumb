// Package plugins shares the packaged CRUMB artwork with the MCP server.
package plugins

import _ "embed"

// Icon is the small CRUMB cookie used in the Codex composer and skill picker.
//
//go:embed crumb/skills/crumb-review/assets/icon.svg
var Icon []byte
