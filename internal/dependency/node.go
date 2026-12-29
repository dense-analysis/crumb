package dependency

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// algorithm keeps a change of integrity algorithm visible even during an upgrade.
func algorithm(value string) string {
	if prefix, _, ok := strings.Cut(value, "-"); ok && strings.HasPrefix(prefix, "sha") {
		return prefix
	}
	return "hash"
}

// defaultOrigin identifies conventional registry sources for newly added packages.
func defaultOrigin(source string) bool {
	return source == "pypi" || source == "npm" ||
		strings.HasPrefix(source, "registry.npmjs.org/") || strings.HasPrefix(source, "registry.yarnpkg.com/")
}

// archiveOrigin accepts HTTPS tarballs whose basename repeats the exact package and pin.
func archiveOrigin(s style, name, version, raw string) []item {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return nil
	}
	if version == "" || path.Base(u.Path) != path.Base(name)+"-"+version+".tgz" {
		return nil
	}
	return attribute(s, name, origin, u.Host+path.Dir(u.EscapedPath()))
}

// yarnHeader reads a set of classic or Berry selectors for a single package.
func yarnHeader(line string) (string, string) {
	name := ""
	var ranges []string
	for part := range strings.SplitSeq(strings.TrimSuffix(line, ":"), ", ") {
		part = strings.Trim(part, `"'`)
		at := strings.LastIndexByte(part, '@')
		if at <= 0 || !packageKey.MatchString(part[:at]) || name != "" && name != part[:at] {
			return "", ""
		}
		name = part[:at]
		v := strings.TrimPrefix(part[at+1:], "npm:")
		if !safeVersion(v) {
			return "", ""
		}
		ranges = append(ranges, v)
	}
	return name, strings.Join(ranges, ", ")
}

// yarnScanner handles the version, resolution and checksum fields of both Yarn grammars.
func yarnScanner() scanner {
	name, v := "", ""
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		if indent(raw) == 0 && strings.HasSuffix(line, ":") {
			var ranges string
			name, ranges = yarnHeader(line)
			v = ""
			return attribute(plain, name, selector, ranges)
		}
		if name == "" || indent(raw) != 2 {
			return nil
		}
		key, value, _ := strings.Cut(line, " ")
		value = strings.Trim(value, `"'`)
		switch strings.TrimSuffix(key, ":") {
		case "version":
			if safeVersion(value) {
				v = value
				return pin(plain, name, v)
			}
		case "resolved":
			return archiveOrigin(plain, name, v, value)
		case "resolution":
			return yarnResolution(name, v, value)
		case "integrity", "checksum":
			return attribute(plain, name, digest, algorithm(value))
		}
		return nil
	}
}

// yarnResolution accepts only locators that repeat the selected npm package.
func yarnResolution(name, v, value string) []item {
	if value == name+"@npm:"+v {
		return attribute(plain, name, origin, "npm")
	}
	return nil
}

var pnpmKey = regexp.MustCompile(`^['"]?/?(@?[\w.-]+(?:/[\w.-]+)?)[@/]([\w.+-]+(?:\([^'"]+\))*)['"]?:$`)
var pnpmIntegrity = regexp.MustCompile(`^resolution: \{integrity: [\w+/=-]+\}$`)

// pnpmScanner retains peer suffixes, importer constraints and resolved variants.
func pnpmScanner() scanner {
	name, section := "", ""
	return func(raw string) []item {
		line := strings.TrimSpace(raw)
		depth := indent(raw)
		if depth == 0 && line != "" {
			section, name = line, ""
		}
		if depth == 2 {
			name = ""
			if m := pnpmKey.FindStringSubmatch(line); m != nil {
				name = m[1]
				return pin(atVersion, name, m[2])
			}
		}
		if depth == 4 && pnpmIntegrity.MatchString(line) {
			return attribute(atVersion, name, metadata, "")
		}
		if section == "importers:" {
			return importerLine(&name, depth, line)
		}
		return nil
	}
}

// importerLine keeps requested ranges distinct from their resolved versions.
func importerLine(owner *string, depth int, line string) []item {
	if depth == 6 {
		*owner = strings.Trim(strings.TrimSuffix(line, ":"), `"'`)
	}
	if depth == 8 && packageKey.MatchString(*owner) {
		key, value, _ := strings.Cut(line, ": ")
		if (key == "specifier" || key == "version") && safeVersion(value) {
			return pin(yamlPair, *owner+" "+key, value)
		}
	}
	return nil
}
