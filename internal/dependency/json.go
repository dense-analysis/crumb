package dependency

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

var property = regexp.MustCompile(`^"([^"\\]+)"\s*:\s*(.+)$`)

// object remembers the owner of a JSON field across unchanged context.
type object struct {
	indent int    // Indentation of the opening line.
	key    string // Name of the enclosing field.
	name   string // Recognized installed package, if any.
	pin    string // Resolved version, used to verify archive names.
}

// jsonReader tracks only simple, line-oriented objects in generated files.
type jsonReader struct {
	format Format   // Package manager's file type.
	stack  []object // Enclosing objects in increasing indentation order.
}

// jsonScanner creates an independent reader for each file side.
func jsonScanner(f Format) func() scanner {
	return func() scanner {
		r := jsonReader{format: f}
		return r.read
	}
}

// pop closes objects at this indentation and returns the innermost completed object.
func (r *jsonReader) pop(depth int) object {
	var last object
	for len(r.stack) > 0 && depth <= r.stack[len(r.stack)-1].indent {
		last = r.stack[len(r.stack)-1]
		r.stack = r.stack[:len(r.stack)-1]
	}
	return last
}

// read accepts only whole properties and keeps unrelated JSON fields open.
func (r *jsonReader) read(raw string) []item {
	depth := indent(raw)
	line := strings.TrimSuffix(strings.TrimSpace(raw), ",")
	last := r.pop(depth)
	if line == "}" || line == "]" {
		return attribute(jsonPair, last.name, closing, "")
	}
	var parent object
	if len(r.stack) > 0 {
		parent = r.stack[len(r.stack)-1]
	}
	if line == "{" {
		r.stack = append(r.stack, object{indent: depth})
		return nil
	}
	m := property.FindStringSubmatch(line)
	if m == nil {
		return hashLine(parent, line)
	}
	return r.property(depth, parent, m[1], m[2])
}

// property separates dependency declarations from installed package records.
func (r *jsonReader) property(depth int, parent object, key, value string) []item {
	if value == "{" || value == "[" {
		return r.open(depth, parent, key)
	}
	if r.format == "package-lock.json" && strings.HasPrefix(key, "node_modules/") {
		return compactPackage(key, value)
	}
	if r.declarations(key) {
		return inlineDeclarations(key, value)
	}
	v, ok := quoted(value)
	if !ok || !packageKey.MatchString(key) {
		return nil
	}
	if r.declarations(parent.key) {
		return jsonDeclaration(key, v)
	}
	if len(r.stack) == 0 {
		return nil
	}
	return r.field(&r.stack[len(r.stack)-1], key, v)
}

// inlineDeclarations keeps a compact dependency map in source order.
func inlineDeclarations(group, raw string) []item {
	if !strings.HasPrefix(raw, "{") || !json.Valid([]byte(raw)) {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return nil
	}
	var result []item
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		var value string
		if err != nil || !ok || !packageKey.MatchString(name) || d.Decode(&value) != nil {
			return nil
		}
		entry := jsonDeclaration(name, value)
		if entry == nil {
			return nil
		}
		entry[0].group = group
		result = append(result, entry...)
	}
	return result
}

// open distinguishes installed packages from project metadata and nested maps.
func (r *jsonReader) open(depth int, parent object, key string) []item {
	obj := object{indent: depth, key: key, name: r.owner(parent, key)}
	var result []item
	if r.format == "deno.lock" && (parent.key == "npm" || parent.key == "jsr") {
		obj.name, result = denoPackage(key)
	}
	if !packageKey.MatchString(obj.name) {
		obj.name = ""
	}
	r.stack = append(r.stack, obj)
	if result != nil {
		return result
	}
	if r.format == "package-lock.json" {
		return attribute(jsonPair, obj.name, packageHeader, "")
	}
	return attribute(jsonPair, obj.name, metadata, "")
}

// owner identifies a package by the position of a new object in its parent.
func (r jsonReader) owner(parent object, key string) string {
	switch r.format {
	case "package-lock.json":
		if strings.HasPrefix(key, "node_modules/") || parent.key == "dependencies" {
			return strings.TrimPrefix(key, "node_modules/")
		}
	case "packages.lock.json":
		if parent.key != "" && parent.key != "dependencies" {
			return key
		}
	default:
		return nestedOwner(r.format, parent, key)
	}
	return ""
}

// nestedOwner resolves lockfiles that split identities and versions across objects.
func nestedOwner(f Format, parent object, key string) string {
	switch f {
	case "pipfile.lock":
		if key == "hashes" {
			return parent.name
		}
		if parent.key == "default" || parent.key == "develop" {
			return key
		}
	case "package.resolved":
		if key == "state" {
			return parent.name
		}
	case "flake.lock":
		if key == "locked" {
			return parent.key
		}
	}
	return ""
}

// declarations restricts comparisons to explicit dependency maps.
func (r jsonReader) declarations(key string) bool {
	switch r.format {
	case "package.json", "package-lock.json", "bun.lock":
		switch key {
		case "dependencies", "devDependencies", "optionalDependencies", "peerDependencies", "requires":
			return true
		}
	case "composer.json", "composer.lock":
		return key == "require" || key == "require-dev"
	case "deno.json":
		return key == "imports"
	}
	return false
}

// jsonDeclaration keeps explicit npm aliases and JSR import targets.
func jsonDeclaration(key, v string) []item {
	if safeVersion(v) {
		return pin(jsonPair, key, v)
	}
	protocol, ref, _ := strings.Cut(v, ":")
	if protocol == "npm" || protocol == "jsr" || protocol == "workspace" {
		if !strings.ContainsAny(ref, ":?#") {
			return pin(jsonPair, key, v)
		}
	}
	return nil
}

// field keeps source changes, scripts, platforms, scopes and unknown attributes visible.
func (r jsonReader) field(obj *object, key, v string) []item {
	if r.identity(key) && packageKey.MatchString(v) {
		obj.name = v
		return attribute(jsonPair, obj.name, metadata, "")
	}
	if obj.name == "" {
		return nil
	}
	if r.format == "flake.lock" {
		return flakeField(obj.name, key, v)
	}
	if r.format == "package.resolved" {
		return swiftState(obj.name, key, v)
	}
	switch key {
	case "version":
		if safeVersion(v) {
			obj.pin = v
			return pin(jsonPair, obj.name, v)
		}
	case "resolved":
		return r.resolved(obj, v)
	case "integrity", "contentHash":
		return attribute(jsonPair, obj.name, digest, algorithm(v))
	}
	return nil
}

// swiftState preserves branch and commit changes alongside a SwiftPM release.
func swiftState(name, key, v string) []item {
	switch key {
	case "branch", "revision":
		return pin(jsonPair, name+"."+key, v)
	case "version":
		return pin(jsonPair, name, v)
	}
	return nil
}

// resolved distinguishes NuGet's selected version from npm's archive URL.
func (r jsonReader) resolved(obj *object, v string) []item {
	if r.format == "packages.lock.json" && safeVersion(v) {
		return pin(jsonPair, obj.name, v)
	}
	if r.format == "package-lock.json" {
		return archiveOrigin(jsonPair, obj.name, obj.pin, v)
	}
	return nil
}

// flakeField pairs Nix revisions with content hashes while retaining source attributes.
func flakeField(name, key, v string) []item {
	switch key {
	case "rev":
		return pin(jsonPair, name, v)
	case "narHash":
		return attribute(jsonPair, name, digest, algorithm(v))
	}
	return nil
}

// identity selects the package name field for array-based lockfiles.
func (r jsonReader) identity(key string) bool {
	return r.format == "composer.lock" && key == "name" ||
		r.format == "package.resolved" && (key == "identity" || key == "package")
}

// hashLine recognizes literal hashes inside a Pipfile package's hash list.
func hashLine(parent object, line string) []item {
	if v, ok := quoted(line); ok && parent.key == "hashes" && strings.HasPrefix(v, "sha256:") {
		return attribute(jsonPair, parent.name, digest, "sha256")
	}
	return nil
}

// denoPackage keeps the complete peer-qualified package version.
func denoPackage(key string) (string, []item) {
	name, v, ok := strings.Cut(key[1:], "@")
	if !ok || !safeVersion(v) {
		return "", nil
	}
	name = key[:1] + name
	return name, pin(jsonPair, name, v)
}

// compactPackage accepts inline npm records containing only known fields.
func compactPackage(key, raw string) []item {
	// Only these fields can be elided from an inline record.
	var pkg struct {
		Version   string // Exact resolved pin.
		Resolved  string // Registry archive URL.
		Integrity string // Artifact digest.
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	name := strings.TrimPrefix(key, "node_modules/")
	if decoder.Decode(&pkg) != nil || !json.Valid([]byte(raw)) || !safeVersion(pkg.Version) || !packageKey.MatchString(name) {
		return nil
	}
	result := pin(jsonPair, name, pkg.Version)
	if pkg.Integrity != "" {
		result = append(result, attribute(jsonPair, name, digest, algorithm(pkg.Integrity))...)
	}
	if pkg.Resolved == "" {
		return result
	}
	src := archiveOrigin(jsonPair, name, pkg.Version, pkg.Resolved)
	if src == nil {
		return nil
	}
	return append(result, src...)
}

// bunScanner reads text lock tuples and preserves all package options.
func bunScanner() scanner {
	fallback := jsonScanner("bun.lock")()
	return func(raw string) []item {
		m := property.FindStringSubmatch(strings.TrimSuffix(strings.TrimSpace(raw), ","))
		if m == nil || !strings.HasPrefix(m[2], "[") {
			return fallback(raw)
		}
		return bunPackage(m[1], m[2])
	}
}

// bunPackage compacts plain registry tuples while keeping platform and dependency options.
func bunPackage(name, tuple string) []item {
	var fields []json.RawMessage
	if json.Unmarshal([]byte(tuple), &fields) != nil || len(fields) != 4 || !bytes.Equal(fields[1], []byte(`""`)) {
		return nil
	}
	ref, ok := quoted(string(fields[0]))
	hash, _ := quoted(string(fields[3]))
	if !ok || !strings.HasPrefix(hash, "sha512-") || !strings.HasPrefix(ref, name+"@") {
		return nil
	}
	v := ref[len(name)+1:]
	if !safeVersion(v) {
		return nil
	}
	if string(fields[2]) != "{}" {
		v += " " + string(fields[2])
	}
	return pin(jsonPair, name, v)
}
