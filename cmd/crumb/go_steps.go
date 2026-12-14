package main

import (
	"go/ast"
	"go/token"
	"strings"
)

// goSteps returns complete Go operations and any call sites that can be inferred locally.
func goSteps(lines []string) []stepSpan {
	file, fset, offset := parseGoFragment(strings.Join(lines, "\n") + "\n")
	if file == nil || offset > 1 {
		return nil
	}
	line := func(pos token.Pos) int { return fset.PositionFor(pos, false).Line - 1 - offset }
	var result []stepSpan
	for i, d := range file.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			if d.Tok == token.VAR && line(d.End())-line(d.Pos()) >= 3 {
				span := variableStep(lines, file.Decls[:i], d, line)
				result = append(result, span)
			}
		case *ast.FuncDecl:
			result = append(result, functionSteps(lines, d, line)...)
		}
	}
	return result
}

// variableStep includes a nearby constant when it is used in a package variable initializer.
func variableStep(lines []string, previous []ast.Decl, d *ast.GenDecl, line func(token.Pos) int) stepSpan {
	start, end := line(d.Pos()), line(d.End())+1
	if len(previous) > 0 {
		start = initializerStart(previous[len(previous)-1], d, line)
	}
	if end < len(lines) && lines[end] == "" {
		end++
	}
	span := stepSpan{first: start, end: end}
	if len(d.Specs) != 1 {
		return span
	}
	v := d.Specs[0].(*ast.ValueSpec)
	if len(v.Names) != 1 || len(v.Values) != 1 {
		return span
	}
	call := &goCall{variable: v.Names[0].Name}
	if start < line(d.Pos()) {
		call.prefix = lines[start] + "\n"
	}
	call.args = initializerArgs(v.Values[0], line(d.Pos()), line)
	span.call = call
	return span
}

// initializerStart finds the first line of an initializer and its optional single-line constant.
func initializerStart(previous ast.Decl, d *ast.GenDecl, line func(token.Pos) int) int {
	start := line(d.Pos())
	prev, ok := previous.(*ast.GenDecl)
	if !ok || prev.Tok != token.CONST || len(prev.Specs) != 1 {
		return start
	}
	if line(prev.Pos()) != line(prev.End()) || start-line(prev.End()) > 2 {
		return start
	}
	decl := prev.Specs[0].(*ast.ValueSpec)
	ast.Inspect(d, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && id.Obj != nil && id.Obj.Decl == decl {
			start = line(prev.Pos())
		}
		return true
	})
	return start
}

// initializerArgs collects preceding constants and explicit integer settings used by an initializer.
func initializerArgs(value ast.Expr, start int, line func(token.Pos) int) []string {
	var args []string
	ast.Inspect(value, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			if n.Obj != nil && n.Obj.Kind == ast.Con && line(n.Obj.Pos()) < start {
				addName(&args, n.Name)
			}
		case *ast.KeyValueExpr:
			if lit, ok := n.Value.(*ast.BasicLit); ok && lit.Kind == token.INT {
				addName(&args, lit.Value)
			}
		}
		return true
	})
	return args
}

// functionSteps groups complete statements and derives the calls that can replace them.
func functionSteps(lines []string, d *ast.FuncDecl, line func(token.Pos) int) []stepSpan {
	if d.Body == nil || len(d.Body.List) == 0 {
		return nil
	}
	start, stop := line(d.Body.Lbrace), line(d.Body.Rbrace)
	var body []statement
	for i, node := range d.Body.List {
		s := statement{first: line(node.Pos()), end: line(node.End()) + 1}
		if s.first <= start || s.end > stop {
			continue
		}
		s.classifyGo(d.Body.List[i:], len(body) > 0 && body[len(body)-1].control)
		body = append(body, s)
	}
	scope := strings.TrimSpace(lines[line(d.Pos())])
	steps := bodySteps(lines, scope, body)
	for i := range steps {
		steps[i].call = planGoCall(steps[i], d, line)
	}
	return steps
}

// classifyGo records which statements can share a fold and which must stay at the call site.
func (s *statement) classifyGo(remaining []ast.Stmt, afterControl bool) {
	node := remaining[0]
	switch n := node.(type) {
	case *ast.AssignStmt:
		s.define = n.Tok == token.DEFINE
		s.branch = n.Tok == token.ASSIGN && afterControl
	case *ast.DeclStmt:
		s.define = true
		s.visible = sharedResult(n, remaining)
	case *ast.ReturnStmt:
		s.visible = s.end-s.first <= 2
	case *ast.DeferStmt, *ast.GoStmt:
		s.visible = true
	case *ast.IfStmt:
		s.control = true
		s.guard = earlyReturn(n)
	case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		s.control, s.branch = true, true
	case *ast.ForStmt, *ast.RangeStmt:
		s.control = true
	}
	s.visible = s.visible || exitsProcess(node)
}

// earlyReturn recognizes a guard whose only action is to return from the function.
func earlyReturn(n *ast.IfStmt) bool {
	if len(n.Body.List) != 1 || n.Else != nil {
		return false
	}
	_, ok := n.Body.List[0].(*ast.ReturnStmt)
	return ok
}

// sharedResult keeps a result variable visible when later stages may populate it.
func sharedResult(stmt *ast.DeclStmt, remaining []ast.Stmt) bool {
	decl, ok := stmt.Decl.(*ast.GenDecl)
	if !ok || decl.Tok != token.VAR || len(decl.Specs) != 1 || len(remaining) < 3 {
		return false
	}
	v := decl.Specs[0].(*ast.ValueSpec)
	next, ok := remaining[2].(*ast.AssignStmt)
	return len(v.Values) == 0 && ok && next.Tok == token.DEFINE
}
