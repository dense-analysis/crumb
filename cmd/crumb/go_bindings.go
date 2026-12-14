package main

import (
	"go/ast"
	"go/parser"
	"go/token"
)

// goBindingParser resolves Go identifiers against parser objects, including forward references.
type goBindingParser struct{}

// goDeclaration identifies a name introduced by a Go syntax node.
type goDeclaration struct {
	ident *ast.Ident // Declaring identifier in the syntax tree.
	kind  string     // Declaration keyword or short assignment operator.
}

// goDeclarations calls f for each binding introduced directly by the supplied Go node.
func goDeclarations(node ast.Node, f func(goDeclaration)) {
	switch node := node.(type) {
	case *ast.GenDecl:
		goSpecNames(node, f)
	case *ast.FuncDecl:
		if node.Recv == nil {
			f(goDeclaration{node.Name, "func"})
		}
	case *ast.AssignStmt:
		if node.Tok == token.DEFINE {
			for _, lhs := range node.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && name.Obj != nil && name.Obj.Decl == node {
					f(goDeclaration{name, ":="})
				}
			}
		}
	}
}

// parseGoFragment returns a parsed Go file and the number of lines added to enclose the excerpt.
func parseGoFragment(text string) (*ast.File, *token.FileSet, int) {
	// Try complete files before adding a declaration or statement wrapper.
	for _, wrapper := range []struct {
		prefix string // Synthetic Go source before the fragment.
		suffix string // Source closing the synthetic scope.
		offset int    // Leading lines to subtract from parser positions.
	}{
		{"", "", 0},
		{"package preview\n", "", 1},
		{"package preview\nfunc _() {\n", "\n}", 2},
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "preview.go", wrapper.prefix+text+wrapper.suffix, 0)
		if err == nil {
			return file, fset, wrapper.offset
		}
	}
	return nil, nil, 0
}

// index collects declarations and uses within one fragment and saves unresolved package references.
func (goBindingParser) index(source string, lines []int, unresolved map[string][]int, boundaries map[int]bool) []binding {
	syntax, fset, offset := parseGoFragment(source)
	if syntax == nil {
		return nil
	}
	lineAt := goLineNumbers(syntax, fset, offset, lines, boundaries)
	// indexedBinding links a resolved Go object to its source binding.
	type indexedBinding struct {
		index       int        // Position in the file's binding slice.
		declaration *ast.Ident // Identifier to exclude when counting uses.
	}
	bindings := make([]binding, 0, len(syntax.Decls))
	objects := make(map[*ast.Object]indexedBinding, len(syntax.Decls))
	addDeclaration := func(decl goDeclaration) {
		id := decl.ident
		line := lineAt(id)
		if id.Name == "_" || id.Obj == nil || line == 0 {
			return
		}
		index := len(bindings)
		topLevel := syntax.Scope.Lookup(id.Name) == id.Obj
		bindings = append(bindings, binding{name: id.Name, kind: decl.kind, line: line, topLevel: topLevel})
		objects[id.Obj] = indexedBinding{index, id}
	}
	ast.Inspect(syntax, func(node ast.Node) bool {
		goDeclarations(node, addDeclaration)
		return true
	})
	ast.Inspect(syntax, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			if entry, found := objects[id.Obj]; found && id != entry.declaration {
				line := lineAt(id)
				if line != 0 {
					bindings[entry.index].uses = append(bindings[entry.index].uses, line)
				}
			}
		}
		return true
	})
	if lines != nil {
		recordUnresolved(syntax, lineAt, unresolved)
	}
	return bindings
}

// goLineNumbers records declaration boundaries and returns the original line number of each identifier.
func goLineNumbers(syntax *ast.File, fset *token.FileSet, offset int, lines []int, boundaries map[int]bool) func(*ast.Ident) int {
	lineAt := func(pos token.Pos) int {
		row := fset.PositionFor(pos, false).Line - offset
		if row <= 0 {
			return 0
		}
		if lines == nil {
			return row
		}
		if row > len(lines) {
			return 0
		}
		return lines[row-1]
	}
	if offset != 2 {
		for _, decl := range syntax.Decls {
			if end := lineAt(decl.End()); end > 0 {
				boundaries[end] = true
			}
		}
	}
	return func(id *ast.Ident) int { return lineAt(id.Pos()) }
}

// recordUnresolved saves package references for resolution after all hunks have been indexed.
func recordUnresolved(syntax *ast.File, lineAt func(*ast.Ident) int, unresolved map[string][]int) {
	for _, id := range syntax.Unresolved {
		if line := lineAt(id); line != 0 {
			unresolved[id.Name] = append(unresolved[id.Name], line)
		}
	}
}

// goSpecNames visits value and type declarations in one Go declaration group.
func goSpecNames(node *ast.GenDecl, f func(goDeclaration)) {
	for _, spec := range node.Specs {
		switch spec := spec.(type) {
		case *ast.ValueSpec:
			for _, name := range spec.Names {
				f(goDeclaration{name, node.Tok.String()})
			}
		case *ast.TypeSpec:
			f(goDeclaration{spec.Name, "type"})
		}
	}
}

// preview accepts only declarations visible outside the replacement's own nested blocks.
func (goBindingParser) preview(source string) func(binding) bool {
	names := goPreviewDeclarations(source)
	return func(b binding) bool {
		kind := names[b.name]
		if !b.topLevel && (kind == "var" || kind == ":=") {
			return b.kind == "var" || b.kind == ":="
		}
		return kind == b.kind
	}
}

// goPreviewDeclarations collects direct Go declarations from a file or a synthetic function body.
func goPreviewDeclarations(source string) map[string]string {
	syntax, _, offset := parseGoFragment(source)
	if syntax == nil {
		return nil
	}
	names := make(map[string]string)
	record := func(decl goDeclaration) { names[decl.ident.Name] = decl.kind }
	if offset != 2 {
		for _, decl := range syntax.Decls {
			goDeclarations(decl, record)
		}
		return names
	}
	for _, stmt := range syntax.Decls[0].(*ast.FuncDecl).Body.List {
		if decl, ok := stmt.(*ast.DeclStmt); ok {
			goDeclarations(decl.Decl, record)
		} else {
			goDeclarations(stmt, record)
		}
	}
	return names
}
