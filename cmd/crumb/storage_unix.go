//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

// fileID identifies the Git directory or worktree pointer across ordinary commits.
func fileID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprint(stat.Dev, stat.Ino)
}

// lockDirectory serializes short publication and pruning operations until the handle closes.
func lockDirectory(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
