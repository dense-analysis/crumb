package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// viewMode selects a live browser session or a standalone page.
type viewMode string

// resolve selects offline HTML in Docker Sandboxes unless the caller chose a mode.
func (mode viewMode) resolve(runDir string) viewMode {
	if mode != "" {
		return mode
	}
	// Codex can filter SBX_HOST_SESSION_ID out of the MCP server's environment.
	if os.Getenv("SBX_HOST_SESSION_ID") != "" || realDir(filepath.Join(runDir, "sbx", "skills-shared")) {
		return "html"
	}
	if info, err := os.Lstat(filepath.Join(runDir, "sandboxes-dockerd.pid")); err == nil && info.Mode().IsRegular() {
		return "html"
	}
	return "web"
}

// viewInput names a review without bringing its contents into the conversation.
type viewInput struct {
	Path       string   `json:"path"`                 // Absolute or relative to the host.
	Repository string   `json:"repository,omitempty"` // Optional checkout for a cached page.
	Mode       viewMode `json:"mode,omitempty"`       // Optional override for automatic viewer selection.
}

// open returns a regular review file ready to pipe into either viewer mode.
func (input viewInput) open() (*os.File, error) {
	if !filepath.IsAbs(input.Path) {
		input.Path = filepath.Join(input.Repository, input.Path)
	}
	if !strings.HasSuffix(input.Path, ".crumb.diff") {
		return nil, errors.New("choose a .crumb.diff file")
	}
	info, err := os.Lstat(input.Path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("choose a regular review file")
	}
	return os.Open(input.Path)
}

// view exports an offline page or replaces the live viewer once a new one is ready.
func (s *pluginSession) view(ctx context.Context, input viewInput) (string, error) {
	file, err := input.open()
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	switch input.Mode.resolve("/run") {
	case "html":
		return s.exportHTML(context.WithValue(ctx, gitDirectory{}, input.Repository), file)
	case "web":
	default:
		return "", errors.New("choose web or html")
	}
	url, stop, err := startViewer(ctx, s.ctx, file)
	if err != nil {
		return "", err
	}
	if s.stopViewer != nil {
		s.stopViewer()
	}
	s.stopViewer = stop
	return url, nil
}

// exportHTML streams a self-contained viewer to disk without sending the page to the model.
func (s *pluginSession) exportHTML(ctx context.Context, file *os.File) (string, error) {
	source, err := filepath.Abs(file.Name())
	if err != nil {
		return "", err
	}
	if filepath.Dir(source) != s.tempDir {
		if cache, err := reviewCache(); err == nil && cache != "" {
			path, err := cachedHTML(ctx, file, source, cache)
			if err == nil || !storageDenied(err) {
				return path, err
			}
		}
	}
	path, err := s.temporaryFile(".html")
	if err != nil {
		return "", err
	}
	return path, writePage(ctx, file, path, false)
}

// storageDenied reports when another directory may still accept the same review.
func storageDenied(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.ENOSPC)
}

// cachedHTML prefers a shared checkout when the user's cache is enabled.
func cachedHTML(ctx context.Context, file *os.File, source, cache string) (string, error) {
	name := cacheKey(source) + ".html"
	if dir := sharedPages(ctx, source, cache); dir != "" {
		path := filepath.Join(dir, name)
		if err := writePage(ctx, file, path, true); err == nil || !storageDenied(err) {
			return path, err
		}
	}
	path := filepath.Join(cache, name)
	return path, writePage(ctx, file, path, true)
}

// writePage renders the opened snapshot and discards a page if its source changed.
func writePage(ctx context.Context, file *os.File, path string, cached bool) error {
	before, err := outputInfo(path)
	if err != nil {
		return err
	}
	original, err := file.Stat()
	if err != nil {
		return err
	}
	target := destination{output: path, before: before, cached: cached, pageSource: file.Name()}
	err = target.publish(ctx, func(temp *os.File) error {
		if _, err := file.Seek(0, 0); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "crumb-viewer", "-html", "-")
		cmd.Stdin, cmd.Stdout = file, temp
		if err := cmd.Run(); err != nil {
			return err
		}
		if current, err := outputInfo(file.Name()); err != nil || !sameVersion(original, current) {
			return errors.New("review changed during export, reopen the review")
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("export review HTML: %w", err)
	}
	return nil
}

// closeViewer stops the local viewer and removes any session-only reviews on disconnect.
func (s *pluginSession) closeViewer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopViewer != nil {
		s.stopViewer()
		s.stopViewer = nil
	}
	if s.tempDir != "" {
		_ = os.RemoveAll(s.tempDir)
		s.tempDir = ""
	}
}

// startViewer serves the open snapshot until the plugin replaces it or exits.
func startViewer(ctx, lifetime context.Context, file *os.File) (string, func(), error) {
	lifetime, cancel := context.WithCancel(lifetime)
	cmd := exec.CommandContext(lifetime, "crumb-viewer", "-web", "-")
	cmd.Stdin = file
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return "", nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return "", nil, fmt.Errorf("start crumb-viewer: %w", err)
	}

	ready := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		ready <- strings.TrimSpace(line)
		_ = cmd.Wait()
		close(done)
	}()
	stop := func() {
		cancel()
		<-done
	}
	select {
	case line := <-ready:
		url, ok := strings.CutPrefix(line, "CRUMB review at ")
		if ok && strings.HasPrefix(url, "http://127.0.0.1:") {
			return url, stop, nil
		}
		err = errors.New("crumb-viewer could not open this review")
	case <-time.After(30 * time.Second):
		err = errors.New("timed out waiting for crumb-viewer")
	case <-ctx.Done():
		err = ctx.Err()
	}
	stop()
	return "", nil, err
}
