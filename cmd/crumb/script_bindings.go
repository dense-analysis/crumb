package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// scriptLanguage returns the binding grammar for a supported script path or nil.
func scriptLanguage(path string) *grammars.LangEntry {
	switch filepath.Ext(path) {
	case ".js", ".jsx", ".cjs", ".mjs", ".ts", ".tsx", ".mts", ".cts", ".py", ".pyi":
		return grammars.DetectLanguage(filepath.Base(path))
	}
	return nil
}

// scriptBindingParser uses the selected script grammar for source and replacement checks.
type scriptBindingParser struct {
	entry *grammars.LangEntry // Grammar selected from the source filename.
}

// preview reports whether the replacement exposes each required script binding.
func (p scriptBindingParser) preview(source string) func(binding) bool {
	names := make(map[string]string)
	for _, declared := range p.index(source, nil, nil, nil) {
		if declared.topLevel {
			names[declared.name] = declared.kind
		}
	}
	return func(b binding) bool { return names[b.name] == b.kind }
}

// index collects script declarations and records unresolved uses and boundaries when requested.
func (p scriptBindingParser) index(text string, lines []int, unresolved map[string][]int, boundaries map[int]bool) []binding {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	source := []byte(text)
	tree, err := p.entry.ParseStrict(ctx, source)
	if tree == nil {
		return nil
	}
	defer tree.Release()
	if err != nil || unresolved == nil && tree.RootNode().HasErrorOrMissing() {
		return nil
	}
	index := scriptIndex{
		source: source, language: tree.Language(), lines: lines,
		unresolved: unresolved, scopes: []map[string]int{{}},
	}
	root := tree.RootNode()
	if boundaries != nil && !root.HasErrorOrMissing() {
		index.markBoundaries(root, boundaries)
	}
	index.visit(root)
	return index.bindings
}

// scriptIndex resolves names in nested lexical scopes of one script fragment.
type scriptIndex struct {
	source     []byte                 // Text from which identifier names are read.
	language   *gotreesitter.Language // Grammar for field and node names.
	lines      []int                  // Optional mapping to new-file line numbers.
	unresolved map[string][]int       // Uses to resolve against other hunks.
	bindings   []binding              // Declared names and their references.
	scopes     []map[string]int       // Binding index per name, with -1 for shadowing parameters.
}

// markBoundaries records the ends of top-level statements for splitting diff windows.
func (s *scriptIndex) markBoundaries(root *gotreesitter.Node, boundaries map[int]bool) {
	for index := range root.NamedChildCount() {
		end := int(root.NamedChild(index).EndPoint().Row)
		if s.lines == nil {
			boundaries[end+1] = true
		} else if end < len(s.lines) {
			boundaries[s.lines[end]] = true
		}
	}
}

// lineAt maps a syntax node to its new-file line or its relative snippet line.
func (s *scriptIndex) lineAt(node *gotreesitter.Node) int {
	row := int(node.StartPoint().Row)
	if row < len(s.lines) {
		return s.lines[row]
	}
	return row + 1
}

// declare registers names introduced by a declaration or destructuring pattern.
func (s *scriptIndex) declare(node *gotreesitter.Node, kind string) {
	language := s.language
	if node == nil {
		return
	}
	switch node.Type(language) {
	case "identifier", "shorthand_property_identifier_pattern":
		name := node.Text(s.source)
		scope := s.scopes[len(s.scopes)-1]
		if kind == "parameter" {
			scope[name] = -1
			return
		}
		scope[name] = len(s.bindings)
		s.bindings = append(s.bindings, binding{name: name, kind: kind, line: s.lineAt(node), topLevel: len(s.scopes) == 1})
	case "pair_pattern":
		s.declare(node.ChildByFieldName("value", language), kind)
	case "assignment_pattern", "object_assignment_pattern", "rest_pattern", "required_parameter",
		"optional_parameter", "typed_parameter", "default_parameter":
		s.declare(node.NamedChild(0), kind)
	case "array_pattern", "object_pattern", "pattern_list", "tuple_pattern",
		"list_pattern", "formal_parameters", "parameters":
		for index := range node.NamedChildCount() {
			s.declare(node.NamedChild(index), kind)
		}
	}
}

// visit follows statement execution order so initializers resolve before newly introduced names.
func (s *scriptIndex) visit(node *gotreesitter.Node) {
	language := s.language
	if node == nil {
		return
	}
	switch node.Type(language) {
	case "statement_block", "function_declaration", "function_expression", "arrow_function",
		"method_definition", "function_definition", "class_definition", "lambda":
		s.scopes = append(s.scopes, make(map[string]int))
		defer func() { s.scopes = s.scopes[:len(s.scopes)-1] }()
		s.declare(node.ChildByFieldName("parameters", language), "parameter")
		s.declare(node.ChildByFieldName("parameter", language), "parameter")
	case "variable_declarator":
		s.visit(node.ChildByFieldName("value", language))
		s.declare(node.ChildByFieldName("name", language), "variable")
		return
	case "assignment":
		s.assignment(node)
		return
	case "identifier", "shorthand_property_identifier":
		s.use(node)
	}
	for index := range node.NamedChildCount() {
		s.visit(node.NamedChild(index))
	}
}

// assignment treats an attribute or subscript target as a use of its containing object.
func (s *scriptIndex) assignment(node *gotreesitter.Node) {
	language := s.language
	s.visit(node.ChildByFieldName("right", language))
	target := node.ChildByFieldName("left", language)
	if target != nil && (target.Type(language) == "attribute" || target.Type(language) == "subscript") {
		s.visit(target)
	} else {
		s.declare(target, "assignment")
	}
}

// use records a lexical reference while ignoring property names and shadowing parameters.
func (s *scriptIndex) use(node *gotreesitter.Node) {
	language := s.language
	parent := node.Parent()
	if parent != nil && parent.Type(language) == "attribute" && parent.ChildByFieldName("attribute", language) == node {
		return
	}
	name := node.Text(s.source)
	for depth := len(s.scopes) - 1; depth >= 0; depth-- {
		if index, found := s.scopes[depth][name]; found {
			if index >= 0 {
				s.bindings[index].uses = append(s.bindings[index].uses, s.lineAt(node))
			}
			return
		}
	}
	if s.unresolved != nil {
		s.unresolved[name] = append(s.unresolved[name], s.lineAt(node))
	}
}
