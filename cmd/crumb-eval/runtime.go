package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	runtimeVersion = "1.32.0"
	runtimeBase    = "https://github.com/microsoft/onnxruntime/releases/download/v" + runtimeVersion
)

// runtimeRelease pins both the official CPU archive and the one library loaded from it.
type runtimeRelease struct {
	archive modelAsset // Release download verified before unpacking.
	library modelAsset // Shared object verified before every load.
}

var cpuReleases = map[string]runtimeRelease{
	"linux/amd64": {
		archive: modelAsset{
			"onnxruntime-linux-x64-1.32.0.tgz", 13425244,
			"bb169b7e374731730d2ae406fb39de7be4b315f413a9132efe896261c31bb503",
		},
		library: modelAsset{
			"libonnxruntime.so.1.32.0", 34824680,
			"4213d6d8c42ac4754865849cb139d31fc39127db6a326babf90bbc81a6eb52fc",
		},
	},
	"linux/arm64": {
		archive: modelAsset{
			"onnxruntime-linux-aarch64-1.32.0.tgz", 11167120,
			"81a46251dd90da4122f4b9ceb4433f836fbc79ee1eddffca7c09033af81a1939",
		},
		library: modelAsset{
			"libonnxruntime.so.1.32.0", 27165936,
			"fd1db07c49cb1ad11370ef4393a405eef959fa9622fb5b2880f85d025757e719",
		},
	},
	"darwin/arm64": {
		archive: modelAsset{
			"onnxruntime-osx-arm64-1.32.0.tgz", 38721388,
			"8ddca23f532b9d4fbb279ba9b08dab6c0ac94fdc9aec2eb44a1db7049216c043",
		},
		library: modelAsset{
			"libonnxruntime.1.32.0.dylib", 47589736,
			"51c5a25a3dfafd74f62f403e6e0dc7881d97c0e627c703a4d9548c5677abc8fd",
		},
	},
	"windows/amd64": {
		archive: modelAsset{
			"onnxruntime-win-x64-1.32.0.zip", 96945131,
			"aaa1d04fcf86bd31e84b90bc0cbde80e632bd0720dcc5d8ba05c4fe45c09d127",
		},
		library: modelAsset{
			"onnxruntime.dll", 20602168,
			"348c3d29d6995eee37e3451825eaddb7ea7400be3afda6ca2286b12bc775f042",
		},
	},
	"windows/arm64": {
		archive: modelAsset{
			"onnxruntime-win-arm64-1.32.0.zip", 97544700,
			"5eacf4eb3bee0cc99e280ddef563c90c561de61b1e08809fe648922326e3ce50",
		},
		library: modelAsset{
			"onnxruntime.dll", 19053920,
			"d9db6113549a3bd1eae55dbcb96bd95ee1f35c2823f39a42972664abab6517d2",
		},
	},
}

// runtimeLibrary returns the verified absolute path of the platform's native CPU library.
func runtimeLibrary(ctx context.Context, dir string) (string, error) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	release, ok := cpuReleases[platform]
	if !ok {
		return "", fmt.Errorf("no pinned ONNX Runtime CPU release for %s", platform)
	}
	path := filepath.Join(dir, release.library.name)
	if ok, err := release.library.verified(path); err != nil || ok {
		return path, err
	}
	tmp, err := os.MkdirTemp(dir, ".runtime-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := release.archive.load(ctx, tmp, runtimeBase); err != nil {
		return "", err
	}
	return path, release.unpack(tmp, path)
}

// unpack checks the selected library before publishing it at a fixed cache path.
func (r runtimeRelease) unpack(dir, dest string) error {
	name := r.archive.name
	member := strings.TrimSuffix(name, filepath.Ext(name)) + "/lib/" + r.library.name
	archive := filepath.Join(dir, name)
	if strings.HasSuffix(name, ".zip") {
		f, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		file, err := f.Open(member)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		return r.library.save(dest, file)
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()
	reader := tar.NewReader(gz)
	for {
		h, err := reader.Next()
		if err != nil {
			return fmt.Errorf("find %s in %s: %w", member, name, err)
		}
		if h.Name == member && h.Typeflag == tar.TypeReg {
			return r.library.save(dest, reader)
		}
	}
}
