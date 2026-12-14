package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

// binding links a declaration to its uses in the new source.
type binding struct {
	name     string // Identifier spelling in the patch.
	kind     string // Declaration form used in binding hints.
	line     int    // One-based declaration line in the new file.
	uses     []int  // New-file line numbers that reference the declaration.
	topLevel bool   // Whether the name can be resolved across hunks.
}

// bindingParser applies a language's scope rules to source fragments and proposed replacements.
type bindingParser interface {
	index(source string, rows []int, unresolved map[string][]int, boundaries map[int]bool) []binding
	preview(source string) func(binding) bool
}

// parserForBindings selects only languages with explicit declaration and scope analysis.
func parserForBindings(path string) bindingParser {
	if filepath.Ext(path) == ".go" {
		return goBindingParser{}
	}
	if entry := scriptLanguage(path); entry != nil {
		return scriptBindingParser{entry}
	}
	return nil
}

// indexSource indexes the new side of a patch while keeping hunk-local names separate.
func indexSource(file review.File) ([]binding, map[int]bool) {
	parser := parserForBindings(file.Path())
	if parser == nil {
		return nil, nil
	}
	var bindings []binding
	boundaries := make(map[int]bool)
	unresolved := make(map[string][]int)
	for _, hunk := range file.Hunks {
		source, rows := newSource(hunk)
		if len(rows) == 0 {
			continue
		}
		declared := parser.index(source, rows, unresolved, boundaries)
		if len(bindings) == 0 {
			bindings = declared
		} else {
			bindings = append(bindings, declared...)
		}
	}
	resolveNames(bindings, unresolved)
	return bindings, boundaries
}

// indexSnapshot uses the matched file directly with its original one-based line numbers.
func indexSnapshot(path, source string) ([]binding, map[int]bool) {
	parser := parserForBindings(path)
	if parser == nil {
		return nil, nil
	}
	boundaries := make(map[int]bool)
	unresolved := make(map[string][]int)
	bindings := parser.index(source, nil, unresolved, boundaries)
	resolveNames(bindings, unresolved)
	return bindings, boundaries
}

// resolveNames links unresolved uses only to unambiguous top-level declarations.
func resolveNames(bindings []binding, unresolved map[string][]int) {
	if len(unresolved) == 0 {
		return
	}
	unique := make(map[string]int)
	for i, b := range bindings {
		if !b.topLevel || len(unresolved[b.name]) == 0 {
			continue
		}
		if _, exists := unique[b.name]; exists {
			unique[b.name] = -1
		} else {
			unique[b.name] = i
		}
	}
	for name, index := range unique {
		if index >= 0 {
			bindings[index].uses = append(bindings[index].uses, unresolved[name]...)
		}
	}
}

// newSource reconstructs the new side of a hunk and maps parser rows back to file positions.
func newSource(hunk review.Hunk) (string, []int) {
	var source strings.Builder
	var lines []int
	for _, block := range hunk.Blocks {
		for _, line := range block.Lines {
			if line.New != 0 {
				source.WriteString(line.Text)
				source.WriteByte('\n')
				lines = append(lines, line.New)
			}
		}
	}
	return source.String(), lines
}

// bindingHints returns declaration hints and external inputs used by the window.
func bindingHints(bindings []binding, lines []review.Line) ([]string, []string) {
	first, last := review.NewLineRange(lines)
	var hints []string
	var inputs []string
	for _, b := range bindings {
		if len(b.uses) == 0 {
			continue
		}
		if b.line >= first && b.line <= last {
			hints = append(hints, fmt.Sprintf("%s@%d:%v", b.name, b.line, b.uses[:min(len(b.uses), 6)]))
			continue
		}
		for _, use := range b.uses {
			if use >= first && use <= last {
				inputs = append(inputs, b.name)
				break
			}
		}
	}
	return hints, inputs
}

// externalBindings finds declarations in the proposed fold that are used outside it.
func externalBindings(bindings []binding, lines []review.Line) []binding {
	if len(bindings) == 0 {
		return nil
	}
	hidden := make(map[int]bool, len(lines))
	for _, row := range lines {
		hidden[row.New] = true
	}
	var required []binding
	for _, b := range bindings {
		if !hidden[b.line] {
			continue
		}
		for _, use := range b.uses {
			if !hidden[use] {
				required = append(required, b)
				break
			}
		}
	}
	return required
}

// missingBindings lists required names the replacement fails to declare in the right scope.
func missingBindings(path string, bindings []binding, lines []review.Line, replacement string) []string {
	if replacement == "" {
		return nil
	}
	required := externalBindings(bindings, lines)
	if len(required) == 0 {
		return nil
	}

	parser := parserForBindings(path)
	if parser == nil {
		return nil
	}
	declares := parser.preview(replacement)
	var missing []string
	for _, b := range required {
		if !declares(b) {
			missing = append(missing, b.name)
		}
	}
	return missing
}
