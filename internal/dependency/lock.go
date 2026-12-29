package dependency

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// lockPackage tracks the exact name and version needed to verify distribution names.
type lockPackage struct {
	name    string // Package from a TOML lock record.
	version string // Version accompanying the files array.
	files   bool   // Inside a distribution list.
}

// lockScanner binds checksums and distribution records to their owning package.
func lockScanner() scanner {
	var pkg lockPackage
	return pkg.read
}

// read keeps unrelated metadata and unrecognized files outside a package preview.
func (p *lockPackage) read(raw string) []item {
	line := strings.TrimSpace(raw)
	if strings.HasPrefix(line, "[") {
		*p = lockPackage{}
		return nil
	}
	key, value, _ := strings.Cut(line, "=")
	v, ok := quoted(strings.TrimSpace(value))
	if !ok {
		return p.lockRow(line)
	}
	switch strings.TrimSpace(key) {
	case "name":
		*p = lockPackage{}
		if packageKey.MatchString(v) {
			p.name = v
		}
		return attribute(tomlPair, p.name, metadata, "")
	case "version":
		if safeVersion(v) {
			p.version = v
			return attribute(tomlPair, p.name, version, v)
		}
	case "checksum":
		return attribute(tomlPair, p.name, digest, "checksum")
	}
	return nil
}

// lockRow recognizes generated PyPI records while leaving custom registries open.
func (p *lockPackage) lockRow(line string) []item {
	switch line {
	case `source = { registry = "https://pypi.org/simple" }`:
		return attribute(tomlPair, p.name, origin, "pypi")
	case "files = [", "wheels = [":
		p.files = true
		return attribute(tomlPair, p.name, metadata, "")
	case "]":
		if p.files {
			p.files = false
			return attribute(tomlPair, p.name, closing, "")
		}
	}
	if strings.HasPrefix(line, "{ name = ") {
		return uvDependency(line)
	}
	return p.distribution(line)
}

var uvReference = regexp.MustCompile(`^\{ name = "([\w.-]+)"(?:, version = "([\w.+!-]+)", source = \{ registry = "https://pypi.org/simple" \})?(?:, marker = "([^"\\]+)")? \},?$`)

// uvDependency retains marker conditions and explicit registry selections on graph edges.
func uvDependency(line string) []item {
	m := uvReference.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	v := "*"
	if m[2] != "" {
		v = m[2] + " @pypi"
	}
	if m[3] != "" {
		v += " ; " + m[3]
	}
	return pin(plain, m[1], v)
}

// Accept only the generated wheel and source archive attributes we can account for.
var distribution = regexp.MustCompile(`^(?:sdist = )?\{\s*(url|file)\s*=\s*"([^"\\]+)",\s*hash\s*=\s*"sha256:[a-fA-F0-9]+"(?:,\s*size\s*=\s*[0-9]+)?(?:,\s*upload-time\s*=\s*"[0-9T:.Z+-]+")?\s*\},?$`)

// distribution retains the wheel's build, Python, ABI and platform tags.
func (p lockPackage) distribution(line string) []item {
	m := distribution.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	file := m[2]
	if m[1] == "url" {
		u, err := url.Parse(file)
		if err != nil || u.Scheme != "https" || u.Host != "files.pythonhosted.org" || u.User != nil || u.RawQuery != "" {
			return nil
		}
		file = path.Base(u.Path)
	}
	if p.name == "" || p.version == "" {
		p = archivePackage(file)
	}
	return p.target(file)
}

// archivePackage recovers the owner of a distribution in an isolated wheel hunk.
func archivePackage(file string) lockPackage {
	var name, version string
	if strings.HasSuffix(file, ".whl") {
		var rest string
		name, rest, _ = strings.Cut(file, "-")
		version, _, _ = strings.Cut(rest, "-")
	} else if i := strings.LastIndexByte(file, '-'); i > 0 {
		name = file[:i]
		version = strings.TrimSuffix(strings.TrimSuffix(file[i+1:], ".tar.gz"), ".zip")
	}
	if !packageKey.MatchString(name) || !safeVersion(version) {
		return lockPackage{}
	}
	return lockPackage{name: strings.ReplaceAll(name, "_", "-"), version: version}
}

// target removes only a matching package and version prefix from an archive name.
func (p lockPackage) target(file string) []item {
	normalize := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", "-") }
	if p.name == "" || len(file) <= len(p.name) || normalize(file[:len(p.name)]) != normalize(p.name) {
		return nil
	}
	tail, ok := strings.CutPrefix(file[len(p.name):], "-"+p.version)
	if !ok {
		return nil
	}
	switch {
	case strings.HasPrefix(tail, "-") && strings.HasSuffix(tail, ".whl"):
		tail = tail[1:]
	case tail == ".tar.gz" || tail == ".zip":
		tail = "sdist" + tail
	default:
		return nil
	}
	return []item{{key: key{style: tomlPair, name: p.name}, field: variant, value: tail, release: p.version}}
}
