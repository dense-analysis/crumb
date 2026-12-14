package syntax

import "testing"

// TestTreeValidationRejectsChangedStructureAndLiterals checks that layout changes cannot alter
// syntax or literal values.
func TestTreeValidationRejectsChangedStructureAndLiterals(t *testing.T) {
	if !sameSyntax("main.py", "return f(1, 2)", "return f(\n    1,\n    2\n)") {
		t.Fatal("valid layout failed syntax validation")
	}
	if sameSyntax("main.py", "return f(1, 2)", "return f(1 + 2)") {
		t.Fatal("changed expression passed syntax validation")
	}
	if sameSyntax("main.ts", `send("a b", "other")`, `send("a  b", "other")`) {
		t.Fatal("changed string contents passed syntax validation")
	}
	if sameSyntax("query.graphql", `{ user(name: "one") { id } }`, `{ user(name: "two") { id } }`) {
		t.Fatal("changed GraphQL string passed syntax validation")
	}
}

// sameSyntax checks a proposed edit through the same parser used for preview validation.
func sameSyntax(path, before, after string) bool {
	l := forFile(path, before)
	tree := parse(l.entry, before)
	if tree == nil {
		return false
	}
	defer tree.Release()
	return l.matches(tree, before, after)
}
