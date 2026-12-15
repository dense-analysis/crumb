package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// viewInput names a review without bringing its contents into the conversation.
type viewInput struct {
	Path string `json:"path"` // Absolute or relative to the host.
}

// view replaces the last viewer only after the new snapshot is ready.
func (s *pluginSession) view(ctx context.Context, input viewInput) (string, error) {
	if !strings.HasSuffix(input.Path, ".crumb.diff") {
		return "", errors.New("choose a .crumb.diff file")
	}
	info, err := os.Lstat(input.Path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("choose a regular review file")
	}
	file, err := os.Open(input.Path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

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

// closeViewer waits for the local process to exit before the plugin disconnects.
func (s *pluginSession) closeViewer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopViewer != nil {
		s.stopViewer()
		s.stopViewer = nil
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
