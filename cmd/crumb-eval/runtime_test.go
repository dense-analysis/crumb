package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestRuntimeLibraryIntegrity checks that only the intended and verified library can be installed.
func TestRuntimeLibraryIntegrity(t *testing.T) {
	for _, ext := range []string{".tgz", ".zip"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			data := []byte("verified library")
			release := runtimeRelease{
				archive: modelAsset{name: "runtime" + ext},
				library: modelAsset{"native", int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))},
			}
			path := filepath.Join(dir, release.library.name)
			createRuntimeArchive(t, dir, ext, data)
			if err := release.unpack(dir, path); err != nil {
				t.Fatal(err)
			}
			createRuntimeArchive(t, dir, ext, []byte("tampered library"))
			if err := release.unpack(dir, path); err == nil {
				t.Fatal("accepted a modified library")
			}
			if ok, err := release.library.verified(path); err != nil || !ok {
				t.Fatalf("lost verified library after a failed update: %v", err)
			}
		})
	}
}

// createRuntimeArchive puts a decoy before the intended library in a local release archive.
func createRuntimeArchive(t *testing.T, dir, ext string, data []byte) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, "runtime"+ext))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	names := []string{"unrelated/lib/native", "runtime/lib/native"}
	if ext == ".zip" {
		w := zip.NewWriter(f)
		for _, name := range names {
			entry, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write(memberBytes(name, data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	writeRuntimeTar(t, f, names, data)
}

// memberBytes makes a wrong archive member distinguishable even when the filename matches.
func memberBytes(name string, data []byte) []byte {
	if name == "runtime/lib/native" {
		return data
	}
	return []byte("decoy")
}

// writeRuntimeTar writes the Unix release layout using synthetic library bytes.
func writeRuntimeTar(t *testing.T, f *os.File, names []string, data []byte) {
	t.Helper()
	gz := gzip.NewWriter(f)
	w := tar.NewWriter(gz)
	for _, name := range names {
		content := memberBytes(name, data)
		if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}
