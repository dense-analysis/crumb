package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// fileID uses the creation time because Windows resolves file indices lazily by path.
func fileID(info os.FileInfo) string {
	return fmt.Sprint(info.Sys().(*syscall.Win32FileAttributeData).CreationTime)
}

// lockDirectory opens a shared lock path exclusively and removes it even on process exit.
func lockDirectory(dir string) (*os.File, error) {
	path := filepath.Join(dir, ".crumb.lock")
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const deleteOnClose = 0x04000000
	until := time.Now().Add(5 * time.Second)
	for {
		h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.CREATE_NEW, deleteOnClose, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
		if !os.IsExist(err) || time.Now().After(until) {
			return nil, &os.PathError{Op: "lock", Path: path, Err: err}
		}
		time.Sleep(10 * time.Millisecond)
	}
}
