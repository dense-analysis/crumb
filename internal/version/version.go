// Package version identifies the release shared by the commands and plugins.
package version

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var number string

// String returns the release tag without the version file's line ending.
func String() string { return strings.TrimSpace(number) }
