package dependency

import (
	"regexp"
	"strings"
)

var sumPattern = regexp.MustCompile(`^([a-zA-Z0-9._~+/-]+) (v[0-9][a-zA-Z0-9.+-]*(?:/go\.mod)?) h1:[A-Za-z0-9+/]+=*$`)
var modPattern = regexp.MustCompile(`^(require\s+)?([a-zA-Z0-9._~+/-]+)\s+(v[0-9][a-zA-Z0-9.+-]*)(\s+// indirect)?$`)

// sumLine keeps a go.mod-only checksum distinct from a module archive.
func sumLine(raw string) []item {
	m := sumPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return nil
	}
	return pin(sum, m[1], m[2])
}

// modScanner preserves indirect markers and leaves other Go directives open.
func modScanner() scanner {
	inRequire := false
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		switch line {
		case "require (":
			inRequire = true
		case ")":
			inRequire = false
		}
		m := modPattern.FindStringSubmatch(line)
		if m == nil || !inRequire && m[1] == "" {
			return nil
		}
		return pin(plain, m[1]+m[2], m[3]+m[4])
	}
}
