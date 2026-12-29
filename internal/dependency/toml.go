package dependency

import (
	"regexp"
	"strings"
)

// quoted returns only simple literal strings with no escape sequences.
func quoted(s string) (string, bool) {
	if len(s) < 2 || s[0] != s[len(s)-1] || s[0] != '"' && s[0] != '\'' {
		return "", false
	}
	value := s[1 : len(s)-1]
	return value, !strings.ContainsAny(value, s[:1]+"\\\r\n")
}

// manifest tracks a TOML dependency table or a multiline array.
type manifest struct {
	format  Format // Manifest grammar.
	table   string // Last section header, including its brackets.
	array   bool   // Inside a recognized dependency list.
	literal string // Multiline string delimiter, if any.
}

// tomlScanner separates supported dependency sections from ordinary project settings.
func tomlScanner(f Format) func() scanner {
	return func() scanner {
		m := manifest{format: f}
		return m.read
	}
}

// read recognizes simple dependency values only in known scopes.
func (m *manifest) read(raw string) []item {
	line := strings.TrimSpace(raw)
	if m.inLiteral(line) {
		return nil
	}
	if strings.HasPrefix(line, "[") {
		m.table, m.array = line, false
		return nil
	}
	if m.array {
		return m.arrayLine(line, "")
	}
	name, value, ok := strings.Cut(line, "=")
	if !ok {
		return nil
	}
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if m.list(name) && strings.HasPrefix(value, "[") {
		return m.arrayLine(strings.TrimSpace(value[1:]), name)
	}
	if m.mapping() && packageKey.MatchString(name) {
		return tomlPin(name, value)
	}
	return nil
}

var versionTable = regexp.MustCompile(`^\{\s*version\s*=\s*"([^"]+)"((?:,\s*(?:features|extras|optional|default-features)\s*=\s*(?:true|false|\[["\w., -]*\]))*)\s*\}$`)

// tomlPin keeps feature selections and optional flags on inline dependency tables.
func tomlPin(name, value string) []item {
	if v, ok := quoted(value); ok && safeVersion(v) {
		return pin(tomlPair, name, v)
	}
	if m := versionTable.FindStringSubmatch(value); m != nil && safeVersion(m[1]) {
		return pin(plain, name+" =", m[1]+m[2])
	}
	return nil
}

// inLiteral excludes examples embedded in multiline TOML values.
func (m *manifest) inLiteral(line string) bool {
	if m.literal != "" {
		if strings.Contains(line, m.literal) {
			m.literal = ""
		}
		return true
	}
	for _, delim := range []string{`"""`, `'''`} {
		if strings.Count(line, delim)%2 != 0 {
			m.literal = delim
			return true
		}
	}
	return false
}

// list selects PEP 621, build, optional and dependency group arrays.
func (m manifest) list(name string) bool {
	if m.format != "pyproject.toml" {
		return false
	}
	switch m.table {
	case "", "[project]":
		return name == "dependencies"
	case "[build-system]":
		return name == "requires"
	case "[dependency-groups]", "[project.optional-dependencies]", "[tool.pdm.dev-dependencies]":
		return packageKey.MatchString(name)
	case "[tool.uv]":
		return name == "dev-dependencies"
	}
	return false
}

var cargoTable = regexp.MustCompile(`^\[(?:workspace\.|target\..+\.)?(?:dev-|build-)?dependencies\]$`)
var poetryTable = regexp.MustCompile(`^\[tool\.poetry\.(?:group\.[\w-]+\.|dev-)?dependencies\]$`)

// mapping recognizes tables whose keys are dependency names.
func (m manifest) mapping() bool {
	switch m.format {
	case "pyproject.toml":
		return poetryTable.MatchString(m.table)
	case "cargo.toml":
		return cargoTable.MatchString(m.table)
	case "pipfile":
		return m.table == "[packages]" || m.table == "[dev-packages]"
	}
	return false
}

// arrayLine consumes an entire list row or leaves it open if any value is ambiguous.
func (m *manifest) arrayLine(line, group string) []item {
	line, end := strings.CutSuffix(line, "]")
	m.array = !end
	var result []item
	for line = strings.TrimSpace(line); line != ""; {
		last := strings.IndexByte(line[1:], line[0]) + 1
		part, ok := quoted(line[:last+1])
		if !ok {
			return nil
		}
		spec := pythonPin(part, group)
		if spec == nil {
			return nil
		}
		result = append(result, spec...)
		line = strings.TrimSpace(line[last+1:])
		if line != "" && line[0] != ',' {
			return nil
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, ","))
	}
	return result
}

var packageKey = regexp.MustCompile(`^@?[[:alnum:]_][-[:alnum:]_./+@]*$`)
var versionPattern = regexp.MustCompile(`^[0-9a-zA-Z*^~<>=!][0-9a-zA-Z*^~<>=!+@_., |()/\[\]-]*$`)

// safeVersion excludes direct references, commands and escaped expressions.
func safeVersion(value string) bool {
	return versionPattern.MatchString(value) && !strings.Contains(value, "/")
}
