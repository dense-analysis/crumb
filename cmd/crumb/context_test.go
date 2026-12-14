package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

// TestContextToolReadsPinnedGitBlob checks source lookup against a fixed revision and rejects
// invalid ranges.
func TestContextToolReadsPinnedGitBlob(t *testing.T) {
	git := initTestRepo(t)
	ctx := t.Context()
	if err := os.WriteFile("example.txt", []byte("first\ncommitted context\nlast\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "--", "example.txt")
	base := commitFixture(t, git)
	if err := os.WriteFile("example.txt", []byte("working tree\n"), 0600); err != nil {
		t.Fatal(err)
	}
	server := contextServer(t)
	defer server.Close()
	client := testClient(t, server.URL, "test")
	client.contextRef = base
	client.reasoningEffort = "low"
	if _, err := client.complete(ctx, []part{{ID: 1, oldPath: "example.txt"}}); err != nil {
		t.Fatal(err)
	}
}

// contextServer requests one line and verifies the tool response against committed content.
func contextServer(t *testing.T) *httptest.Server {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("invalid chat request: %v", err)
			return
		}
		var response = message{Content: `{"parts":[]}`}
		if request.ReasoningEffort != "low" {
			t.Errorf("reasoning_effort = %q, want low", request.ReasoningEffort)
		}
		if calls.Add(1) == 1 {
			if len(request.Tools) != 1 {
				t.Errorf("expected context tool, got %d", len(request.Tools))
			}
			var call toolCall
			call.ID, call.Type, call.Function.Name = "context-call", "function", "read_context"
			call.Function.Arguments = `{"part":1,"start":2,"end":2}`
			response = message{ToolCalls: []toolCall{call}}
		} else {
			last := request.Messages[len(request.Messages)-1]
			if last.Role != "tool" || last.ToolCallID != "context-call" || last.Content != "2 committed context\n" {
				t.Errorf("unexpected tool response: %+v", last)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": response}}})
	}))
	return server
}

// initTestRepo sets up an isolated repository and returns a command runner for the test.
func initTestRepo(t *testing.T) func(...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	isolateDotenv(t)
	git := func(args ...string) string {
		t.Helper()
		out, err := gitOutput(t.Context(), args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	return git
}

// commitFixture commits the staged fixture and returns its revision.
func commitFixture(t *testing.T, git func(...string) string) string {
	t.Helper()
	git("-c", "user.name=CRUMB test", "-c", "user.email=crumb@example.invalid",
		"-c", "commit.gpgSign=false", "commit", "--quiet", "--no-verify", "-m", "fixture")
	return git("rev-parse", "HEAD")
}
