package syntax

import "github.com/odvcencio/gotreesitter"

// delimited finds matching sibling delimiters so commas inside other expressions remain untouched.
func (s *scan) delimited(n *gotreesitter.Node) {
	open := -1
	var closer string
	for i := range n.ChildCount() {
		kind := n.Child(i).Type(s.lang)
		switch kind {
		case "(":
			closer = ")"
		case "[":
			closer = "]"
		case "{":
			closer = "}"
		default:
			if open >= 0 && kind == closer {
				s.between(n, open, i)
				open = -1
			}
			continue
		}
		open = i
	}
}

// between records commas directly inside a list, including grammars with a separate argument node.
func (s *scan) between(n *gotreesitter.Node, open, close int) {
	g := group{start: s.end(n.Child(open)), end: s.start(n.Child(close))}
	if close == open+2 {
		list := n.Child(open + 1)
		if s.extra[list.Type(s.lang)] != nil {
			return
		}
		switch list.Type(s.lang) {
		case "args", "arguments", "exprArgs", "argument_list", "function_arguments",
			"association_or_range_list", "expression_list", "list_expression", "parameter_list", "tuple_expression":
		default:
			return
		}
		g.cuts = s.separators(list, 0, list.ChildCount(), ",")
	} else {
		g.cuts = s.separators(n, open+1, close, ",")
	}
	s.add(g)
}

// separators collects the byte positions after separators at one level of the parse tree.
func (s *scan) separators(n *gotreesitter.Node, from, to int, separator string) []int {
	var cuts []int
	for i := from; i < to; i++ {
		child := n.Child(i)
		kind := child.Type(s.lang)
		if kind == separator || (kind == "comma" && separator == ",") {
			cuts = append(cuts, s.end(child))
		}
	}
	return cuts
}

// children breaks between named children, optionally leaving a list head or tag name on the first line.
func children(skip int, inlineEnd bool) groupRule {
	return func(s *scan, n *gotreesitter.Node) {
		count := n.NamedChildCount()
		if count < skip+2 {
			return
		}
		g := group{
			start:     s.start(n.NamedChild(skip)),
			end:       s.end(n.NamedChild(count - 1)),
			inlineEnd: inlineEnd,
		}
		for i := skip + 1; i < count; i++ {
			g.cuts = append(g.cuts, s.start(n.NamedChild(i)))
		}
		s.add(g)
	}
}

// semicolons breaks lists whose grammar uses a semicolon between elements.
func semicolons(s *scan, n *gotreesitter.Node) {
	count := n.ChildCount()
	if count < 4 {
		return
	}
	s.add(group{
		start: s.end(n.Child(0)),
		end:   s.start(n.Child(count - 1)),
		cuts:  s.separators(n, 1, count-1, ";"),
	})
}

// bracketed handles lists whose first and last children are language-specific delimiters.
func bracketed(s *scan, n *gotreesitter.Node) {
	if n.ChildCount() >= 3 {
		s.between(n, 0, n.ChildCount()-1)
	}
}
