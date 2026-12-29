package dependency

import (
	"fmt"
	"slices"
	"strings"
)

// style selects the punctuation surrounding a displayed dependency.
type style uint8

const (
	plain style = iota
	jsonPair
	tomlPair
	requirement
	yamlPair
	coordinate
	sum
	atVersion
)

// key distinguishes a dependency from namesakes in different groups.
type key struct {
	name  string // Package, module or coordinate, including its namespace.
	style style  // Display convention of this declaration.
	group string // Optional inline group or enclosing declaration.
}

// field separates the pin from supporting attributes of the same record.
type field uint8

const (
	version field = iota
	metadata
	packageHeader
	selector
	origin
	closing
	digest
	variant
)

// item associates a recognized source field with its owning dependency.
type item struct {
	key            // Identity used to match the two sides.
	field   field  // Meaning of this field.
	value   string // Pin, variant or source information.
	release string // Version embedded in an archive name, when available.
}

// pin records a single version or constraint.
func pin(s style, name, value string) []item {
	return []item{{key: key{name: name, style: s}, value: value}}
}

// attribute attaches a field that cannot be folded independently of its owner.
func attribute(s style, name string, kind field, value string) []item {
	if name == "" {
		return nil
	}
	return []item{{key: key{name: name, style: s}, field: kind, value: value}}
}

// delta groups fields in first appearance order, independent of map iteration.
type delta struct {
	order []key         // Order of the original patch.
	edits map[key]*edit // Fields indexed by package and scope.
}

// edit contains all changed fields for one package in a contiguous range.
type edit struct {
	before record // Deleted fields.
	after  record // Inserted fields.
}

// selection keeps the exact source indentation separate from the value being compared.
type selection struct {
	value  string // Resolved pin, constraint or distribution tag.
	indent string // Leading whitespace of the declaration this line replaces.
}

// record collects a side without guessing how multiple versions correspond.
type record struct {
	pins      []selection // Versions, including variants and constraints.
	header    string      // Indentation of a changed package key above a pin.
	named     bool        // Whether the preview also replaces that package key.
	selector  string      // Changed Yarn ranges.
	origin    string      // Registry or archive location to compare.
	ambiguous bool        // Multiple descriptors or sources cannot be assigned to individual pins.
	hashes    []string    // Digest algorithms, without any digest material.
	variants  []selection // Distribution targets for this version.
	release   string      // Unique version on the changed archives, or a conflict marker.
	present   bool        // Includes supporting fields without a version.
}

// add assigns a changed field to the proper side of its package.
func (d *delta) add(i item, old bool, prefix string) {
	if d.edits == nil {
		d.edits = make(map[key]*edit)
	}
	e := d.edits[i.key]
	if e == nil {
		e = &edit{}
		d.edits[i.key] = e
		d.order = append(d.order, i.key)
	}
	r := &e.after
	if old {
		r = &e.before
	}
	if i.field == packageHeader || i.field == selector {
		r.header, r.named = prefix, true
	}
	if i.field == version && r.named {
		prefix, r.named = r.header, false
	}
	r.add(i, prefix)
}

// add keeps the exact pin and any accompanying selectors and distribution targets.
func (r *record) add(i item, prefix string) {
	r.present = true
	switch i.field {
	case version:
		r.pins = append(r.pins, selection{i.value, prefix})
	case selector:
		r.ambiguous = r.ambiguous || r.selector != ""
		r.selector = i.value
	case origin:
		r.ambiguous = r.ambiguous || r.origin != ""
		r.origin = i.value
	case digest:
		r.hashes = append(r.hashes, i.value)
	case variant:
		if r.release != "" && r.release != i.release {
			i.release = "*"
		}
		r.release = i.release
		r.variants = append(r.variants, selection{i.value, prefix})
	}
}

// render leaves the range open if any changed field lacks an explanation.
func (d delta) render(owner key) string {
	var lines []string
	for _, k := range d.order {
		e := d.edits[k]
		if k.group != "" && e.unchanged() {
			continue
		}
		if k.style == sum {
			e.before.mergeSums()
			e.after.mergeSums()
		}
		if !e.archives(&k) || !e.valid() {
			return ""
		}
		if k == owner {
			k.name = "version"
		}
		lines = append(lines, e.lines(k)...)
		lines = append(lines, e.targets(k)...)
	}
	return strings.Join(lines, "\n")
}

// archives labels distribution-only edits separately from a package upgrade.
func (e *edit) archives(k *key) bool {
	a, b := &e.before, &e.after
	if a.release == "*" || b.release == "*" {
		return false
	}
	if len(a.pins)+len(b.pins) > 0 || a.release == "" && b.release == "" {
		return true
	}
	k.name += ".files"
	if a.release == b.release {
		k.group = a.release
		a.pins, b.pins = a.variants, b.variants
		a.variants, b.variants = nil, nil
		return true
	}
	for _, r := range []*record{a, b} {
		if r.release != "" {
			r.pins = []selection{{r.release, r.variants[0].indent}}
		}
	}
	return true
}

// unchanged omits identical entries from an edited inline array.
func (e edit) unchanged() bool {
	a, b := e.before.pins, e.after.pins
	return len(a) == 1 && len(b) == 1 && a[0].value == b[0].value
}

// mergeSums combines matching archive and go.mod hashes without losing lone variants.
func (r *record) mergeSums() {
	archives := make(map[string]bool)
	for _, v := range r.pins {
		archives[v.value] = true
	}
	kept := r.pins[:0]
	for _, v := range r.pins {
		if base, ok := strings.CutSuffix(v.value, "/go.mod"); !ok || !archives[base] {
			kept = append(kept, v)
		}
	}
	r.pins = kept
}

// valid protects same-version hash edits, partial records and registry changes.
func (e edit) valid() bool {
	a, b := e.before, e.after
	if !a.complete() || !b.complete() {
		return false
	}
	if !a.present || !b.present {
		return true
	}
	if a.origin != b.origin || !slices.Equal(a.hashes, b.hashes) {
		return false
	}
	seen := make(map[string]bool)
	for _, v := range a.pins {
		seen[v.value] = true
	}
	for _, v := range b.pins {
		if seen[v.value] {
			return false
		}
	}
	return true
}

// targets reports added and dropped wheel targets without listing shared builds.
func (e edit) targets(k key) []string {
	if !e.before.present || !e.after.present {
		return nil
	}
	var lines []string
	counts := make(map[string]int)
	for _, v := range e.before.variants {
		counts[v.value]++
	}
	for _, v := range e.after.variants {
		if counts[v.value] == 0 {
			lines = append(lines, v.indent+"+ "+k.name+" "+v.value)
		} else {
			counts[v.value]--
		}
	}
	for _, v := range e.before.variants {
		if counts[v.value] > 0 {
			lines = append(lines, v.indent+"- "+k.name+" "+v.value)
			counts[v.value]--
		}
	}
	return lines
}

// complete requires a changed pin before suppressing associated metadata.
func (r record) complete() bool {
	return !r.ambiguous && (!r.present || len(r.pins) != 0)
}

// lines pairs unique versions and marks ambiguous matches as separate changes.
func (e edit) lines(k key) []string {
	a, b := e.before, e.after
	if len(a.pins) == 1 && len(b.pins) == 1 {
		left, right := a.pins[0], b.pins[0]
		return []string{right.indent + k.format(k.transition(left.value, right.value))}
	}
	var lines []string
	for _, v := range a.pins {
		lines = append(lines, v.indent+"- "+k.format(a.qualified(v.value)))
	}
	for _, v := range b.pins {
		lines = append(lines, v.indent+"+ "+k.format(b.qualified(v.value)))
	}
	return lines
}

// transition prints shared qualifiers only once and keeps different ones on both sides.
func (k key) transition(left, right string) string {
	var delimiter string
	switch k.style {
	case coordinate:
		delimiter = "="
	case requirement:
		delimiter = ";"
	case plain:
		delimiter = " // "
	}
	if delimiter != "" {
		before, a, ok := strings.Cut(left, delimiter)
		_, b, _ := strings.Cut(right, delimiter)
		if ok && a == b {
			left = strings.TrimSpace(before)
		}
	}
	return left + " → " + right
}

// qualified preserves source, distribution and selector details for unpaired pins.
func (r record) qualified(v string) string {
	if r.origin != "" && !defaultOrigin(r.origin) {
		v += " @" + r.origin
	}
	if len(r.variants) > 0 {
		tags := make([]string, len(r.variants))
		for i, target := range r.variants {
			tags[i] = target.value
		}
		return v + " [" + strings.Join(tags, ", ") + "]"
	}
	if r.selector == "" || r.selector == v {
		return v
	}
	return r.selector + " (" + v + ")"
}

// format renders one entry in the surrounding file's notation.
func (k key) format(value string) string {
	switch k.style {
	case jsonPair:
		if k.group != "" {
			return fmt.Sprintf("%q: {%q: %q}", k.group, k.name, value)
		}
		return fmt.Sprintf("%q: %q", k.name, value)
	case tomlPair:
		if k.group != "" {
			value = k.group + " [" + value + "]"
		}
		return fmt.Sprintf("%s = %q", k.name, value)
	case requirement:
		if k.group != "" {
			return fmt.Sprintf("%s = [%q]", k.group, k.name+value)
		}
		return k.name + value
	case yamlPair:
		return k.name + ": " + value
	case coordinate:
		return k.name + ":" + value
	case atVersion:
		return k.name + "@" + value
	}
	return k.name + " " + value
}
