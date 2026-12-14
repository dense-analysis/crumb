package main

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// treeSteps returns operations recognized by the source language's syntax tree.
func treeSteps(ctx context.Context, name string, lines []string) []stepSpan {
	entry := grammars.DetectLanguage(path.Base(name))
	if entry == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	src := []byte(strings.Join(lines, "\n") + "\n")
	tree, err := entry.ParseStrict(ctx, src)
	if tree == nil {
		return nil
	}
	defer tree.Release()
	if err != nil || tree.RootNode().HasErrorOrMissing() {
		return nil
	}
	plan := treePlan{lang: tree.Language(), name: entry.Name, lines: lines, src: src}
	plan.walk(tree.RootNode())
	return plan.steps
}

// treePlan discovers operations and their inputs in tree-sitter function bodies.
type treePlan struct {
	lang  *gotreesitter.Language // Grammar for the current file.
	name  string                 // Language name for syntax-specific rules.
	lines []string               // Source rows in hunk coordinates.
	src   []byte                 // Complete text for reading identifier names.
	steps []stepSpan             // Operations in source order.
}

// walk collects top-level function operations without treating nested callbacks as separate plans.
func (p *treePlan) walk(n *gotreesitter.Node) {
	switch n.Type(p.lang) {
	case "function_definition", "function_declaration", "function_item", "method_definition", "arrow_function":
		p.function(n)
		return
	}
	for i := range n.NamedChildCount() {
		p.walk(n.NamedChild(i))
	}
}

// function plans complete statements and attaches the names they read from earlier scopes.
func (p *treePlan) function(n *gotreesitter.Node) {
	lang, lines := p.lang, p.lines
	b := n.ChildByFieldName("body", lang)
	if b == nil || (b.Type(lang) != "block" && b.Type(lang) != "statement_block") {
		return
	}
	var body []statement
	for i := range b.NamedChildCount() {
		node := b.NamedChild(i)
		s := statement{first: int(node.StartPoint().Row), end: int(node.EndPoint().Row) + 1}
		if s.end > len(lines) || s.first <= int(n.StartPoint().Row) {
			continue
		}
		if p.classify(&s, node, i == b.NamedChildCount()-1) {
			body = append(body, s)
		}
	}
	scope := strings.TrimSpace(lines[n.StartPoint().Row])
	steps := bodySteps(lines, scope, body)
	locals := p.localNames(n, b)
	p.recordInputs(b, locals, steps)
	p.steps = append(p.steps, steps...)
}

// classify records statement grouping hints and reports whether the node represents executable code.
func (p *treePlan) classify(s *statement, node *gotreesitter.Node, last bool) bool {
	lang := p.lang
	switch node.Type(lang) {
	case "comment", "line_comment", "block_comment":
		return false
	case "assignment", "let_declaration", "lexical_declaration", "variable_declaration":
		s.define = true
		s.initializer = emptyCall(node.ChildByFieldName("value", lang), lang)
	case "expression_statement":
		s.classifyExpression(node.NamedChild(0), lang)
	case "return_statement":
		s.visible = s.end-s.first <= 2
	case "if_statement", "for_statement", "for_in_statement", "while_statement":
		s.control = true
	default:
		s.visible = p.name == "rust" && last && s.end-s.first == 1
	}
	return true
}

// emptyCall recognizes zero-argument initializers for adjacent collections.
func emptyCall(value *gotreesitter.Node, lang *gotreesitter.Language) bool {
	if value == nil || value.Type(lang) != "call_expression" {
		return false
	}
	args := value.ChildByFieldName("arguments", lang)
	return args != nil && args.NamedChildCount() == 0
}

// classifyExpression distinguishes assignments from multiline expression bodies.
func (s *statement) classifyExpression(child *gotreesitter.Node, lang *gotreesitter.Language) {
	if child != nil {
		s.define = child.Type(lang) == "assignment"
		s.control = strings.HasSuffix(child.Type(lang), "_expression") && s.end-s.first > 1
	}
}

// localNames indexes parameters and direct declarations that later sibling operations can use.
func (p *treePlan) localNames(n, b *gotreesitter.Node) map[string]int {
	lang := p.lang
	locals := make(map[string]int)
	index := func(node *gotreesitter.Node) { p.indexName(node, locals) }
	index(n.ChildByFieldName("parameters", lang))
	// Only declarations that are direct children of this function
	// can escape into a later sibling block. Do not collect loop locals.
	for i := range b.NamedChildCount() {
		child := b.NamedChild(i)
		if child.Type(lang) == "expression_statement" && child.NamedChildCount() > 0 {
			child = child.NamedChild(0)
		}
		switch child.Type(lang) {
		case "lexical_declaration", "variable_declaration":
			for j := range child.NamedChildCount() {
				index(child.NamedChild(j).ChildByFieldName("name", lang))
			}
		case "let_declaration":
			index(child.ChildByFieldName("pattern", lang))
		case "assignment":
			if left := child.ChildByFieldName("left", lang); left != nil && left.Type(lang) == "identifier" {
				index(left)
			}
		}
	}
	return locals
}

// indexName records the source row of each declared name in a parameter or pattern.
func (p *treePlan) indexName(node *gotreesitter.Node, locals map[string]int) {
	if node == nil {
		return
	}
	if node.Type(p.lang) == "identifier" {
		locals[node.Text(p.src)] = int(node.StartPoint().Row)
		return
	}
	for i := range node.NamedChildCount() {
		p.indexName(node.NamedChild(i), locals)
	}
}

// recordInputs adds each referenced input once and excludes names defined by the operation itself.
func (p *treePlan) recordInputs(node *gotreesitter.Node, locals map[string]int, steps []stepSpan) {
	row := int(node.StartPoint().Row)
	switch node.Type(p.lang) {
	case "identifier":
		key := node.Text(p.src)
		if declared, ok := locals[key]; ok {
			for i := range steps {
				s := &steps[i]
				if declared < s.first && row >= s.first && row < s.end && !slices.Contains(s.inputs, key) {
					s.inputs = append(s.inputs, key)
				}
			}
		}
	}
	for i := range node.NamedChildCount() {
		p.recordInputs(node.NamedChild(i), locals, steps)
	}
}
