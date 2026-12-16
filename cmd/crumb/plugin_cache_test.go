package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// isolatePluginCache redirects all platform cache lookups to the test's private home.
func isolatePluginCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData", "AppData", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	base, err := reviewCache()
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// cachedReview checks the actual tool response and permissions without predicting the cache key.
func cachedReview(t *testing.T, saved, cache string) string {
	t.Helper()
	line, _, _ := strings.Cut(saved, "\n")
	path, ok := strings.CutPrefix(line, "Saved ")
	if !ok || filepath.Dir(path) != cache || !strings.HasSuffix(path, ".crumb.diff") {
		t.Fatalf("unexpected cache path in %q", saved)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Errorf("review accessible to other users: %v", info.Mode())
	}
	return path
}

// TestReviewPaths checks stable keys for moving comparisons and isolation across checkouts.
func TestReviewPaths(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	path := func(revision string) string {
		t.Helper()
		input := reviewCommand{source: "comparison", revision: revision}
		o, err := input.cacheEntry(t.Context(), cache)
		if err != nil {
			t.Fatal(err)
		}
		return o.output
	}
	const selection = "feature/topic...HEAD"
	first := path(selection)
	writePluginFile(t, "guide.md", "Document the book.\n")
	git("add", "guide.md")
	commitFixture(t, git)
	git("branch", "feature/topic")
	writePluginFile(t, "guide.md", "Document the book and check its spelling.\n")
	git("add", "guide.md")
	commitFixture(t, git)
	if path(selection) != first {
		t.Error("moving HEAD invalidated the comparison")
	}
	for _, revision := range []string{"feature/topic..HEAD", "feature/topic", "HEAD~1...HEAD"} {
		if path(revision) == first {
			t.Errorf("comparison %q reused a different range", revision)
		}
	}
	if err := os.Mkdir("subdir", 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("subdir")
	if path(selection) != first {
		t.Error("changing directories invalidated the comparison")
	}
	git("switch", "-q", "-c", "other")
	if path(selection) == first {
		t.Error("different branches shared an output")
	}
	initTestRepo(t)
	if path(selection) == first {
		t.Error("different repositories shared an output")
	}
}

// TestHTMLPath keeps exported pages inside shared Git metadata or a private cache.
func TestHTMLPath(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	root := git("rev-parse", "--show-toplevel")
	if err := os.Mkdir("subdir", 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("subdir")
	source := filepath.Join(root, "review.crumb.diff")
	got := sharedPages(t.Context(), source, cache)
	dir := filepath.Join(root, ".git", "crumb")
	if got != dir {
		t.Fatalf("expected shared page, got %q", got)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Skip(err)
	}
	if got := sharedPages(t.Context(), source, cache); got != "" {
		t.Fatalf("expected private fallback, got %q", got)
	}
}

// TestPluginStorage runs independent processes in a shared synthetic home and checkout.
func TestPluginStorage(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", dir, ".", "../crumb-viewer").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Run("conflict", checkWriters)
	t.Run("repositories", checkRepositories)
	t.Run("readOnly", checkReadOnlyPages)
	t.Run("temporary", checkTemporaryReviews)
	t.Run("CLI", checkCLIReuse)
	t.Run("diff", checkDiffCache)
}

// checkWriters proves a slow process cannot replace a newer completed artifact.
func checkWriters(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	a, b := startPlugin(t), startPlugin(t)
	in := generateInput{Source: "staged"}
	start := func(c *agentClient, word string) answerInput {
		t.Helper()
		writePluginFile(t, "guide.md", "Check the "+word+" chapter carefully and review every single example before publishing the updated guide.\n")
		git("add", "guide.md")
		id := hostID(t, pluginCall(t, c, "generate", in, false))
		return answerInput{ID: id, Proposal: map[string]any{"1": "Check the " + word + " chapter."}}
	}
	for _, word := range []string{"first", "second"} {
		old := start(a, "old")
		newer := start(b, word)
		saved := pluginCall(t, b, "answer", newer, false)
		path := cachedReview(t, saved, cache)
		if msg := pluginCall(t, a, "answer", old, true); !strings.Contains(msg, "changed during generation") {
			t.Fatal(msg)
		}
		_, patch, err := gitDiff(t.Context(), in.Source, "")
		if err != nil {
			t.Fatal(err)
		}
		checkHostReview(t, saved, path, patch, "Check the "+word+" chapter.")
	}
}

// checkRepositories switches one server between checkouts and checks full diffs and page ownership.
func checkRepositories(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	first := git("rev-parse", "--show-toplevel")
	conn := startPlugin(t)
	git = initTestRepo(t)
	second := git("rev-parse", "--show-toplevel")
	git("config", "diff.relative", "true")
	if err := os.Mkdir("nested", 0700); err != nil {
		t.Fatal(err)
	}
	writePluginFile(t, "root.lock", "only in the second repository\n")
	writePluginFile(t, "nested/sub.lock", "nested file\n")
	git("add", "root.lock", "nested/sub.lock")
	in := generateInput{Source: "staged", Repository: filepath.Join(second, "nested")}
	saved := pluginCall(t, conn, "generate", in, false)
	path := cachedReview(t, saved, cache)
	_, patch, err := gitDiff(t.Context(), "staged", "")
	if err != nil {
		t.Fatal(err)
	}
	checkHostReview(t, saved, path, patch, "")
	in.Repository = second
	if got := pluginCall(t, conn, "generate", in, false); got != saved {
		t.Fatal("changing directory moved the cache")
	}
	in.Repository = first
	if got := pluginCall(t, conn, "generate", in, false); got == saved {
		t.Fatal("different repositories shared one cache entry")
	}
	page := viewInput{Path: path, Mode: "html"}
	if got := pluginCall(t, conn, "view", page, false); filepath.Dir(got) != cache {
		t.Errorf("foreign page in %s", got)
	}
	page.Repository = second
	if got := pluginCall(t, conn, "view", page, false); filepath.Dir(got) != filepath.Join(second, ".git", "crumb") {
		t.Errorf("wrong page location %s", got)
	}
	in.Repository, in.Output = second, "copy.crumb.diff"
	checkHostReview(t, pluginCall(t, conn, "generate", in, false), filepath.Join(second, in.Output), patch, "")
}

// checkReadOnlyPages verifies a pre-existing unwritable shared directory falls back to the cache.
func checkReadOnlyPages(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "root.lock", "change\n")
	git("add", "root.lock")
	dir := filepath.Join(".git", "crumb")
	if err := os.Mkdir(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0700) }()
	if f, err := os.CreateTemp(dir, "test"); err == nil {
		_ = f.Close()
		t.Skip("directory permits writes")
	}
	conn := startPlugin(t)
	path := cachedReview(t, pluginCall(t, conn, "generate", generateInput{Source: "working"}, false), cache)
	if page := pluginCall(t, conn, "view", viewInput{Path: path, Mode: "html"}, false); filepath.Dir(page) != cache {
		t.Fatalf("no private fallback: %q", page)
	}
}

// TestMovingPullRequest keeps explicit ranges separate from local changes and other PRs.
func TestMovingPullRequest(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "example.lock", "base\n")
	git("add", "example.lock")
	base := commitFixture(t, git)
	git("branch", "target")
	linked := filepath.Join(t.TempDir(), "other")
	git("worktree", "add", "-q", "-b", "pr-42", linked)
	writePluginFile(t, "example.lock", "local\n")
	conn := pluginClient(t)
	in := generateInput{Source: "comparison", Revision: "target...pr-42"}
	update := func(version string) string {
		t.Helper()
		t.Run(version, func(t *testing.T) {
			t.Chdir(linked)
			writePluginFile(t, "example.lock", version+"\n")
			git("add", "example.lock")
			commitFixture(t, git)
		})
		saved := pluginCall(t, conn, "generate", in, false)
		path := cachedReview(t, saved, cache)
		want, err := gitOutput(t.Context(), "diff", base, "pr-42", "--")
		if err != nil {
			t.Fatal(err)
		}
		checkHostReview(t, saved, path, want, "")
		return path
	}
	path := update("first")
	git("branch", "pr-43", "pr-42")
	if update("second") != path {
		t.Error("a moving PR changed cache paths")
	}
	for _, other := range []generateInput{
		{Source: "comparison", Revision: "target...pr-43"},
		{Source: "comparison", Revision: in.Revision, Repository: linked},
	} {
		if got := cachedReview(t, pluginCall(t, conn, "generate", other, false), cache); got == path {
			t.Error("different PRs or worktrees collided")
		}
	}
}

// TestReplacementCheckout prevents a later clone from claiming an earlier checkout's pages.
func TestReplacementCheckout(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	in := reviewCommand{source: "working"}
	first, err := in.cacheEntry(t.Context(), cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(".git", "old-metadata"); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	next, err := in.cacheEntry(t.Context(), cache)
	if err != nil {
		t.Fatal(err)
	}
	if next.output == first.output || sharedPages(t.Context(), first.output, cache) != "" {
		t.Error("second repository claimed the first repository's review")
	}
}

// TestOldCache reuses previews from the original key and publishes only to the new checkout key.
func TestOldCache(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "guide.md", "Read each chapter carefully and check every example before sending the book for publication.\n")
	git("add", "guide.md")
	old := cacheKey(git("rev-parse", "--show-toplevel")+"\n", git("symbolic-ref", "HEAD")+"\n", "")
	legacy := filepath.Join(cache, "staged-"+old+".crumb.diff")
	conn := pluginClient(t)
	input := generateInput{Source: "staged"}
	batch := pluginCall(t, conn, "generate", input, false)
	reply := answerInput{ID: hostID(t, batch), Proposal: map[string]any{"1": "Check every example."}}
	saved := pluginCall(t, conn, "answer", reply, false)
	path := cachedReview(t, saved, cache)
	if err := os.Rename(path, legacy); err != nil {
		t.Fatal(err)
	}
	if got := pluginCall(t, pluginClient(t), "generate", input, false); got != saved {
		t.Fatal("the upgrade requested new previews")
	}
	_, patch, err := gitDiff(t.Context(), "staged", "")
	if err != nil {
		t.Fatal(err)
	}
	checkHostReview(t, saved, path, patch, "Check every example.")
}

// checkTemporaryReviews opens uncached reviews and checks that disconnect removes session files.
func checkTemporaryReviews(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "a.lock", "change\n")
	git("add", "a.lock")
	for _, mode := range []string{"request", "disabled", "blocked"} {
		var dir string
		t.Run(mode, func(t *testing.T) {
			input := generateInput{Source: "staged", NoCache: mode == "request"}
			switch mode {
			case "disabled":
				cacheCommand(t, "disable")
			case "blocked":
				if err := os.Chmod(cache, 0500); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = os.Chmod(cache, 0700) }()
				if f, err := os.CreateTemp(cache, "test"); err == nil {
					_ = f.Close()
					t.Skip("directory permits writes")
				}
			}
			c := startPlugin(t)
			saved := pluginCall(t, c, "generate", input, false)
			path, _, _ := strings.Cut(strings.TrimPrefix(saved, "Saved "), "\n")
			dir = filepath.Dir(path)
			if dir == cache || !strings.Contains(saved, "Temporary review") {
				t.Fatalf("expected a session review, got %q", saved)
			}
			page := pluginCall(t, c, "view", viewInput{Path: path, Mode: "html"}, false)
			if filepath.Dir(page) != dir {
				t.Fatalf("persisted temporary page %s", page)
			}
			checkCacheFile(t, page, true)
		})
		checkCacheFile(t, dir, false)
		cacheCommand(t, "enable")
	}
	checkCacheFile(t, filepath.Join(".git", "crumb"), false)
}

// cacheCommand runs the public management command in the fixture's isolated home.
func cacheCommand(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("crumb", append([]string{"cache"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("cache %v: %v, %s", args, err, out)
	}
	return string(out)
}

// checkCLIReuse shares model decisions between agents, stdout, JSON and explicitly named files.
func checkCLIReuse(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "guide.md", "Read each chapter carefully and check every example before sending the book for publication.\n")
	git("add", "guide.md")
	input := generateInput{Source: "staged"}
	c := startPlugin(t)
	batch := pluginCall(t, c, "generate", input, false)
	const brief = "Check every example."
	reply := answerInput{ID: hostID(t, batch), Proposal: map[string]any{"1": brief}}
	path := cachedReview(t, pluginCall(t, c, "answer", reply, false), cache)
	result := cliReview(t, nil, "-staged")
	if result.Files[0].Hunks[0].Blocks[0].Brief != brief {
		t.Fatal("stdout lost the cached preview")
	}
	out, err := exec.Command("crumb", "-staged", "-json").Output()
	if err != nil || !strings.Contains(string(out), brief) {
		t.Fatalf("JSON lost the cached preview: %s, %v", out, err)
	}
	const named = "copy.crumb.diff"
	writePluginFile(t, named, "old output")
	runStagedReview(t, "crumb", named, 0)
	checkCacheBypass(t, path, named)
	cacheCommand(t, "clear")
	if result := runStagedReview(t, "crumb", named, 0); result.Status == review.Complete {
		t.Fatal("a named output seeded a cleared cache")
	}
}

// checkCacheBypass verifies that both switches skip reads and leave the stored artifact untouched.
func checkCacheBypass(t *testing.T, path, named string) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if result := cliReview(t, nil, "-staged", "-no-cache"); result.Status == review.Complete {
		t.Fatal("reused previews despite -no-cache")
	}
	cacheCommand(t, "disable")
	if result := runStagedReview(t, "crumb", named, 0); result.Status == review.Complete {
		t.Fatal("reused a preview with caching disabled")
	}
	after, err := os.Stat(path)
	if err != nil || !sameVersion(before, after) {
		t.Fatal("overwrote a disabled cache")
	}
	cacheCommand(t, "enable")
	if result := cliReview(t, nil, "-staged"); result.Status != review.Complete {
		t.Fatal("did not recover the cached preview")
	}
}

// cliReview decodes a real stdout review in the caller's isolated checkout.
func cliReview(t *testing.T, input []byte, args ...string) review.Review {
	t.Helper()
	cmd := exec.Command("crumb", args...)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := review.ReadArtifact(out, "")
	if err != nil {
		t.Fatal(err)
	}
	return result
}
