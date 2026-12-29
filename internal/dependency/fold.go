// Package dependency builds reversible, local previews of dependency edits.
package dependency

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
)

// Format identifies files that share a dependency grammar.
type Format string

// scanner reads consecutive lines on one side, returning nil for unrecognized rows.
type scanner func(string) []item

// indent measures the source prefix used to distinguish nested fields.
func indent(raw string) int {
	return len(review.Indent(raw))
}

// Detect selects a grammar by basename, independent of the host operating system.
func Detect(name string) Format {
	base := path.Base(strings.ToLower(strings.ReplaceAll(name, `\`, "/")))
	switch {
	case strings.HasPrefix(base, "requirements") && (strings.HasSuffix(base, ".txt") || strings.HasSuffix(base, ".in")):
		return "requirements.txt"
	case strings.HasSuffix(base, ".csproj"), strings.HasSuffix(base, ".fsproj"):
		return "packages.config"
	case strings.HasPrefix(base, "pylock.") && strings.HasSuffix(base, ".toml"):
		return "pylock.toml"
	}
	if factories[Format(base)] != nil {
		return Format(base)
	}
	return ""
}

// Each scanner owns the parsing state for exactly one side of a file.
var factories = map[Format]func() scanner{
	"go.sum": simple(sumLine), "go.work.sum": simple(sumLine),
	"go.mod": modScanner, "requirements.txt": requirementsScanner,
	"pyproject.toml": tomlScanner("pyproject.toml"), "cargo.toml": tomlScanner("cargo.toml"),
	"pipfile": tomlScanner("pipfile"), "setup.cfg": setupScanner,
	"cargo.lock": lockScanner, "poetry.lock": lockScanner, "uv.lock": lockScanner,
	"pylock.toml":  lockScanner,
	"package.json": jsonScanner("package.json"), "package-lock.json": jsonScanner("package-lock.json"),
	"npm-shrinkwrap.json": jsonScanner("package-lock.json"), "composer.json": jsonScanner("composer.json"),
	"composer.lock": jsonScanner("composer.lock"), "pipfile.lock": jsonScanner("pipfile.lock"),
	"packages.lock.json": jsonScanner("packages.lock.json"), "package.resolved": jsonScanner("package.resolved"),
	"deno.json": jsonScanner("deno.json"), "deno.jsonc": jsonScanner("deno.json"),
	"deno.lock": jsonScanner("deno.lock"), "bun.lock": bunScanner,
	"yarn.lock": yarnScanner, "pnpm-lock.yaml": pnpmScanner,
	"pubspec.yaml": pubScanner, "pubspec.lock": pubScanner,
	"gradle.lockfile": simple(gradleLock), "buildscript-gradle.lockfile": simple(gradleLock),
	"build.gradle": simple(gradleLine), "build.gradle.kts": simple(gradleLine),
	"pom.xml": mavenScanner, "packages.config": simple(nugetLine),
	"gemfile": simple(rubyLine), "podfile": simple(rubyLine),
	"gemfile.lock": simple(rubyLock), "podfile.lock": simple(rubyLock),
	"mix.exs": simple(mixLine), "mix.lock": simple(hexLine),
	"package.swift": simple(swiftLine), "flake.lock": jsonScanner("flake.lock"),
	".terraform.lock.hcl": terraformScanner,
}

// simple adapts a stateless line reader to the per-side scanner factory.
func simple(read scanner) func() scanner {
	return func() scanner { return read }
}

// NeedsContext reports whether names or scopes can be outside the hunk.
func (f Format) NeedsContext() bool {
	switch f {
	case "go.sum", "go.work.sum", "requirements.txt", "gradle.lockfile",
		"buildscript-gradle.lockfile", "build.gradle", "build.gradle.kts",
		"gemfile", "podfile", "gemfile.lock", "podfile.lock", "mix.exs", "mix.lock", "packages.config", "package.swift":
		return false
	}
	return f != ""
}

// side tracks one source cursor across hunks with a verified local snapshot.
type side struct {
	source []string // Full source when available.
	read   scanner  // Current table, package or dependency list.
	line   int      // Last source line consumed.
}

// next fills gaps from a matching snapshot, resetting at unknown boundaries.
func (s *side) next(f Format, line int, text string) []item {
	if s.read == nil || line <= s.line || line > s.line+1 && line > len(s.source) {
		s.read = factories[f]()
		s.line = 0
	}
	if line <= len(s.source) {
		for _, before := range s.source[s.line : line-1] {
			s.read(before)
		}
	}
	s.line = line
	return s.read(text)
}

// Fold partitions each hunk into compact replacements and unchanged open runs.
func (f Format) Fold(file review.File, sources [2][]string) {
	sides := [2]side{{source: sources[0]}, {source: sources[1]}}
	for i := range file.Hunks {
		h := &file.Hunks[i]
		rows := h.Blocks[0].Lines
		items := make([][]item, len(rows))
		for j, row := range rows {
			for k := range sides {
				if n := row.Number(k == 1); n > 0 {
					items[j] = sides[k].next(f, n, row.Text)
				}
			}
		}
		h.Blocks = f.blocks(rows, items)
	}
}

// blocks keeps every unrecognized edit visible and bounds the annotation size.
func (f Format) blocks(rows []review.Line, items [][]item) []review.Block {
	const budget = 512 << 10 // Leave room for the artifact's CBOR and review metadata.
	var result []review.Block
	start, used := 0, 0
	for at := 0; at < len(rows) && used < budget; {
		if len(items[at]) == 0 || !rows[at].Changed() || items[at][0].field == closing {
			at++
			continue
		}
		end := runEnd(rows, items, at)
		text := preview(rows[at:end], items[at:end], visiblePackage(rows, items, at))
		if text != "" && used+len(text)+32 <= budget {
			first, last := f.Enclose(rows, at, end)
			if start < first {
				result = append(result, review.Block{Lines: rows[start:first]})
			}
			result = append(result, review.Block{Lines: rows[first:last], Preview: review.Preview{Replacement: text}})
			used += len(text) + 32
			start = last
		}
		at = end
	}
	if start < len(rows) {
		result = append(result, review.Block{Lines: rows[start:]})
	}
	return result
}

// visiblePackage finds an npm package key that will remain above the replacement.
func visiblePackage(rows []review.Line, items [][]item, at int) key {
	depth := indent(rows[at].Text)
	for i := at - 1; i >= 0 && rows[i].Kind == review.Context; i-- {
		if indent(rows[i].Text) >= depth {
			continue
		}
		if len(items[i]) > 0 && items[i][0].field == packageHeader {
			return items[i][0].key
		}
		break
	}
	return key{}
}

// runEnd joins adjacent fields across context only for the same dependency.
func runEnd(rows []review.Line, items [][]item, at int) int {
	end := at + 1
	for i := end; i < len(rows); i++ {
		if !rows[i].Changed() {
			continue
		}
		if len(items[i]) == 0 {
			break
		}
		if i > end && !related(items[end-1][0], items[i][0]) {
			break
		}
		end = i + 1
	}
	return end
}

// related allows intervening context for auxiliary attributes, never two declarations.
func related(a, b item) bool {
	return a.key == b.key && (a.field == digest || b.field == digest || b.field == variant)
}

// preview compares both changed sides because the replacement describes both pins.
func preview(rows []review.Line, items [][]item, owner key) string {
	var changes delta
	size := 0
	for i, row := range rows {
		if row.Changed() {
			size += 1 + compression.Size(row.Text)
			prefix := review.Indent(row.Text)
			for _, entry := range items[i] {
				changes.add(entry, row.Kind == review.Removed, prefix)
			}
		}
	}
	text := changes.render(owner)
	if !utf8.ValidString(text) || compression.Size(text) >= size {
		return ""
	}
	return text
}
