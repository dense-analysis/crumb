package syntax

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

var goRules = rules{layout: formatGo}

// formatGo adds the trailing commas Go requires in multiline calls, literals and signatures.
func formatGo(source string) string {
	for _, w := range []wrapper{
		{"package preview\nfunc _() {\n", "\n}"},
		{"package preview\n", "\n"},
	} {
		if formatted := goFragment(source, w); formatted != source {
			return formatted
		}
	}
	return source
}

// goFragment uses Go token offsets to find lists and checks the result in the same scope.
func goFragment(source string, w wrapper) string {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "preview.go", w.before+source+w.after, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil || len(file.Comments) > 0 {
		return source
	}
	l := layout{source: source}
	offset := func(pos token.Pos) int { return files.PositionFor(pos, false).Offset - len(w.before) }
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			goList(&l, x.Lparen, x.Rparen, x.Args, offset)
		case *ast.CompositeLit:
			goList(&l, x.Lbrace, x.Rbrace, x.Elts, offset)
		case *ast.FieldList:
			goList(&l, x.Opening, x.Closing, x.List, offset)
		case *ast.IndexListExpr:
			goList(&l, x.Lbrack, x.Rbrack, x.Indices, offset)
		}
		return true
	})
	formatted := l.format()
	if formatted == source {
		return source
	}
	_, err = parser.ParseFile(token.NewFileSet(), "preview.go", w.before+formatted+w.after, parser.SkipObjectResolution)
	if err != nil {
		return source
	}
	return formatted
}

// goList finds separators between complete syntax nodes, skipping implicit field lists.
func goList[T ast.Node](l *layout, open, close token.Pos, items []T, offset func(token.Pos) int) {
	if len(items) < 2 || !open.IsValid() || !close.IsValid() {
		return
	}
	g := group{start: offset(open) + 1, end: offset(close), trailingComma: true}
	if g.start < 0 || g.end > len(l.source) {
		return
	}
	for i := 1; i < len(items); i++ {
		left, right := offset(items[i-1].End()), offset(items[i].Pos())
		comma := strings.IndexByte(l.source[left:right], ',')
		if comma < 0 {
			return
		}
		g.cuts = append(g.cuts, left+comma+1)
	}
	l.add(g)
}
