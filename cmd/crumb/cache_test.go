package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCacheMaintenance checks age, persistent size limits and cleanup of only generated names.
func TestCacheMaintenance(t *testing.T) {
	git := initTestRepo(t)
	dir := isolatePluginCache(t)
	pages := pageDirectory(git("rev-parse", "--show-toplevel"))
	if err := os.Mkdir(pages, 0700); err != nil {
		t.Fatal(err)
	}
	put := func(dir, name string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, make([]byte, 600<<10), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		return path
	}
	expired := put(dir, "working-"+cacheKey("old")+".crumb.diff", reviewLifetime+time.Hour)
	named := put(dir, "manual.crumb.diff", reviewLifetime+time.Hour)
	other := put(pages, "notes.html", reviewLifetime+time.Hour)
	old := put(dir, "unstaged-"+cacheKey("repo")+"-"+cacheKey("one")+".crumb.diff", time.Hour)
	page := put(pages, cacheKey("two")+".html", reviewLifetime+time.Hour)
	newest := put(dir, "staged-"+cacheKey("three")+".crumb.diff", 0)
	pruneAfterSave(newest)
	checkCacheFile(t, expired, false)
	checkCacheFile(t, old, true)
	run := func(args ...string) {
		t.Helper()
		var out strings.Builder
		if err := runCache(t.Context(), args, &out); err != nil || !strings.Contains(out.String(), dir) {
			t.Fatalf("%q: %q, %v", args, out.String(), err)
		}
	}
	run("status")
	checkCacheFile(t, page, true)
	run("prune")
	checkCacheFile(t, page, false)
	run("limit", "1")
	checkCacheFile(t, old, false)
	checkCacheFile(t, newest, true)
	latest := put(dir, cacheKey("four")+".html", 0)
	pruneAfterSave(latest)
	checkCacheFile(t, newest, false)
	checkCacheFile(t, latest, true)
	run("clear")
	checkCacheFile(t, latest, false)
	checkCacheFile(t, named, true)
	checkCacheFile(t, other, true)
	for _, args := range [][]string{{"limit", "0"}, {"limit", "-1"}, {"limit", "bad"}, {"clear", "extra"}} {
		if err := runCache(t.Context(), args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

// checkCacheFile verifies cleanup without reading potentially large cached data.
func checkCacheFile(t *testing.T, path string, exists bool) {
	t.Helper()
	if _, err := os.Stat(path); exists && err != nil || !exists && !os.IsNotExist(err) {
		t.Errorf("expected %q exists=%t: %v", path, exists, err)
	}
}

// TestCacheRecovery rebuilds a corrupt private cache while preserving a user-named output.
func TestCacheRecovery(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "a.lock", "index\n")
	git("add", "a.lock")
	writePluginFile(t, "a.lock", "working\n")
	c := pluginClient(t)
	seen := map[string]bool{}
	for _, source := range []changeSource{"working", "staged", "unstaged"} {
		input := generateInput{Source: source}
		saved := pluginCall(t, c, "generate", input, false)
		path := cachedReview(t, saved, cache)
		if seen[path] {
			t.Fatalf("shared selection %s", source)
		}
		seen[path] = true
		if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := pluginCall(t, c, "generate", input, false); got != saved {
			t.Fatal(got)
		}
		_, patch, err := gitDiff(t.Context(), source, "")
		if err != nil {
			t.Fatal(err)
		}
		checkHostReview(t, saved, path, patch, "")
	}
	const name = "mine.crumb.diff"
	writePluginFile(t, name, "invalid")
	pluginCall(t, c, "generate", generateInput{Source: "working", Output: name}, true)
	if raw, err := os.ReadFile(name); err != nil || string(raw) != "invalid" {
		t.Fatal("damaged a named file")
	}
}

// TestCacheSettings keeps preferences across cleanup, changes of host environment and restarts.
func TestCacheSettings(t *testing.T) {
	initTestRepo(t)
	dir := isolatePluginCache(t)
	run := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := runCache(t.Context(), args, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	root := t.TempDir()
	run("dir", root)
	run("limit", "4")
	run("disable")
	run("clear")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	custom := filepath.Join(root, "crumb", "reviews")
	status := run()
	if !strings.Contains(status, "disabled, 4 MiB") || !strings.Contains(status, custom) {
		t.Fatal(status)
	}
	if got, err := reviewCache(); err != nil || got != "" {
		t.Fatalf("enabled after clear: %s %v", got, err)
	}
	checkCacheFile(t, custom, false)
	run("enable")
	if got, err := reviewCache(); err != nil || got != custom {
		t.Fatalf("wrong configured cache: %s %v", got, err)
	}
	if status := run("dir", "default"); !strings.Contains(status, dir) {
		t.Fatal(status)
	}
	if err := runCache(t.Context(), []string{"dir", "relative"}, io.Discard); err == nil {
		t.Fatal("accepted a relative path")
	}
}
