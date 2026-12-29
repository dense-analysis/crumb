package dependency

import (
	"slices"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

// Enclose keeps a lock record's adjacent delimiter with the matching end inside a fold.
func (f Format) Enclose(rows []review.Line, first, end int) (int, int) {
	if first >= end || f == "" {
		return first, end
	}
	core := rows[first:end]
	if f == "pipfile.lock" && first > 0 && opensHashes(rows[first-1], core) {
		first--
	}
	if end < len(rows) && f.closesRecord(rows[end], core) {
		end++
	}
	return first, end
}

// opensHashes finds a Pipenv hash list whose closing bracket precedes the version field.
func opensHashes(edge review.Line, core []review.Line) bool {
	if edge.Changed() || strings.TrimSpace(edge.Text) != `"hashes": [` {
		return false
	}
	prefix := review.Indent(edge.Text)
	return slices.ContainsFunc(core, func(row review.Line) bool {
		return row.OnSide(false) && review.Indent(row.Text) == prefix && strings.TrimSpace(row.Text) == "],"
	})
}

// closesRecord matches an unchanged closing delimiter to an opener at the same depth.
func (f Format) closesRecord(edge review.Line, core []review.Line) bool {
	close := strings.TrimSuffix(strings.TrimSpace(edge.Text), ",")
	if edge.Changed() || close != "}" && close != "]" {
		return false
	}
	prefix := review.Indent(edge.Text)
	for _, row := range slices.Backward(core) {
		if !row.OnSide(false) || review.Indent(row.Text) != prefix {
			continue
		}
		text := strings.TrimSuffix(strings.TrimSpace(row.Text), ",")
		if text == close {
			return false
		}
		if f.opensRecord(text, close) {
			return true
		}
	}
	return false
}

// opensRecord limits paired edges to package objects and generated archive lists.
func (f Format) opensRecord(text, close string) bool {
	switch f {
	case "deno.lock", "package-lock.json", "pipfile.lock", "packages.lock.json":
		return close == "}" && strings.HasSuffix(text, `": {`)
	case "uv.lock", "poetry.lock", "pylock.toml":
		return close == "]" && (text == "wheels = [" || text == "files = [")
	case ".terraform.lock.hcl":
		return close == "]" && text == "hashes = ["
	}
	return false
}
