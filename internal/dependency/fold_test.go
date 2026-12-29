package dependency

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// previews checks the partition and returns just the replacements from a marked hunk.
func previews(t *testing.T, name, patch string) string {
	t.Helper()
	var rows []review.Line
	old, next := 0, 0
	for _, raw := range strings.Split(patch, "\n") {
		r := review.Line{Kind: review.LineKind(raw[:1]), Text: raw[1:]}
		if r.OnSide(true) {
			old++
			r.Old = old
		}
		if r.OnSide(false) {
			next++
			r.New = next
		}
		rows = append(rows, r)
	}
	h := review.Hunk{Blocks: []review.Block{{Lines: rows}}}
	file := review.File{OldPath: name, NewPath: name, Hunks: []review.Hunk{h}}
	Detect(name).Fold(file, [2][]string{})
	var restored []review.Line
	var labels []string
	for _, block := range file.Hunks[0].Blocks {
		restored = append(restored, block.Lines...)
		if block.Folded() {
			labels = append(labels, block.Replacement)
		}
	}
	if !slices.Equal(rows, restored) {
		t.Fatal("folding changed source rows")
	}
	return strings.Join(labels, "\n")
}

// TestLockChanges exercises selectors, package paths, constraints and variant changes.
func TestLockChanges(t *testing.T) {
	// Each hunk is a fragment from a single package manager.
	for _, tc := range []struct {
		name string // Path used to identify the format.
		diff string // Changed rows with any context needed to locate the pin.
		want string // Exact compact replacement.
	}{
		{"app/PACKAGE-lock.json", `     "node_modules/@team/cli": {
-      "version": "1.0.0-linux-x64",
-      "resolved": "https://registry.npmjs.org/@team/cli/-/cli-1.0.0-linux-x64.tgz",
-      "integrity": "sha512-old",
+      "version": "1.0.1-linux-arm64",
+      "resolved": "https://registry.npmjs.org/@team/cli/-/cli-1.0.1-linux-arm64.tgz",
+      "integrity": "sha512-new",
       "dev": true
     },`, `      "version": "1.0.0-linux-x64 → 1.0.1-linux-arm64"`},
		{"npm-shrinkwrap.json", `   "dependencies": {
     "left-pad": {
-      "version": "1.0.0",
-      "integrity": "sha512-old",
+      "version": "1.1.0",
+      "integrity": "sha512-new",`, `      "version": "1.0.0 → 1.1.0"`},
		{"package-lock.json", `-  "node_modules/parent/node_modules/tool": {"version":"1.0","integrity":"sha512-a"},
+  "node_modules/parent/node_modules/tool": {"version":"2.0","integrity":"sha512-b"},`, `  "parent/node_modules/tool": "1.0 → 2.0"`},
		{"yarn.lock", `-"@team/tool@^1", "@team/tool@~1.2":
-  version "1.2.3"
-  resolved "https://registry.yarnpkg.com/@team/tool/-/tool-1.2.3.tgz#abc"
-  integrity sha512-abc
+"@team/tool@^2":
+  version "2.1.0"
+  resolved "https://registry.yarnpkg.com/@team/tool/-/tool-2.1.0.tgz#xyz"
+  integrity sha512-xyz`, "@team/tool 1.2.3 → 2.1.0"},
		{"yarn.lock", ` "tool@npm:^1.0.0":
-  version: 1.0.0
-  resolution: "tool@npm:1.0.0"
+  version: 1.1.0
+  resolution: "tool@npm:1.1.0"
   dependencies:
     foo: "npm:1"
-  checksum: 10c0/abcdef
+  checksum: 10c0/fedcba`, "  tool 1.0.0 → 1.1.0"},
		{"pnpm-lock.yaml", `-  '@vendor/lib@1.0.0(peer@1.0.0)':
-    resolution: {integrity: sha512-abc}
+  '@vendor/lib@1.0.0(peer@2.0.0)':
+    resolution: {integrity: sha512-def}`, "  @vendor/lib@1.0.0(peer@1.0.0) → 1.0.0(peer@2.0.0)"},
		{"go.sum", `-example.com/lib v1.2.3 h1:a=
-example.com/lib v1.2.3/go.mod h1:b=
+example.com/lib v1.2.4 h1:c=
+example.com/lib v1.2.4/go.mod h1:d=`, "example.com/lib v1.2.3 → v1.2.4"},
		{"go.work.sum", `-example.org/foo v1.0.2/go.mod h1:abcdef
+example.org/bar v1.0.2 h1:abcdef`, "- example.org/foo v1.0.2/go.mod\n+ example.org/bar v1.0.2"},
		{"go.sum", `-foo v1.0.0 h1:a
-foo v1.1.0 h1:b
+foo v1.2.0 h1:c`, "- foo v1.0.0\n- foo v1.1.0\n+ foo v1.2.0"},
		{".terraform.lock.hcl", ` provider "registry.terraform.io/vendor/library" {
-  version = "1.2.3"
+  version = "1.2.4"
   hashes = [
-    "zh:123abcd",
+    "zh:456efab",
   ]`, `  registry.terraform.io/vendor/library = "1.2.3 → 1.2.4"`},
		{"requirements-dev.txt", "-requests[socks]==2.0 \\\n-    --hash=sha256:abcd\n+requests[security]==2.1 \\\n+    --hash=sha256:cdef", "requests[socks]==2.0 → [security]==2.1"},
		{"requirements.txt", `-click>=7,<8; python_version < '3.10'
+click>=8,<9; python_version >= '3.10'`, "click>=7,<8; python_version < '3.10' → >=8,<9; python_version >= '3.10'"},
		{"pyproject.toml", ` [project]
-version = "1.0"
+version = "2.0"
 dependencies = [
-    "fastapi>=0.80,<1",
+    "fastapi>=0.95,<1",
 ]
 [tool.black]
-line-length = 80
+line-length = 100`, "    fastapi>=0.80,<1 → >=0.95,<1"},
		{"pyproject.toml", ` [project.optional-dependencies]
-dev = ["pytest~=7", "cli", "ruff==0.4"]
+dev = ["pytest~=8", "cli", "ruff==0.4"]`, `dev = ["pytest~=7 → ~=8"]`},
		{"pyproject.toml", ` [tool.poetry.group.test.dependencies]
-pytest = "^7"
+pytest = "^8"`, `pytest = "^7 → ^8"`},
		{"Cargo.lock", ` [[package]]
 name = "serde"
-version = "1.0.100"
+version = "1.0.200"
 source = "registry+https://github.com/rust-lang/crates.io-index"
-checksum = "0123456789"
+checksum = "1234567890"`, `serde = "1.0.100 → 1.0.200"`},
		{"uv.lock", ` [[package]]
 name = "example"
-version = "1.0"
+version = "2.0"
 source = { registry = "https://pypi.org/simple" }
 wheels = [
-    { url = "https://files.pythonhosted.org/packages/a/example-1.0-py3-none-any.whl", hash = "sha256:aaa", size = 1200 },
-    { url = "https://files.pythonhosted.org/packages/b/example-1.0-cp38-musl.whl", hash = "sha256:bbb" },
+    { url = "https://files.pythonhosted.org/packages/c/example-2.0-py3-none-any.whl", hash = "sha256:ccc", size = 1300 },
+    { url = "https://files.pythonhosted.org/packages/d/example-2.0-cp39-musl.whl", hash = "sha256:ddd" },
 ]`, "example = \"1.0 → 2.0\"\n    + example cp39-musl.whl\n    - example cp38-musl.whl"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := previews(t, tc.name, tc.diff); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDeclarationIndent checks the exact leading whitespace of every line in a replacement.
func TestDeclarationIndent(t *testing.T) {
	// Changed headers determine the level only when they are part of the same fold.
	for _, tc := range []struct {
		name string // File selecting the grammar.
		diff string // Rows with independent indentation on both sides.
		want string // Displayed values including their source prefixes.
	}{
		{"package.json", `   "devDependencies": {
-    "esbuild": "^0.23.0",
-    "typescript": "~5.5.0"
+    "esbuild": "^0.24.0",
+    "typescript": "~5.6.0"
   }`, `    "esbuild": "^0.23.0 → ^0.24.0"
    "typescript": "~5.5.0 → ~5.6.0"`},
		{"package-lock.json", `+    "node_modules/lib": {
+      "version": "1.2.3",
+      "integrity": "sha512-abcdef"
+    }`, `    + "lib": "1.2.3"`},
		{"yarn.lock", `-lib@^1:
-  version "1.2.0"
+lib@^2:
+  version "2.1.1"`, "lib 1.2.0 → 2.1.1"},
		{"bun.lock", `-    "cli": ["cli@1.0.0", "", {"cpu":"x64"}, "sha512-abc"],
+    "cli": ["cli@1.1.0", "", {"cpu":"arm64"}, "sha512-def"],`,
			`    "cli": "1.0.0 {\"cpu\":\"x64\"} → 1.1.0 {\"cpu\":\"arm64\"}"`},
		{"deno.json", " \t\"imports\": {\n-    \"path\": \"jsr:@std/path@1.0.1\"\n+\t\t\"path\": \"jsr:@std/path@1.0.4\"",
			"\t\t" + `"path": "jsr:@std/path@1.0.1 → jsr:@std/path@1.0.4"`},
		{"deno.lock", `   "jsr": {
-    "@std/path@1.0.1": {
-      "integrity": "abc"
+    "@std/path@1.0.4": {
+      "integrity": "def"`, `    "@std/path": "1.0.1 → 1.0.4"`},
		{"go.mod", " require (\n-\texample.org/foo v1.2.0\n+\texample.org/foo v1.3.0\n )",
			"\texample.org/foo v1.2.0 → v1.3.0"},
		{"pyproject.toml", " [project]\n dependencies = [\n-  \"one==1\",\n-    \"two==2\",\n+\t\"one==3\",\n+    \"two==4\",\n ]",
			"\tone==1 → ==3\n    two==2 → ==4"},
		{"go.sum", "-\tfoo v1.0.0 h1:a\n-  foo v1.1.0 h1:b\n+    foo v1.2.0 h1:c",
			"\t- foo v1.0.0\n  - foo v1.1.0\n    + foo v1.2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := previews(t, tc.name, tc.diff); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNPMOutsideHunk retains the package name when only the Git snapshot contains its key.
func TestNPMOutsideHunk(t *testing.T) {
	const header = `    "node_modules/cli": {`
	rows := []review.Line{
		{Kind: review.Removed, Old: 2, Text: `      "version": "1.0.0"`},
		{Kind: review.Added, New: 2, Text: `      "version": "2.0.0"`},
	}
	h := review.Hunk{Blocks: []review.Block{{Lines: rows}}}
	f := review.File{Hunks: []review.Hunk{h}}
	Detect("package-lock.json").Fold(f, [2][]string{{header, rows[1].Text}, {header, rows[0].Text}})
	if got := f.Hunks[0].Blocks[0].Replacement; got != `      "cli": "1.0.0 → 2.0.0"` {
		t.Errorf("unidentified package in %q", got)
	}
}

// TestRecordEdges leaves unrelated, differently indented and changed delimiters visible.
func TestRecordEdges(t *testing.T) {
	// Only a matching boundary directly next to the changed rows can join the fold.
	for _, tc := range []struct {
		name  string          // File selecting the delimiter grammar.
		start string          // Changed opening line.
		edge  string          // Candidate closing line.
		kind  review.LineKind // Whether the edge is unchanged.
		end   int             // First row outside the fold.
	}{
		{"deno.lock", `    "foo@2": {`, "    },", review.Context, 2},
		{"deno.lock", `    "foo@2": {`, "  }", review.Context, 1},
		{"deno.lock", `    "foo@2": {`, "    }", review.Added, 1},
		{"package.json", `    "dependencies": {`, "    }", review.Context, 1},
		{"uv.lock", "wheels = [", "]", review.Context, 2},
		{"uv.lock", "dependencies = [", "]", review.Context, 1},
		{"pyproject.toml", "wheels = [", "]", review.Context, 1},
		{"poetry.lock", "files = [", "  ]", review.Context, 1},
	} {
		rows := []review.Line{{Kind: review.Added, Text: tc.start}, {Kind: tc.kind, Text: tc.edge}}
		if _, end := Detect(tc.name).Enclose(rows, 0, 1); end != tc.end {
			t.Errorf("%s: got end %d, want %d for %q and %q", tc.name, end, tc.end, tc.start, tc.edge)
		}
	}
}

// TestOpenChanges keeps unsupported, ambiguous and security-relevant changes visible.
func TestOpenChanges(t *testing.T) {
	// These edits have no safe mechanical replacement.
	for name, rows := range map[string][]string{
		"pyproject.toml": {
			" [project]\n-version = \"1\"\n+version = \"2\"",
			" [tool.other]\n-dependencies = [\"foo==1\"]\n+dependencies = [\"foo==2\"]",
			" [project]\n description = \"\"\"\n [project]\n-dependencies = [\"foo==1\"]\n+dependencies = [\"foo==2\"]\n \"\"\"",
			" [tool.poetry.dependencies]\n-lib = {git = \"repo1\"}\n+lib = {git = \"repo2\"}",
			"-  \"package==1\",\n+  \"package==2\",",
		},
		"package.json": {`   "scripts": {
-    "install": "install old",
+    "install": "install new",`},
		"package-lock.json": {
			`     "node_modules/thing": {
-      "integrity": "sha512-old"
+      "integrity": "sha512-new"`,
			`     "node_modules/thing": {
-      "version": "1",
-      "resolved": "https://registry.npmjs.org/thing/-/thing-1.tgz",
+      "version": "2",
+      "resolved": "https://mirror.example/thing/-/thing-2.tgz",`,
			`-  "node_modules/x": {"version":"1","hasInstallScript":false}
+  "node_modules/x": {"version":"2","hasInstallScript":true}`,
		},
		"go.sum":    {"-pkg v1.0.0 h1:abc\n+pkg v1.0.0 h1:def"},
		"yarn.lock": {"-lib@^1:\n+lib@~1:\n   version \"1.2.0\""},
		".terraform.lock.hcl": {` provider "registry.terraform.io/vendor/library" {
-  version = "1.2.3"
+  version = "1.2.4"`},
		"requirements.txt": {
			"-foo==1 --hash=sha256:aa\n+foo==1 --hash=sha256:bb",
			"-foo==1 --hash=sha256:aa\n+foo==2",
			"--r old.txt\n+-r new.txt",
			"-foo @ https://old\n+foo @ https://new",
		},
	} {
		for i, patch := range rows {
			t.Run(fmt.Sprintf("%s-%d", name, i), func(t *testing.T) {
				if got := previews(t, name, patch); got != "" {
					t.Errorf("unexpected preview %q", got)
				}
			})
		}
	}
}

// TestManifestFormats verifies name resolution and version changes across local grammars.
func TestManifestFormats(t *testing.T) {
	// Percent signs stand for a literal pin that changes on the last line.
	for name, fragment := range map[string]string{
		"go.mod":              "require (\n  example.org/library v% // indirect",
		"package.json":        "  \"devDependencies\": {\n    \"library\": \"^%\"",
		"deno.jsonc":          "  \"imports\": {\n    \"library\": \"jsr:@vendor/library@%\"",
		"deno.lock":           "  \"npm\": {\n    \"library@%\": {",
		"bun.lock":            `    "library": ["library@%", "", { "cpu": "arm64" }, "sha512-aa"],`,
		"composer.json":       "  \"require-dev\": {\n    \"vendor/library\": \"~%\"",
		"composer.lock":       "    {\n      \"name\": \"vendor/library\",\n      \"version\": \"%\",",
		"pipfile.lock":        "  \"default\": {\n    \"library\": {\n      \"version\": \"==%\"",
		"packages.lock.json":  "  \"net8.0\": {\n    \"library\": {\n      \"resolved\": \"%\",",
		"package.resolved":    "    {\n      \"identity\": \"library\",\n      \"state\": {\n        \"version\": \"%\"",
		"flake.lock":          "   \"library\": {\n     \"locked\": {\n       \"rev\": \"%\",",
		"pipfile":             "[dev-packages]\nlibrary = \"==%\"",
		"cargo.toml":          "[workspace.dependencies]\nlibrary = { version = \"%\", features = [\"http\"] }",
		"setup.cfg":           "[options]\ninstall_requires =\n    library==%",
		"poetry.lock":         "[[package]]\nname = \"library\"\nversion = \"%\"",
		"pylock.example.toml": "[[packages]]\nname = \"library\"\nversion = \"%\"",
		"pubspec.yaml":        "dependencies:\n  library: ^%",
		"pubspec.lock":        "packages:\n  library:\n    version: \"%\"",
		"gradle.lockfile":     "org.vendor:library:%=compileClasspath,runtimeClasspath",
		"build.gradle.kts":    `implementation("org.vendor:library:%:linux")`,
		"build.gradle":        "testImplementation 'org.vendor:library:%'",
		"pom.xml":             "<dependency>\n <groupId>org.vendor</groupId>\n <artifactId>library</artifactId>\n <version>%</version>",
		"packages.config":     `<package id="library" version="%" targetFramework="net46" />`,
		"x.fsproj":            `<PackageReference Include="library" Version="%" />`,
		"gemfile":             "gem 'library', '~> %'",
		"Gemfile.lock":        "    library (%-arm64-darwin)",
		"Podfile":             "pod 'library/Core', '~> %'",
		"Podfile.lock":        "  - library/Core (%)",
		"mix.exs":             `{:library, "~> %"},`,
		"mix.lock":            `"library": {:hex, :library, "%", "aaaa", [:mix], [], "hexpm", "bbbb"},`,
		"Package.swift":       `.package(url: "https://github.com/org/library.git", from: "%"),`,
	} {
		t.Run(name, func(t *testing.T) {
			lines := strings.Split(fragment, "\n")
			var rows []string
			for _, line := range lines[:len(lines)-1] {
				rows = append(rows, " "+line)
			}
			last := lines[len(lines)-1]
			rows = append(rows, "-"+strings.ReplaceAll(last, "%", "1.2.3"), "+"+strings.ReplaceAll(last, "%", "1.2.4"))
			got := previews(t, name, strings.Join(rows, "\n"))
			if review.Indent(got) != review.Indent(last) {
				t.Fatalf("indentation changed between %q and %q", last, got)
			}
			for _, want := range []string{"library", "1.2.3", "→", "1.2.4"} {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q in %q", want, got)
				}
			}
		})
	}
}

// TestUVDistributions checks independent wheel hunks, package additions and ambiguous hashes.
func TestUVDistributions(t *testing.T) {
	const wheel = `{ url = "https://files.pythonhosted.org/packages/a/my_pkg-1.2-py3-none-any.whl", hash = "sha256:aa", size = 22, upload-time = "2026-01-01T00:00:00Z" },`
	const prefix = " wheels = [\n-    " + wheel + "\n+    "
	for _, tc := range []struct {
		patch string // Distribution changes in a uv lockfile.
		want  string // Preview or empty for a deliberate keep.
	}{
		{prefix + strings.ReplaceAll(wheel, "1.2", "1.3"), `    my-pkg.files = "1.2 → 1.3"`},
		{prefix + strings.ReplaceAll(wheel, "-any.", "-win_amd64."), `    my-pkg.files = "1.2 [py3-none-any.whl → py3-none-win_amd64.whl]"`},
		{prefix + strings.ReplaceAll(wheel, "sha256:aa", "sha256:bb"), ""},
		{strings.ReplaceAll(prefix+strings.ReplaceAll(wheel, "1.2", "1.3"), "files.pythonhosted.org", "custom.example"), ""},
		{`+[[package]]
+name = "my-pkg"
+version = "1.2"
+source = { registry = "https://pypi.org/simple" }
+wheels = [
+    ` + wheel + "\n+]", `+ my-pkg = "1.2 [py3-none-any.whl]"`},
		{` [[package]]
 name = "my-pkg"
-version = "1.2"
+version = "1.3"
 dependencies = [
-    { name = "old" },
+    { name = "new", extra = ["fast"] },
 ]
 wheels = [
-    ` + wheel + "\n+    " + strings.ReplaceAll(wheel, "1.2", "1.3"), "my-pkg = \"1.2 → 1.3\"\n    - old *\n    my-pkg.files = \"1.2 → 1.3\""},
	} {
		if got := previews(t, "uv.lock", tc.patch); got != tc.want {
			t.Errorf("got %q, want %q for %s", got, tc.want, tc.patch)
		}
	}
}
