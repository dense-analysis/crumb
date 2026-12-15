// Package integration exercises the real agent CLIs against local model replies.
package integration

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dense-analysis/crumb/internal/review"
)

const paragraph = "Always review staged documents for issues and make sure the documentation stays consistent."
const preview = "Check staged documents for consistency."

// agent runs a single CLI with its own home, Git repository and synthetic provider.
type agent struct {
	home    string                               // Empty user directory without real settings or credentials.
	root    string                               // CRUMB checkout containing the plugin.
	repo    string                               // Repository with one staged document.
	env     []string                             // Explicit environment inherited by child processes.
	url     string                               // Loopback provider URL.
	skill   bool                                 // Whether this CLI expands the skill in headless mode.
	prefix  string                               // Agent-specific MCP tool prefix.
	respond func(http.ResponseWriter, modelTurn) // Provider streaming format.
	mu      sync.Mutex                           // Serializes model requests and final assertions.
	step    int                                  // Number of tool results observed.
	patch   review.Patch                         // Staged diff before the agent ran.
}

// modelTurn asks for one tool call, or finishes the conversation with an empty name.
type modelTurn struct {
	name string         // Tool name in the agent's namespace.
	args map[string]any // JSON input for the actual MCP server.
}

// newAgent prepares an independent working tree and a local model endpoint.
func newAgent(t *testing.T, name, prefix string, respond func(http.ResponseWriter, modelTurn)) *agent {
	t.Helper()
	if os.Getenv("CRUMB_TEST_AGENTS") != "1" {
		t.Skip("set CRUMB_TEST_AGENTS=1 to test the agent plugins")
	}
	t.Parallel()
	for _, cmd := range []string{name, "crumb", "crumb-viewer"} {
		if _, err := exec.LookPath(cmd); err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	a := &agent{
		root: root, repo: t.TempDir(), home: t.TempDir(),
		skill: name != "opencode", prefix: prefix, respond: respond,
	}
	a.env = []string{
		"HOME=" + a.home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8",
		"XDG_CONFIG_HOME=" + a.home + "/.config", "XDG_CACHE_HOME=" + a.home + "/.cache",
		"XDG_DATA_HOME=" + a.home + "/.local/share", "XDG_STATE_HOME=" + a.home + "/.local/state",
		"GIT_CONFIG_NOSYSTEM=1", "NO_PROXY=127.0.0.1,localhost",
	}
	a.run(t, "git", "init", "-q")
	if err := os.WriteFile(filepath.Join(a.repo, "guide.md"), []byte(paragraph+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.run(t, "git", "add", "guide.md")
	a.patch = review.Patch(a.run(t, "git", "diff", "--cached"))
	server := httptest.NewServer(a.provider(t))
	t.Cleanup(server.Close)
	a.url = server.URL
	return a
}

// run captures diagnostics from a CLI running exclusively in the fixture environment.
func (a *agent) run(t *testing.T, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env, cmd.Dir = a.env, a.repo
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	return string(out)
}

// provider serves only the two inference routes used by the three agents.
func (a *agent) provider(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/v1/messages" && r.URL.Path != "/v1/responses") {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		turn := a.next(t, string(body))
		if turn.name != "" {
			turn.name = a.prefix + turn.name
		}
		a.respond(w, turn)
	})
}

var requestID = regexp.MustCompile(`proposal and id ([A-Za-z0-9_-]+)`)
var viewerURL = regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/`)

// next validates the preceding tool result before simulating the next decision.
func (a *agent) next(t *testing.T, body string) modelTurn {
	a.step++
	switch a.step {
	case 1:
		a.checkTools(t, body)
		return modelTurn{"generate", map[string]any{"source": "staged"}}
	case 2:
		match := requestID.FindStringSubmatch(body)
		if match == nil || !strings.Contains(body, paragraph) {
			t.Error("agent did not return the staged document and request ID")
			break
		}
		return modelTurn{"answer", map[string]any{"id": match[1], "proposal": map[string]string{"1": preview}}}
	case 3:
		if !strings.Contains(body, "Saved ") || !strings.Contains(body, "review.crumb.diff") {
			t.Error("agent did not report the saved review")
		}
		return modelTurn{"view", map[string]any{"path": "review.crumb.diff"}}
	case 4:
		a.checkViewer(t, viewerURL.FindString(body))
	default:
		t.Errorf("unexpected inference request %d", a.step)
	}
	return modelTurn{}
}

// checkViewer checks the real web viewer before the CLI shuts down its MCP connection.
func (a *agent) checkViewer(t *testing.T, url string) {
	t.Helper()
	if url == "" {
		t.Error("agent did not receive the viewer URL")
		return
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(url + "raw.diff")
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = res.Body.Close() }()
	patch, err := io.ReadAll(res.Body)
	if err != nil || !bytes.Equal(patch, a.patch) {
		t.Errorf("viewer did not return the original patch: %v", err)
	}
}

// check verifies that the standalone decoder can open the agent's completed review.
func (a *agent) check(t *testing.T) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.step != 4 {
		t.Fatalf("expected four model requests, got %d", a.step)
	}
	path := filepath.Join(a.repo, "review.crumb.diff")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, patch, err := review.ReadArtifact(data, path)
	if err != nil || !bytes.Equal(patch, a.patch) || got.Status != review.Complete {
		t.Fatalf("agent did not preserve staged changes: %v", err)
	}
	if brief := got.Files[0].Hunks[0].Blocks[0].Brief; brief != preview {
		t.Errorf("expected synthetic brief, got %q", brief)
	}
}

// checkTools ensures the command was expanded and all three tools were advertised.
func (a *agent) checkTools(t *testing.T, body string) {
	t.Helper()
	if a.skill && !strings.Contains(body, "Use CRUMB's MCP tools in this conversation") {
		t.Error("agent did not load the review skill")
	}
	for _, name := range []string{"generate", "answer", "view"} {
		if !strings.Contains(body, `"`+a.prefix+name+`"`) {
			t.Errorf("missing tool %q", a.prefix+name)
		}
	}
}
