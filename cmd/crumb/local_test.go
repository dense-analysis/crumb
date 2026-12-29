package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// addedSource formats a new source file as a unified diff for the test fixtures.
func addedSource(name, body string) string {
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	const patch = `diff --git a/%s b/%s
new file mode 100644
--- /dev/null
+++ b/%s
@@ -0,0 +1,%d @@
+%s
`
	return fmt.Sprintf(patch, name, name, name, len(lines), strings.Join(lines, "\n+"))
}

// TestLocalTestCases checks which test signatures are folded without a provider.
func TestLocalTestCases(t *testing.T) {
	// Check which tests the local parser recognizes in each language.
	for _, tc := range []struct {
		name string   // Test filename used for language detection.
		body string   // Source containing tests and unrelated helpers.
		want []string // Test names expected in the previews.
	}{
		{"math_test.go", `package math

func helper() {
    prepareSomethingLongThatShouldStayOpen()
}
func TestAdd(t *testing.T) {
    if got:=add(1, 2);got!=3 { t.Errorf("wrong sum %d",got) }
}
func TestDivide(t *testing.T) {
    if got:=divide(20, 4);got!=5 { t.Errorf("wrong quotient %d",got) }
}`, []string{"TestAdd", "TestDivide"}},
		{"tests/test_prices.py", `def fixture():
    return {"total": 8}

def test_price():
    checkout = build_checkout_with_two_items()
    assert checkout.total() == 8
`, []string{"test_price"}},
		{"src/cart.test.ts", `describe('cart', () => {
  it('preserves {tax}', () => {
    const cart = checkoutWithLocalTaxes();
    expect(cart.total).toEqual(150);
  });
});`, []string{"preserves {tax}"}},
		{"__tests__/cart.js", `test("sum", () => {
  const cart = createCartWithTwoItems();
  expect(cart.total()).toEqual(200);
});`, []string{"sum"}},
		{"src/lib.rs", `#[cfg(test)]
mod tests {
    #[test]
    fn checks_total() {
        let cart = create_cart_with_tax();
        assert_eq!(cart.total(), 150);
    }
}`, []string{"checks_total"}},
		{"src/test/java/CartTest.java", `class CartTest {
    @Test
    void calculatesTotal() {
        Cart cart = createCartWithThreeItems();
        assertEquals(1000, cart.getTotal());
    }
}`, []string{"calculatesTotal"}},
		{"tools/fixtures/example.py", "print('fixture stays open')", nil},
		{"x_test.go", "package x\nfunc TestSmall(t *testing.T) {}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch := []byte(addedSource(tc.name, tc.body))
			files, err := review.ParseDiff(patch)
			if err != nil {
				t.Fatal(err)
			}
			if pending := modelFiles(t.Context(), files, false); len(pending) > 0 {
				t.Fatal("test data went to the model")
			}
			decoded := roundTripFixture(t, review.Review{Files: files}, patch, "test")
			var names []string
			for _, s := range decoded.Files[0].Sections() {
				if s.IsBrief {
					names = append(names, s.Replacement)
				}
			}
			if len(names) != len(tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, names)
			}
			for i, want := range tc.want {
				if !strings.Contains(names[i], want) {
					t.Errorf("bad case signature: %s", names[i])
				}
			}
		})
	}
}

// TestLocalIndent checks the source columns of local counts and test signatures.
func TestLocalIndent(t *testing.T) {
	patch := addedSource("evals/check/history.jsonl", "\t "+`{"model":"example","status":"failed","description":"sample entry"}`) +
		addedSource("api_test.go", "package api\n  func TestGet(t *testing.T) {\n    verifyAllExpectedRequests(t, serviceUnderTest())\n  }")
	files := parseFixture(t, patch)
	if pending := modelFiles(t.Context(), files, false); len(pending) != 0 {
		t.Fatal("local files scheduled for a provider")
	}
	var previews []string
	for _, file := range files {
		for _, section := range file.Sections() {
			if section.IsBrief {
				previews = append(previews, section.Replacement)
			}
		}
	}
	want := "\t " + `{"reviews":1,"failed":1}` + "\n  func TestGet(t *testing.T) { /* … */ }"
	if got := strings.Join(previews, "\n"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestLocalFilesCannotReachProviderOrTools verifies that local-only files stay out of model
// requests and tool results.
func TestLocalFilesCannotReachProviderOrTools(t *testing.T) {
	isolateDotenv(t)
	var patch strings.Builder
	for _, name := range []string{
		"src/package.json", "a/go.sum", "go.mod", "Cargo.lock", "Cargo.toml",
		"yarn.lock", "pnpm-lock.yaml", "requirements-dev.txt", "pyproject.toml",
		"uv.lock", "pylock.test.toml", "requirements.in", ".terraform.lock.hcl",
		"Pipfile.lock", "pom.xml", "package-lock.json", ".env.example", ".golangci.yml",
		"src/.codex/config.toml", "testdata/diff.txt", "helpers_test.go", "tests/support.js",
		"evals/run/history.jsonl", "old.crumb.diff",
		"AGENTS.md", "src/CLAUDE.md", ".claude/rules/format.md", ".codex/agents/audit.toml",
		".github/copilot-instructions.md", "cmd/crumb/prompts.go", "agents/check.prompt.yml",
	} {
		patch.WriteString(addedSource(name, "// excluded-rows"))
		var tool toolCall
		tool.Type = "function"
		tool.Function.Name = "read_context"
		tool.Function.Arguments = `{"part":1,"start":1,"end":1}`
		if got := readContext(t.Context(), "HEAD", []part{{oldPath: name}}, tool); got != "Context is unavailable for locally handled files." {
			t.Errorf("%s: %s", name, got)
		}
	}
	patch.WriteString(addedSource("types.go", `package types
import "time"
type Item struct { When time.Time }`))
	patch.WriteString(addedSource("src/accessors.go", `package work
type Data struct { value int }
func (d Data) Value() int {return d.value}`))
	patch.WriteString(addedSource("src/work.go", `package work
func Work() {doExpensiveWorkWithConfiguration(defaultSettings(), loadEnvironment())}`))
	files := parseFixture(t, patch.String())
	checkProviderInput(t, files)
	changed := files[len(files)-2]
	changed.OldPath = changed.NewPath
	if goAlreadyConcise(changed) {
		t.Fatal("small edits in existing functions must remain eligible")
	}
	for _, name := range []string{
		"a/package.json", "tools/x_test.go", "examples/old.crumb.diff", "evals/before/history.jsonl",
		"AGENTS.md", ".cursor/rules/safety.mdc",
	} {
		files[len(files)-1].OldPath = name
		if len(modelFiles(t.Context(), files[len(files)-1:], false)) != 0 {
			t.Error("old path bypassed exclusion")
		}
	}
}

// TestPromptOnlyReview keeps prompt changes visible before local test folding or incremental reuse.
func TestPromptOnlyReview(t *testing.T) {
	isolateDotenv(t)
	const suite = `package example
func TestCheck(t *testing.T) {
    checkLongOperationWithInputsAndOutputs(t, expectedResults(), currentResults())
}`
	patch := addedSource("AGENTS.md", "Review every change to agent instructions.") +
		addedSource("prompts/helper_test.go", suite) +
		"--- a/notes.md\n+++ b/CLAUDE.md\n@@ -1 +1 @@\n-old\n+new\n"
	old := review.Review{Files: parseFixture(t, patch), Model: "previous"}
	old.Files[0].Hunks[0].Blocks[0].Brief = "Saved preview."
	cmd := reviewCommand{input: "instructions.diff"}
	if err := os.WriteFile(cmd.input, []byte(patch), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := cmd.prepare(t.Context(), old)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.pending) != 0 || len(plan.reused) != 0 {
		t.Fatal("prompts entered model work or fold reuse")
	}
	if err := plan.generate(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if plan.totals.Turns != 0 || plan.result.Notice != "" {
		t.Fatal("a prompt-only diff should need no model or coverage warning")
	}
	for _, file := range plan.result.Files {
		if file.Sections()[0].IsBrief {
			t.Errorf("prompt %q was folded", file.Path())
		}
	}
}

// checkProviderInput verifies that the only model request contains the eligible source file.
func checkProviderInput(t *testing.T, files []review.File) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		req, ok := readInitialChat(t, r, &parts)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if len(parts) != 1 || parts[0].Path != "src/work.go" || strings.Contains(req.Messages[1].Content, "excluded-rows") {
			t.Error("unexpected context")
		}
		writeChatReply(w, `{"parts":[{"id":1,"blocks":[{"end":2,"keep":true}]}]}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, "demo")
	if _, err := summarize(t.Context(), client, files); err != nil || client.usage.Turns != 1 {
		t.Fatal("expected only one model call")
	}
}

// TestLocalCasesAcrossPartialHunks checks how test cases are displayed when a patch contains only
// part of the source.
func TestLocalCasesAcrossPartialHunks(t *testing.T) {
	git := initTestRepo(t)
	const name = "math_test.go"
	const source = `package math
func TestAdd(t *testing.T) {
 checkSum(t, createFirstValue(), createSecondValue(), expectedSum())
}

func TestDivide(t *testing.T) {
 checkDivision(t, createDividend(), createDivisor(), expectedQuotient())
}
`
	var ids []string
	for _, s := range []string{source, strings.ReplaceAll(source, "expected", "newExpected")} {
		if err := os.WriteFile(name, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, git("hash-object", "-w", name))
	}
	patch, err := gitOutput(t.Context(), "diff", "--unified=0", ids[0], ids[1])
	if err != nil {
		t.Fatal(err)
	}
	files := parseFixture(t, string(patch))
	if len(files) != 1 || len(files[0].Hunks) != 2 {
		t.Fatal("expected two separate edits")
	}
	files[0].OldPath, files[0].NewPath = name, name
	if len(modelFiles(t.Context(), files, true)) != 0 {
		t.Fatal("test cases passed to model")
	}
	for i, want := range []string{"TestAdd", "TestDivide"} {
		blocks := files[0].Hunks[i].Blocks
		if len(blocks) != 1 || !strings.Contains(blocks[0].Replacement, want) {
			t.Errorf("hunk %d missing case %s", i, want)
		}
	}
}
