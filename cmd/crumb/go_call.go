package main

import (
	"go/ast"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
)

// A stand-in may invent the callee, but its arguments and destinations
// must come from this operation. A fragment like "x := func() int" can
// parse as a type expression without describing any work.
func groundedGoCall(source, preview string) bool {
	file, _, offset := parseGoFragment(preview)
	if file == nil {
		return false
	}
	names := goInputNames(source)
	callees := map[*ast.Ident]bool{}
	valid := true
	check := func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			if name := calleeName(n); name != nil {
				callees[name] = true
			}
		case *ast.Ident:
			if !names[n.Name] && !callees[n] {
				valid = false
			}
		case *ast.FuncLit, *ast.FuncType:
			valid = false
		}
		return valid
	}
	inspectGoFragment(file, offset, check)
	return valid && len(callees) > 0
}

// inspectGoFragment visits the original statements or declarations without synthetic wrappers.
func inspectGoFragment(file *ast.File, offset int, check func(ast.Node) bool) {
	if offset == 2 {
		ast.Inspect(file.Decls[0].(*ast.FuncDecl).Body, check)
		return
	}
	for _, decl := range file.Decls {
		ast.Inspect(decl, check)
	}
}

// calleeName returns the called function or method name for a direct call.
func calleeName(call *ast.CallExpr) *ast.Ident {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	}
	return nil
}

// goCall describes the call site reconstructed around a model-suggested name.
// Inputs, destinations and conventional error exits can be copied from the
// syntax tree. Leave other control flow to the general replacement prompt.
type goCall struct {
	args       []string // Ordered argument expressions taken from the operation.
	writes     []string // Outer variables assigned by the operation.
	prefix     string   // Source retained before a variable declaration.
	variable   string   // Package variable initialized by the call, if any.
	receiver   string   // Method receiver including its trailing dot.
	failure    string   // Common early return for a failed call.
	errInScope bool     // Whether the assignment can reuse an existing err.
}

// addName appends a name only if it is absent, preserving first-use order.
func addName(dst *[]string, name string) {
	if !slices.Contains(*dst, name) {
		*dst = append(*dst, name)
	}
}

// Only combine returns with the same leading values and a recognizable
// error expression. Never turn a successful early return into an error.
func failureReturn(r *ast.ReturnStmt) string {
	var values []string
	for i, x := range r.Results {
		if i < len(r.Results)-1 {
			id, ok := x.(*ast.Ident)
			if !ok {
				return ""
			}
			values = append(values, id.Name)
			continue
		}
		if !isErrorResult(x) {
			return ""
		}
		return "return " + strings.Join(append(values, "err"), ", ")
	}
	return ""
}

// isErrorResult recognizes the shared error variable and standard error constructors.
func isErrorResult(x ast.Expr) bool {
	switch expr := x.(type) {
	case *ast.Ident:
		return expr.Name == "err"
	case *ast.CallExpr:
		sel, ok := expr.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok {
			return false
		}
		return pkg.Name == "errors" && sel.Sel.Name == "New" || pkg.Name == "fmt" && sel.Sel.Name == "Errorf"
	}
	return false
}

// exitsProcess reports whether the statement contains a recognized process exit or panic.
func exitsProcess(stmt ast.Stmt) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); found || ok {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return !found
		}
		switch f := call.Fun.(type) {
		case *ast.Ident:
			found = f.Name == "panic"
		case *ast.SelectorExpr:
			if x, ok := f.X.(*ast.Ident); ok {
				found = x.Name == "os" && f.Sel.Name == "Exit" || x.Name == "log" && strings.HasPrefix(f.Sel.Name, "Fatal")
			}
		}
		return !found
	})
	return found
}

// planGoCall returns a call plan for a Go operation or nil when its effects cannot be preserved.
func planGoCall(s stepSpan, fn *ast.FuncDecl, line func(token.Pos) int) *goCall {
	plan := callAnalysis{line: line, first: s.first, valid: true}
	for _, stmt := range fn.Body.List {
		if line(stmt.End()) < s.first {
			plan.scanScope(stmt)
			continue
		}
		if line(stmt.Pos()) >= s.end {
			break
		}
		ast.Inspect(stmt, plan.visit)
		if !plan.valid {
			return nil
		}
	}
	plan.bindReceiver(fn)
	plan.args = append(plan.args, plan.limits...)
	return &plan.goCall
}

// callAnalysis tracks the effects and inputs of a proposed operation in its enclosing function.
type callAnalysis struct {
	goCall                     // Call site under construction.
	line   func(token.Pos) int // Source position to patch row.
	first  int                 // First row included in the operation.
	valid  bool                // Whether the observed control flow can be preserved.
	limits []string            // Nonzero integer comparisons passed as arguments.
}

// outer reports whether a variable or constant was introduced before the operation.
func (a *callAnalysis) outer(id *ast.Ident) bool {
	obj := id.Obj
	if obj == nil || (obj.Kind != ast.Var && obj.Kind != ast.Con) {
		return false
	}
	return obj.Pos().IsValid() && a.line(obj.Pos()) < a.first
}

// scanScope records whether earlier statements introduced an error variable.
func (call *goCall) scanScope(stmt ast.Stmt) {
	var node ast.Node = stmt
	if d, ok := stmt.(*ast.DeclStmt); ok {
		node = d.Decl
	}
	goDeclarations(node, func(d goDeclaration) {
		if d.ident.Name == "err" {
			call.errInScope = true
		}
	})
}

// visit collects visible inputs and effects and rejects incompatible control flow.
func (a *callAnalysis) visit(node ast.Node) bool {
	switch n := node.(type) {
	case *ast.FuncLit:
		return false
	case *ast.DeferStmt, *ast.GoStmt, *ast.BranchStmt:
		a.valid = false
	case *ast.ReturnStmt:
		a.recordReturn(n)
		return false
	case *ast.AssignStmt:
		a.recordWrites(n)
	case *ast.Ident:
		if a.outer(n) && n.Name != "err" {
			addName(&a.args, n.Name)
		}
	case *ast.BinaryExpr:
		a.recordLimit(n)
	}
	return a.valid
}

// recordReturn requires all exits to share the same recoverable failure return.
func (a *callAnalysis) recordReturn(n *ast.ReturnStmt) {
	exit := failureReturn(n)
	if exit == "" || a.failure != "" && a.failure != exit {
		a.valid = false
	}
	a.failure = exit
}

// recordWrites collects assignments to variables declared outside the operation.
func (a *callAnalysis) recordWrites(n *ast.AssignStmt) {
	for _, x := range n.Lhs {
		if field, ok := x.(*ast.SelectorExpr); ok {
			x = field.X
		}
		if id, ok := x.(*ast.Ident); ok && a.outer(id) {
			if id.Name == "err" {
				a.errInScope = true
			} else {
				addName(&a.writes, id.Name)
			}
		}
	}
}

// recordLimit preserves nonzero integer limits used by comparisons.
func (a *callAnalysis) recordLimit(n *ast.BinaryExpr) {
	if n.Op >= token.EQL && n.Op <= token.GEQ {
		if lit, ok := n.Y.(*ast.BasicLit); ok && lit.Kind == token.INT && lit.Value != "0" {
			addName(&a.limits, lit.Value)
		}
	}
}

// bindReceiver removes a method receiver from the explicit inputs and outputs.
func (call *goCall) bindReceiver(fn *ast.FuncDecl) {
	if fn.Recv != nil && len(fn.Recv.List) == 1 && len(fn.Recv.List[0].Names) == 1 {
		receiver := fn.Recv.List[0].Names[0].Name
		if i := slices.Index(call.args, receiver); i >= 0 {
			call.args = slices.Delete(call.args, i, i+1)
			if j := slices.Index(call.writes, receiver); j >= 0 {
				call.writes = slices.Delete(call.writes, j, j+1)
			}
			call.receiver = receiver + "."
		}
	}
}

// bind renders the declaration or assignment needed for the call's results.
func (c *goCall) bind(outputs []string) string {
	if c.variable != "" {
		return c.prefix + "var " + c.variable + " = "
	}
	lhs := slices.Clone(c.writes)
	define := len(outputs) > 0
	for _, name := range outputs {
		if name != "err" || c.failure == "" {
			addName(&lhs, name)
		}
	}
	if c.failure != "" {
		addName(&lhs, "err")
		define = define || !c.errInScope
	}
	if len(lhs) == 0 {
		return ""
	}
	op := " = "
	if define {
		op = " := "
	}
	return strings.Join(lhs, ", ") + op
}

// preview renders a call and any error exit, returning empty text for a conflicting name.
func (c *goCall) preview(name string, outputs []string) string {
	if slices.Contains(outputs, name) || slices.Contains(c.args, name) || slices.Contains(c.writes, name) {
		return ""
	}
	text := c.bind(outputs) + c.receiver + name + "(" + strings.Join(c.args, ", ") + ")"
	if c.failure != "" {
		text += "\nif err != nil { " + c.failure + " }"
	}
	return text
}

// goInputNames lists identifiers available to a proposed helper call.
func goInputNames(source string) map[string]bool {
	var scan scanner.Scanner
	scan.Init(token.NewFileSet().AddFile("", -1, len(source)), []byte(source), nil, 0)
	names := map[string]bool{"_": true, "nil": true, "err": true}
	for {
		_, kind, value := scan.Scan()
		if kind == token.EOF {
			break
		}
		if kind == token.IDENT {
			names[value] = true
		}
	}
	return names
}
