// Package integration exercises the real agent CLIs against local model replies.
package integration

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dense-analysis/crumb/internal/review"
)

const paragraph = "Always review staged documents for issues and make sure the documentation stays consistent."
const preview = "Check staged documents for consistency."

// workspace lets successive CLIs share a checkout and isolated user settings.
type workspace struct {
	home      string // Private user directory without real settings or credentials.
	repo      string // Repository with one staged document.
	xdg       string // Cache directory requested by the parent shell.
	cacheBase string // Optional CRUMB cache location outside the checkout and home.
	agentPath string // Optional child PATH for testing without a preinstalled CRUMB.
	previous  string // Review path a subsequent CLI must reuse.
}

// agent runs a single CLI with its own synthetic provider.
type agent struct {
	workspace                                      // Files shared across invocations.
	root      string                               // CRUMB checkout containing the plugin.
	env       []string                             // Explicit environment inherited by child processes.
	url       string                               // Loopback provider URL.
	skill     bool                                 // Whether this CLI expands the skill in headless mode.
	changes   string                               // Verbatim selection to pass through the plugin matcher.
	mode      viewerMode                           // Optional mode requested by the local model.
	saved     string                               // Absolute review path reported by CRUMB.
	page      string                               // HTML path returned to the CLI.
	prefix    string                               // Agent-specific MCP tool prefix.
	respond   func(http.ResponseWriter, modelTurn) // Provider streaming format.
	mu        sync.Mutex                           // Serializes model requests and final assertions.
	step      int                                  // Number of tool results observed.
	patch     review.Patch                         // Staged diff before the agent ran.
}

// viewerMode selects a live link, a portable page or automatic detection when empty.
type viewerMode string

// modelTurn asks for one tool call, or finishes the conversation with an empty name.
type modelTurn struct {
	name string         // Tool name in the agent's namespace.
	args map[string]any // JSON input for the actual MCP server.
}

// TestAgentHandoff verifies cross-agent reuse even when a host filters XDG_CACHE_HOME.
func TestAgentHandoff(t *testing.T) {
	w := newWorkspace(t)
	w.xdg = filepath.Join(w.home, "custom-cache")
	w.previous = w.runClaude(t)
	w.runCodex(t, "web", " --web")
	w.runOpenCode(t)
}

// TestConfiguredCache exercises the shared directory preference across three independent hosts.
func TestConfiguredCache(t *testing.T) {
	w := newWorkspace(t)
	w.cacheBase = t.TempDir()
	w.previous = w.runClaude(t)
	w.runCodex(t, "web", " --web")
	w.runOpenCode(t)
}

// newWorkspace isolates a test's user settings and Git repository.
func newWorkspace(t *testing.T) workspace {
	t.Helper()
	if os.Getenv("CRUMB_TEST_AGENTS") != "1" {
		t.Skip("set CRUMB_TEST_AGENTS=1 to test the agent plugins")
	}
	t.Parallel()
	home := t.TempDir()
	return workspace{home: home, repo: t.TempDir(), xdg: filepath.Join(home, ".cache")}
}

// newAgent starts a fresh local endpoint and stages the document on first use.
func (w workspace) newAgent(t *testing.T, name, prefix string, respond func(http.ResponseWriter, modelTurn)) *agent {
	t.Helper()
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
		root: root, workspace: w,
		skill: name != "opencode", prefix: prefix, respond: respond, mode: "web",
	}
	a.env = []string{
		"HOME=" + a.home, "PATH=" + cmp.Or(a.agentPath, os.Getenv("PATH")), "LANG=C.UTF-8",
		"XDG_CONFIG_HOME=" + a.home + "/.config", "XDG_CACHE_HOME=" + a.xdg,
		"XDG_DATA_HOME=" + a.home + "/.local/share", "XDG_STATE_HOME=" + a.home + "/.local/state",
		"GIT_CONFIG_NOSYSTEM=1", "NO_PROXY=127.0.0.1,localhost",
	}
	if runtime.GOOS == "windows" {
		a.env = append(a.env, "USERPROFILE="+a.home, "LocalAppData="+a.cacheDir(), "AppData="+filepath.Join(a.home, "AppData", "Roaming"))
	}
	if a.previous == "" {
		if a.cacheBase != "" {
			a.run(t, "crumb", "cache", "dir", a.cacheBase)
		}
		a.run(t, "git", "init", "-q")
		if err := os.WriteFile(filepath.Join(a.repo, "guide.md"), []byte(paragraph+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		a.run(t, "git", "add", "guide.md")
	}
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

// requests counts the expected model turns, skipping preview generation on reuse.
func (a *agent) requests() int {
	if a.previous != "" {
		return 3
	}
	return 4
}

// next validates the preceding tool result before simulating the next decision.
func (a *agent) next(t *testing.T, body string) modelTurn {
	a.step++
	switch {
	case a.step == 1:
		return a.firstTurn(t, body)
	case a.step == 2 && a.previous == "":
		match := requestID.FindStringSubmatch(body)
		if match == nil || !strings.Contains(body, paragraph) {
			t.Error("agent did not return the staged document and request ID")
			break
		}
		return modelTurn{"answer", map[string]any{"id": match[1], "proposal": map[string]string{"1": preview}}}
	case a.step == a.requests()-1:
		return a.view(t, body)
	case a.step == a.requests():
		a.checkViewer(t, body)
	default:
		t.Errorf("unexpected inference request %d", a.step)
	}
	return modelTurn{}
}

// reportedFile matches the single file on disk to the path the agent received.
func reportedFile(t *testing.T, body, pattern string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		body = strings.ReplaceAll(body, `\\`, `\`)
	}
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) != 1 || !strings.Contains(body, files[0]) {
		t.Errorf("expected one reported file matching %s, got %v: %v", pattern, files, err)
		return ""
	}
	return files[0]
}

// cacheDir returns the expected platform cache inside the fixture home.
func (w workspace) cacheDir() string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(w.home, "Library", "Caches")
	case "windows":
		return filepath.Join(w.home, "AppData", "Local")
	default:
		return filepath.Join(w.home, ".cache")
	}
}

// view passes the agent's reported cache path back to the real viewer.
func (a *agent) view(t *testing.T, body string) modelTurn {
	t.Helper()
	base := a.cacheBase
	if base == "" {
		base = a.cacheDir()
	}
	a.saved = reportedFile(t, body, filepath.Join(base, "crumb", "reviews", "*.crumb.diff"))
	if a.saved == "" {
		return modelTurn{}
	}
	if a.previous != "" && a.saved != a.previous {
		t.Errorf("expected reuse of %s, got %s", a.previous, a.saved)
	}
	args := map[string]any{"path": a.saved}
	if a.mode != "" {
		args["mode"] = a.mode
	}
	return modelTurn{"view", args}
}

// checkViewer verifies the live URL before disconnect or records the page to check after exit.
func (a *agent) checkViewer(t *testing.T, body string) {
	t.Helper()
	url := viewerURL.FindString(body)
	if a.mode == "html" || (a.mode == "" && url == "") {
		a.page = reportedFile(t, body, filepath.Join(a.repo, ".git", "crumb", "*.html"))
		return
	}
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
	if a.step != a.requests() {
		t.Fatalf("expected %d model requests, got %d", a.requests(), a.step)
	}
	if a.page != "" {
		a.checkPage(t)
	}
	if files := a.run(t, "git", "ls-files", "--others", "--", "*.crumb.diff", "*.html"); files != "" {
		t.Errorf("unexpected review files in worktree: %s", files)
	}
	data, err := os.ReadFile(a.saved)
	if err != nil {
		t.Fatal(err)
	}
	got, patch, err := review.ReadArtifact(data, a.saved)
	if err != nil || !bytes.Equal(patch, a.patch) || got.Status != review.Complete {
		t.Fatalf("agent did not preserve staged changes: %v", err)
	}
	if brief := got.Files[0].Hunks[0].Blocks[0].Brief; brief != preview {
		t.Errorf("expected synthetic brief, got %q", brief)
	}
}

// checkPage verifies that the exported viewer survives the CLI and includes the fold and source.
func (a *agent) checkPage(t *testing.T) {
	t.Helper()
	page, err := os.ReadFile(a.page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<script>", "<style>", "Staged changes", preview, paragraph} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("missing %q in standalone viewer", want)
		}
	}
}

// firstTurn checks tool discovery and passes the supplied selection to the real MCP server.
func (a *agent) firstTurn(t *testing.T, body string) modelTurn {
	t.Helper()
	if a.skill && !strings.Contains(body, "Use CRUMB's MCP tools in this conversation") {
		t.Error("agent did not load the review skill")
	}
	for _, name := range []string{"generate", "answer", "view"} {
		if !strings.Contains(body, `"`+a.prefix+name+`"`) {
			t.Errorf("missing tool %q", a.prefix+name)
		}
	}
	if a.changes == "" {
		return modelTurn{"generate", map[string]any{"source": "staged"}}
	}
	if !strings.Contains(body, a.changes) || !strings.Contains(body, `"changes"`) {
		t.Error("missing review selection or changes parameter in the initial turn")
	}
	return modelTurn{"generate", map[string]any{"source": "request", "changes": a.changes}}
}
