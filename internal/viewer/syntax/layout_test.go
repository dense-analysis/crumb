package syntax

import (
	"strings"
	"testing"
)

// TestLanguageLayouts checks breakpoints and punctuation for non-call syntax.
func TestLanguageLayouts(t *testing.T) {
	for _, tc := range []struct {
		paths  string // Filenames with a shared syntax.
		source string // Original preview.
		want   string // Expected fragment including a line break.
	}{
		{
			paths:  "query.sql query.pgsql",
			source: "SELECT first_user_profile_column, second_user_profile_column, third_user_profile_column FROM users;",
			want:   "third_user_profile_column\nFROM users;",
		},
		{
			paths:  "query.gql",
			source: `query { users(first: 20, after: "first-user-name", before: "last-user-name-length") { id } }`,
			want:   "first: 20,\n  after:",
		},
		{
			paths:  "card.html card.vue card.astro card.svg",
			source: `<panel width="140" height="200" title="long content" description="colorful, with shiny details"/>`,
			want:   "\n  description=\"colorful, with shiny details\"\n/>",
		},
		{
			paths:  "card.jsx card.tsx",
			source: `<ReviewPane selectedUser={currentUser} visibleDocuments={allVisibleDocuments} interactive={false}/>`,
			want:   "\n    interactive={false}\n/>",
		},
		{
			paths:  "theme.css theme.scss theme.less",
			source: ".highlighted { background-color: var(--highlighted-background); display: inline-flex; color: white; }",
			want:   ";\n  display: inline-flex;",
		},
		{
			paths:  "main.tfvars main.toml",
			source: `subnets = ["primary-regional-subnet", "secondary-regional-subnet", "new-regional-subnet"]`,
			want:   ",\n  \"secondary-regional-subnet\",",
		},
		{
			paths:  "config.yaml",
			source: `active: [client.primary, client.secondary, "frontend, admin", client.support, user.workflows]`,
			want:   "\n  \"frontend, admin\",",
		},
		{
			paths:  "app.clj app.scm app.lisp app.rkt app.el app.janet app.fnl",
			source: "(configure-editor primary-file-selection secondary-file-selection maximum-editor-buffer-size enabled-file-types)",
			want:   "(configure-editor\n  primary-file-selection\n",
		},
		{
			paths:  "app.fs app.ml",
			source: "let values = [ primaryOperations; secondaryOperations; additionalOperations; finalOperations ]",
			want:   "primaryOperations;\n  secondaryOperations;",
		},
		{
			paths:  "CMakeLists.txt",
			source: "target_link_libraries(viewer PRIVATE review_loader terminal_renderer browser_renderer shared_utilities)",
			want:   "target_link_libraries(\n  viewer\n  PRIVATE",
		},
		{
			paths:  "schema.proto",
			source: "message UserProfile { string display_name = 1; string primary_email = 2; bool verified = 3; }",
			want:   "{\n  string display_name = 1;\n  string primary_email",
		},
		{
			paths:  "data.thrift",
			source: "struct UserProfile { 1:string primary_email; 2:string secondary_email; 3:bool verified; }",
			want:   "{\n  1:string primary_email;\n  2:string secondary_email;",
		},
		{
			paths:  "controller.m",
			source: "[controller openDocument:primaryDocument withOptions:additionalConfiguration completionHandler:callback];",
			want:   "\n    withOptions:additionalConfiguration\n",
		},
		{
			paths:  "service.proto",
			source: "service Editor { rpc Get(Query) returns (Response); rpc Put(Query) returns (Response); }",
			want:   "{\n  rpc Get(Query) returns (Response);\n  rpc Put",
		},
		{
			paths:  "math.wat",
			source: "(module (func (result i32) (i32.add (i32.const 100000000) (i32.const 200000000))))",
			want:   "(i32.add\n  (i32.const 100000000)\n  (i32.const 200000000)",
		},
		{
			paths:  "app.bicep",
			source: "var names = concat(primaryFileSelection, secondaryFileSelection, maximumEditorBufferSize, enabledFileTypes)",
			want:   "concat(\n    primaryFileSelection,",
		},
		{
			paths:  "main.purs",
			source: "values = [primaryOperations, secondaryOperations, additionalOperations, finalOperations]",
			want:   "[\n  primaryOperations,",
		},
		{
			paths:  "config.nu config.edn",
			source: "[primary-file-selection secondary-file-selection maximum-editor-buffer-size enabled-file-types]",
			want:   "[\n  primary-file-selection\n  secondary-file-selection",
		},
	} {
		for _, path := range strings.Fields(tc.paths) {
			t.Run(path, func(t *testing.T) {
				got := Format(path, tc.source)
				if !strings.Contains(got, tc.want) {
					t.Errorf("missing %q in %q", tc.want, got)
				}
			})
		}
	}
}

// TestContinuations checks that a language's required continuation marker stays with the preceding line.
func TestContinuations(t *testing.T) {
	const command = "package_release 'build/artifacts' './cmd/crumb-viewer' 'linux|darwin|windows' 'dist/output'"
	const call = "configureEditor(primaryFileSelection, secondaryFileSelection, maximumEditorBufferSize, enabledFileTypes)"
	for _, tc := range []struct {
		path   string // Filename selecting a continuation rule.
		source string // Single-line command or call.
		marker string // Required last characters before each newline.
	}{
		{"run.sh", command, " \\"},
		{"run.fish", command, " \\"},
		{"Dockerfile.dev", "RUN " + command, " \\"},
		{"Makefile", "build: lib/one.o lib/two.o lib/three.o lib/four.o lib/five.o lib/six.o lib/seven.o", " \\"},
		{"run.tcl", "loadEditor primaryFileSelection secondaryFileSelection maximumEditorBufferSize enabledFileTypes", " \\"},
		{"run.ps1", "Get-Item -Path 'my directory' -Filter 'some long filter with spaces' -Include '*files*' -Force", " `"},
		{"run.f90", "call " + call, " &"},
		{"run.m", call + ";", " ..."},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got := Format(tc.path, tc.source)
			if !strings.Contains(got, "\n") || strings.Contains(strings.ReplaceAll(got, tc.marker+"\n", ""), "\n") {
				t.Fatalf("expected %q before every line break in %q", tc.marker, got)
			}
		})
	}
}
