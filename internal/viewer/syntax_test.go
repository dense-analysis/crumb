package viewer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestPreviewFormatting checks line breaks in long previews across supported languages.
func TestPreviewFormatting(t *testing.T) {
	// Check the layout of long single-line previews across languages.
	for _, tc := range []struct {
		path string // Filename selecting the formatting rules.
		src  string // Original single-line snippet.
		want string // Expected fragment of the formatted preview.
	}{
		{
			path: "key.go",
			src:  `return resolveAPIKey(endpoint, "CRUMB_API_KEY", "OPENAI_API_KEY", loadEndpointKeyringKey(endpoint))`,
			want: "\n    loadEndpointKeyringKey(endpoint),\n)",
		},
		{
			path: "ui.tsx",
			src: `registerEditor("crumb.review", { fileTypes: ["plain,diff", "review"], ` +
				`enableScripts: true, localResourceRoots: [], allowRemote: false })`,
			want: "\n        enableScripts: true",
		},
		{
			path: "views.py",
			src:  `return render_template("files,review.html", changes=selected_review_sections, show_archived=True)`,
			want: "\n    \"files,review.html\",",
		},
		{
			path: "main.rs",
			src: `register_editor("crumb.review", supported_schemes, maximum_buffer_size, ` +
				`enabled_file_types, allow_remote)`,
			want: "\n    maximum_buffer_size,",
		},
		{
			path: "app.java",
			src:  `registerEditor("crumb.review", allowedFileTypes, maximumBufferSize, localResourceRoots, allowRemote)`,
			want: "\n    maximumBufferSize,",
		},
		{
			path: "app.cpp",
			src: `register_editor("crumb.review", allowed_file_types, maximum_buffer_size, ` +
				`local_resource_roots, allow_remote);`,
			want: "\n    maximum_buffer_size,",
		},
		{
			path: "app.cs",
			src: `RegisterEditor("crumb.review", allowedFileTypes, maximumBufferSize, ` +
				`localResourceRoots, allowRemote);`,
			want: "\n    maximumBufferSize,",
		},
		{
			path: "app.rb",
			src: `register_editor("crumb.review", allowed_file_types, maximum_buffer_size, ` +
				`local_resource_roots, allow_remote)`,
			want: "\n    maximum_buffer_size,",
		},
		{
			path: "app.lua",
			src: `register_editor("crumb.review", allowed_file_types, maximum_buffer_size, ` +
				`local_resource_roots, allow_remote)`,
			want: "\n    maximum_buffer_size,",
		},
		{
			path: "query.sql",
			src: `SELECT COALESCE(primary_preferences, secondary_preferences, ` +
				`workspace_preferences, default_preferences) FROM users;`,
			want: "\n    workspace_preferences,",
		},
		{
			path: "package.sh",
			src: `package_release_with_cgo_disabled 'dist/viewer' './cmd/crumb-viewer' ` +
				`'linux|darwin|windows' 'bin/crumb-viewer-$target.zip'`,
			want: "\\\n    './cmd/crumb-viewer'",
		},
		{
			path: "package.json",
			src:  `{"viewType":"crumb.review","enabled":true,"values":["literal, comma","literal double spaces  "]}`,
			want: "\n  \"values\": [",
		},
		{
			path: "package.json",
			src: `defineWorkspaceCustomEditor("crumb.review", { allowedFileTypes: ` +
				`["*.crumb.diff"], preview: "local", enableScripts: true, location: "bin/crumb-viewer" })`,
			want: "\n        enableScripts: true",
		},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got := previewCode(tc.path, tc.src)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected language-shaped line breaks: %q", got)
			}
			var text strings.Builder
			for _, span := range syntaxSpans(tc.path, got) {
				text.WriteString(span.Text)
			}
			if text.String() != got {
				t.Fatal("syntax highlighting changed the displayed source")
			}
		})
	}
}

// TestPreviewIndent keeps the original base column when the viewers break up long previews.
func TestPreviewIndent(t *testing.T) {
	for path, source := range map[string]string{
		"settings.json": `{"viewType":"crumb.review","enabled":true,"values":["literal, comma","literal double spaces  "]}`,
		"key.go":        `return resolveAPIKey(endpoint, "CRUMB_API_KEY", "OPENAI_API_KEY", loadEndpointKeyringKey(endpoint))`,
	} {
		const prefix = "\t  "
		formatted := previewCode(path, source)
		want := prefix + strings.ReplaceAll(formatted, "\n", "\n"+prefix)
		if got := previewCode(path, prefix+source); got != want || !strings.Contains(got, "\n") {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// TestPreviewPreservesSensitiveOrUnrecognizedSyntax verifies that uncertain formatting leaves the
// original snippet intact.
func TestPreviewPreservesSensitiveOrUnrecognizedSyntax(t *testing.T) {
	for path, text := range map[string]string{
		"script.sh":     `handle_file "contains, commas" "a long string whose whitespace is significant (even here), yes" | tee ./results.txt`,
		"keys.go":       `return invalid("missing closing delimiter", "this should still display as the model emitted it"`,
		"api.py":        "def lookup():\n    return fetch_key(overrides, frozen_defaults)",
		"manifest.json": `{"one":"a, b","two":"this long expression does not end with a valid JSON closing brace"`,
	} {
		if got := previewCode(path, text); got != text {
			t.Fatalf("unexpected formatting of %s: %q", path, got)
		}
	}
}

// TestInlineDiffKeepsContextAndEscapesCode checks visible context and escaping in rendered code
// previews.
func TestInlineDiffKeepsContextAndEscapesCode(t *testing.T) {
	const patch = `diff --git a/x.go b/x.go
--- a/x.go
+++ b/x.go
@@ -1,3 +1,3 @@
 contextBeforeXX()
-old()
+updated()
 contextAfterXX()
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Blocks[0].Replacement = `return call("<script>")`
	var out bytes.Buffer
	if err := WriteHTML(&out, review.Review{Files: files}); err != nil {
		t.Fatal(err)
	}
	page := out.String()
	before := strings.Index(page, "contextBeforeXX")
	fold := strings.Index(page, `class="line fold-line"`)
	after := strings.Index(page, "contextAfterXX")
	if before < 0 || fold <= before || after <= fold {
		t.Fatal("expected context on both sides of the fold")
	}
	if strings.Contains(page, `call("<script>")`) || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("expected an escaped script tag in the preview")
	}
	if strings.Count(page, `class="diff-heading"`) != 1 {
		t.Fatal("expected one hunk header for the inline diff")
	}
}
