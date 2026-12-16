package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/dense-analysis/crumb/internal/review"
)

const defaultCacheMiB = 256
const reviewLifetime = 30 * 24 * time.Hour
const cacheUsage = "crumb cache [status|enable|disable|dir PATH|limit MiB|prune|clear]"

// Only generated names are disposable, including the original single-hash cache entries.
var cachedPatch = regexp.MustCompile(`^(working|staged|unstaged|comparison|diff|stdin)-([0-9a-f]{32}-)?[0-9a-f]{32}\.crumb\.diff$`)
var cachedPage = regexp.MustCompile(`^[0-9a-f]{32}\.html$`)

// cachePolicy keeps user preferences separate from disposable reviews.
type cachePolicy struct {
	Disabled bool        `json:"disabled"`       // Skip automatic review storage.
	Base     string      `json:"base,omitempty"` // Optional parent of crumb/reviews.
	MaxMiB   int64       `json:"limit_mib"`      // Maximum size of each managed directory.
	settings destination // Settings file and version at the start of the command.
}

// userDirs keeps the same paths even when an agent filters XDG environment variables.
func userDirs() (config, cache string, err error) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		config, err = os.UserConfigDir()
		if err == nil {
			cache, err = os.UserCacheDir()
		}
		return
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config"), filepath.Join(home, ".cache"), err
}

// loadPolicy reads shared settings without creating a cache or consulting project configuration.
func loadPolicy() (cachePolicy, error) {
	p := cachePolicy{MaxMiB: defaultCacheMiB}
	config, _, err := userDirs()
	if err != nil || !filepath.IsAbs(config) {
		return p, errors.New("cannot locate the user configuration directory")
	}
	p.settings.output = filepath.Join(config, "crumb", "cache.json")
	p.settings.before, err = outputInfo(p.settings.output)
	if err != nil || p.settings.before == nil {
		return p, err
	}
	data, err := os.ReadFile(p.settings.output)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	if p.MaxMiB < 1 || p.MaxMiB >= 1<<43 {
		return p, errors.New("invalid cache limit")
	}
	return p, nil
}

// directory resolves the managed directory without creating it or following a CRUMB symlink.
func (p cachePolicy) directory() (string, error) {
	base := p.Base
	if base == "" {
		_, base, _ = userDirs()
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("the cache requires an absolute directory")
	}
	parent := filepath.Join(base, "crumb")
	dir := filepath.Join(parent, "reviews")
	for _, path := range []string{parent, dir} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("expected a real directory at %s", path)
		}
	}
	return dir, nil
}

// reviewCache creates a private review directory only when automatic caching is enabled.
func reviewCache() (string, error) {
	p, err := loadPolicy()
	if err != nil || p.Disabled {
		return "", err
	}
	dir, err := p.directory()
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0700)
}

// configure validates one change before atomically saving the user's preferences.
func (p *cachePolicy) configure(ctx context.Context, args []string) (string, error) {
	action := "status"
	switch {
	case len(args) == 0:
		return action, nil
	case len(args) == 1 && slices.Contains([]string{"status", "clear", "prune"}, args[0]):
		return args[0], nil
	case len(args) == 1 && slices.Contains([]string{"enable", "disable"}, args[0]):
		p.Disabled = args[0] == "disable"
	case len(args) == 2:
		var err error
		action, err = p.setOption(args[0], args[1])
		if err != nil {
			return "", err
		}
	default:
		return "", errors.New("usage: " + cacheUsage)
	}
	if err := os.MkdirAll(filepath.Dir(p.settings.output), 0700); err != nil {
		return "", err
	}
	return action, p.settings.publish(ctx, func(f *os.File) error { return json.NewEncoder(f).Encode(p) })
}

// setOption selects a cache base or requests pruning to a new size limit.
func (p *cachePolicy) setOption(name, value string) (string, error) {
	switch name {
	case "limit":
		n, err := strconv.ParseInt(value, 10, 64-20)
		if err != nil || n < 1 {
			return "", errors.New("choose a positive cache size in MiB")
		}
		p.MaxMiB = n
		return "prune", nil
	case "dir":
		p.Base = ""
		if value != "default" {
			if !filepath.IsAbs(value) {
				return "", errors.New("choose an absolute directory or default")
			}
			p.Base = filepath.Clean(value)
		}
		_, err := p.directory()
		return "status", err
	}
	return "", errors.New("usage: " + cacheUsage)
}

// runCache reports or cleans the user cache and this checkout's shared pages.
func runCache(ctx context.Context, args []string, out io.Writer) error {
	p, err := loadPolicy()
	if err != nil {
		return err
	}
	action, err := p.configure(ctx, args)
	if err != nil {
		return err
	}
	dir, err := p.directory()
	if err != nil {
		return err
	}
	state := "enabled"
	if p.Disabled {
		state = "disabled"
	}
	if _, err := fmt.Fprintf(out, "Review cache %s, %d MiB per directory, %d days per file\nSettings %s\n",
		state, p.MaxMiB, int(reviewLifetime.Hours()/24), p.settings.output); err != nil {
		return err
	}
	if err := p.clean(dir, true, action, out); err != nil {
		return err
	}
	root, _ := worktree(ctx)
	if pages := pageDirectory(root); realDir(pages) {
		return p.clean(pages, false, action, out)
	}
	return nil
}

// pruneAfterSave runs under the writer's lock and preserves the new review and its source.
func pruneAfterSave(path string, keep ...string) {
	p, err := loadPolicy()
	if err != nil || p.Disabled {
		return
	}
	cache, err := p.directory()
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	_ = p.manage(dir, dir == cache, "prune", io.Discard, append(keep, path)...)
}

// cacheFiles lists only ordinary CRUMB files in the selected directory, oldest first.
func cacheFiles(dir string, patches bool) ([]os.FileInfo, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var files []os.FileInfo
	var size int64
	for _, entry := range entries {
		name := entry.Name()
		if !cachedPage.MatchString(name) && !(patches && cachedPatch.MatchString(name)) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, 0, err
		}
		if info.Mode().IsRegular() {
			files = append(files, info)
			size += info.Size()
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	return files, size, nil
}

// clean serializes manual cache operations with all writers.
func (p cachePolicy) clean(dir string, patches bool, action string, out io.Writer) error {
	if !realDir(dir) {
		_, err := fmt.Fprintf(out, "%s  0 files, 0 B\n", dir)
		return err
	}
	if action == "status" {
		return p.manage(dir, patches, action, out)
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	return p.manage(dir, patches, action, out)
}

// manage evicts expired or excess files under the directory lock and reports disk usage.
func (p cachePolicy) manage(dir string, patches bool, action string, out io.Writer, keep ...string) error {
	files, size, err := cacheFiles(dir, patches)
	if err != nil {
		return err
	}
	count := len(files)
	cutoff := time.Now().Add(-reviewLifetime)
	for _, file := range files {
		if action == "status" || action != "clear" && size <= p.MaxMiB<<20 && !file.ModTime().Before(cutoff) {
			break
		}
		path := filepath.Join(dir, file.Name())
		if slices.Contains(keep, path) {
			continue
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		count--
		size -= file.Size()
	}
	_, err = fmt.Fprintf(out, "%s  %d %s, %d B\n", dir, count, review.Plural(count, "file", "files"), size)
	return err
}
