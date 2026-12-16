package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

// cachedReview treats an inaccessible cache as a miss so output never depends on it.
func (o reviewCommand) cachedReview(ctx context.Context) (destination, review.Review) {
	dir, err := reviewCache()
	if err != nil || dir == "" {
		return destination{}, review.Review{}
	}
	target, err := o.cacheEntry(ctx, dir)
	if err != nil {
		return destination{}, review.Review{}
	}
	previous, err := target.readOutput()
	if err != nil {
		return destination{}, review.Review{}
	}
	return target, previous
}

// cacheEntry keeps file and piped input independent of Git and scopes Git reviews to a checkout and branch.
func (o reviewCommand) cacheEntry(ctx context.Context, dir string) (destination, error) {
	if o.input != "" {
		source, input := "diff", o.input
		if input == "-" {
			source, input = "stdin", "."
		}
		path, err := filepath.Abs(input)
		name := source + "-" + cacheKey(path, o.contextRef) + ".crumb.diff"
		return destination{output: filepath.Join(dir, name), cached: true}, err
	}
	root, err := worktree(ctx)
	if err != nil {
		return destination{}, err
	}
	// Keep moving branches stable, including an unborn HEAD, but isolate detached commits.
	head, err := gitOutput(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		head, err = gitOutput(ctx, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return destination{}, err
		}
	}
	file := func(key string) string {
		return filepath.Join(dir, string(o.source)+"-"+key+".crumb.diff")
	}
	// Keep the checkout hash separate so a later viewer can verify the destination.
	key := checkoutKey(root) + "-" + cacheKey(string(head), o.revision)
	// The original key included the trailing newline from git rev-parse.
	old := cacheKey(filepath.ToSlash(root)+"\n", string(head), o.revision)
	return destination{output: file(key), cached: true, legacy: file(old)}, nil
}

// worktree resolves the checkout root even when the host starts in a subdirectory.
func worktree(ctx context.Context) (string, error) {
	root, err := gitOutput(ctx, "rev-parse", "--show-toplevel")
	return filepath.FromSlash(strings.TrimSuffix(string(root), "\n")), err
}

// cacheKey keeps arbitrary paths and Git expressions out of filenames.
func cacheKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%x", sum[:16])
}

// checkoutKey separates repositories that occupy the same directory at different times.
func checkoutKey(root string) string {
	info, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil {
		return cacheKey(root)
	}
	return cacheKey(root, fileID(info))
}

// pageDirectory returns the shared page location only for ordinary checkouts.
func pageDirectory(root string) string {
	dir := filepath.Join(root, ".git")
	if root == "" || !realDir(dir) {
		return ""
	}
	return filepath.Join(dir, "crumb")
}

// sharedPages allows a cached patch on a shared mount only when its checkout matches.
func sharedPages(ctx context.Context, source, cache string) string {
	cached := filepath.Dir(source) == cache
	if !cached {
		ctx = context.WithValue(ctx, gitDirectory{}, filepath.Dir(source))
	}
	root, err := worktree(ctx)
	if err != nil || cached && !strings.Contains(filepath.Base(source), "-"+checkoutKey(root)+"-") {
		return ""
	}
	dir := pageDirectory(root)
	if dir != "" && (os.Mkdir(dir, 0700) == nil || realDir(dir)) {
		return dir
	}
	return ""
}

// realDir rejects symlinks so a checkout cannot redirect page exports elsewhere.
func realDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
