package dependency

import (
	"regexp"
	"strings"
)

var pythonSpec = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*)(\[[a-zA-Z0-9_., -]+\])?\s*((?:[~<>=!]=?|===)\s*[a-zA-Z0-9*.+!_-]+(?:\s*,\s*[~<>=!]=?\s*[a-zA-Z0-9*.+!_-]+)*)?(\s*;\s*.+)?$`)
var pipHash = regexp.MustCompile(`(?:^|\s+)--hash(?:=|\s+)([a-zA-Z0-9]+):[[:xdigit:]]+\b`)

// pythonPin preserves extras, operators, version ranges and environment markers.
func pythonPin(text, group string) []item {
	m := pythonSpec.FindStringSubmatch(text)
	if m == nil || strings.ContainsAny(text, "#\\") || strings.Contains(text, "://") {
		return nil
	}
	value := m[2] + m[3] + m[4]
	if value == "" && group == "" {
		return nil
	}
	return []item{{key: key{name: m[1], style: requirement, group: group}, value: value}}
}

// requirementsScanner accepts hash continuations only after a recognized requirement.
func requirementsScanner() scanner {
	owner := ""
	return func(raw string) []item {
		line, more := strings.CutSuffix(strings.TrimSpace(raw), `\`)
		line = strings.TrimSpace(line)
		spec := strings.TrimSpace(pipHash.ReplaceAllString(line, ""))
		previous := owner
		if !more {
			owner = ""
		}
		var result []item
		if previous == "" {
			result = pythonPin(spec, "")
			if len(result) == 0 {
				return nil
			}
			previous = result[0].name
		} else if spec != "" {
			return nil
		}
		if more {
			owner = previous
		}
		for _, m := range pipHash.FindAllStringSubmatch(line, -1) {
			result = append(result, attribute(requirement, previous, digest, m[1])...)
		}
		return result
	}
}

// setupScanner restricts setuptools requirements to the appropriate option lists.
func setupScanner() scanner {
	section, active := "", false
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") {
			section, active = line, false
		} else if indent(raw) == 0 && line != "" {
			active = section == "[options]" && strings.TrimSpace(strings.TrimSuffix(line, "=")) == "install_requires" ||
				section == "[options.extras_require]" && strings.HasSuffix(line, "=")
		} else if active {
			return pythonPin(line, "")
		}
		return nil
	}
}
