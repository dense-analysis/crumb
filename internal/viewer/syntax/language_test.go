package syntax

import (
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"
)

// TestRegisteredRules checks the grammar and filename aliases for each explicit language.
func TestRegisteredRules(t *testing.T) {
	for name, r := range byName {
		checkGrammar(t, name, r)
		for _, alias := range r.aliases {
			if got := fileRule(alias); got != name {
				t.Errorf("%s picked %s instead of %s", alias, got, name)
			}
		}
	}
}

// checkGrammar catches unknown node names before a language silently loses a layout rule.
func checkGrammar(t *testing.T, name string, r rules) {
	t.Helper()
	entry := grammars.DetectLanguageByName(name)
	if entry == nil {
		t.Fatalf("unknown grammar %q", name)
	}
	if entry.HighlightQuery == "" {
		t.Errorf("%s grammar has no highlight query", name)
	}
	for kind := range r.groups {
		if !slices.Contains(entry.Language().SymbolNames, kind) {
			t.Errorf("%s grammar has no %q node", name, kind)
		}
	}
}

// TestLanguageSelection covers ambiguous extensions, compound suffixes and files without extensions.
func TestLanguageSelection(t *testing.T) {
	for _, tc := range []struct {
		path   string // File in the review.
		source string // Snippet that may select embedded syntax.
		want   string // Expected grammar.
	}{
		{"src/app.m", "@implementation Controller", "objc"},
		{"src/app.m", "plot(data, x)", "matlab"},
		{"App.fs", "let answer = 42", "fsharp"},
		{"app.fs.glsl", "void main() {}", "glsl"},
		{"hardware.v", "module decoder(input a, output b); endmodule", "verilog"},
		{"software.v", "module main", "v"},
		{"site.pp", "class server {", "puppet"},
		{"config/.gitignore", "node_modules/", "gitignore"},
		{"src/handler.MTS", "", "typescript"},
		{"build/Dockerfile.debug", "", "dockerfile"},
		{"subdir/CMakeLists.txt", "", "cmake"},
		{"build.gradle", "", "groovy"},
		{"Gemfile", "", "ruby"},
		{"go.mod", "module github.com/dense-analysis/crumb", "gomod"},
		{"go.mod", "addRequirements(a, b)", "javascript"},
		{"manifest.json", `{"a": 1}`, "json"},
		{"manifest.json", "configure(value, label)", "javascript"},
		{"src/component.jsx", "", "javascript"},
		{"schema.prisma", "", "prisma"},
	} {
		lang := forFile(tc.path, tc.source)
		if lang.entry == nil || lang.entry.Name != tc.want {
			t.Errorf("expected %s grammar for %s containing %q", tc.want, tc.path, tc.source)
		}
	}
}

// TestLongCalls checks that the same argument list is preserved across multiple language families.
func TestLongCalls(t *testing.T) {
	const source = "configureEditor(primaryFileSelection, secondaryFileSelection, maximumEditorBufferSize, enabledFileTypes)"
	const extensions = `
		adb awk bzl c cairo cpp cr cs cu d dart elm erl ex fs gd glsl groovy
		ha hlsl hs hx ino java jl js kt lua luau ml mm mojo nim odin pas php
		pl pro py R rb rs scala sol sql swift tf ts v vhd wgsl zig
	`
	for _, ext := range strings.Fields(extensions) {
		t.Run(ext, func(t *testing.T) {
			got := Format("app."+ext, source)
			lines := strings.Split(got, "\n")
			if len(lines) != 6 {
				t.Fatalf("expected four indented arguments, got %q", got)
			}
			for _, line := range lines[1:5] {
				if !strings.HasPrefix(line, "  ") {
					t.Errorf("missing indent in %q", line)
				}
			}
			if strings.Join(strings.Fields(got), "") != strings.ReplaceAll(source, " ", "") {
				t.Fatalf("arguments changed in %q", got)
			}
		})
	}
}

// TestUnsupportedLanguages checks that unsupported files keep their original layout and plain text.
func TestUnsupportedLanguages(t *testing.T) {
	const call = "configureEditor(primaryFileSelection, secondaryFileSelection, maximumEditorBufferSize, enabledFileTypes)"
	for _, ext := range []string{"coq", "vb", "vbnet", "f", "FOR", "ftn", "f77", "unknown_crumb"} {
		path := "app." + ext
		if tokens := Tokens(path, call); len(tokens) != 0 {
			t.Errorf("unexpected highlighting for %s: %+v", path, tokens)
		}
		if got := Format(path, call); got != call {
			t.Errorf("%s unexpectedly formatted as %q", path, got)
		}
	}
}

// TestNonCodeAndUnsupportedLayouts ensures uncertain or already laid out snippets are left untouched.
func TestNonCodeAndUnsupportedLayouts(t *testing.T) {
	const call = "configureEditor(primaryFileSelection, secondaryFileSelection, maximumEditorBufferSize, enabledFileTypes)"
	for path, source := range map[string]string{
		"app.s":     ".ascii " + call,
		"app.cbl":   "       DISPLAY " + call,
		"app.md":    "See `" + call + "` for the arguments.",
		"app.py":    call + "  # keep comment",
		"app.go":    "// " + call,
		"app.js":    `const help = "` + call + `";`,
		"app.ts":    call + "\n",
		"app.scala": "call(one, two)",
		"app.f":     "      call " + call,
		"app.rb":    strings.Repeat(" ", maxBytes) + call,
		"app.sh":    "echo '" + call + "' | cat",
	} {
		if got := Format(path, source); got != source {
			t.Errorf("%s unexpectedly formatted as %.150q", path, got)
		}
	}
}
