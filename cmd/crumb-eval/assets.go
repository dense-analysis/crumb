package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/dense-analysis/crumb/cmd/crumb-eval/internal/quantize"
)

const (
	embeddingModel    = "redis/langcache-embed-v2"
	embeddingRevision = "c6c325ba8ccb6044172c97d4ba33e7e96c33f8e5"
	modelBase         = "https://huggingface.co/" + embeddingModel + "/resolve/" + embeddingRevision
	tokenizerSHA256   = "bb637767e8dfb8044597df6c58243bff2e592ae9e3b310c0bbdb8591f6ac543d"
	weightsSHA256     = "24c1d8324b3032b8395499a8b131905768ed60be9abe3f8d2be4de1ddec32800"
	int8SHA256        = "ce50e3a976b83a9b6759b7375f1973a51035434898fb396e8587d64c0292875e"
)

// modelAsset pins a model file to its expected size and digest.
type modelAsset struct {
	name   string // Relative path in the model repository.
	size   int64  // Exact file size in bytes.
	digest string // Expected SHA-256 of the file contents.
}

var tokenizer = modelAsset{
	name:   "tokenizer.json",
	size:   3583486,
	digest: tokenizerSHA256,
}

var weights = modelAsset{
	name:   "onnx/model.onnx",
	size:   596472567,
	digest: weightsSHA256,
}

// int8Model identifies the exact graph built by the local quantizer.
var int8Model = modelAsset{
	name:   "int8.onnx",
	size:   150250534,
	digest: int8SHA256,
}

// verified reports whether a regular cache file matches the expected model bytes.
func (a modelAsset) verified(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("expected a regular model file at %s", path)
	}
	if info.Size() != a.size {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return false, err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)) == a.digest, nil
}

// load reuses a verified asset or streams a replacement to a private temporary file.
func (a modelAsset) load(ctx context.Context, dir, base string) error {
	path := filepath.Join(dir, filepath.Base(a.name))
	if ok, err := a.verified(path); err != nil || ok {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+a.name, nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 15 * time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", a.name, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", a.name, res.StatusCode)
	}
	return a.save(path, res.Body)
}

// save installs a cache entry only after its length and SHA-256 match the pinned asset.
func (a modelAsset) save(path string, source io.Reader) error {
	return install(path, func(w io.Writer) error {
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(source, a.size+1))
		if err != nil {
			return err
		}
		if n != a.size || fmt.Sprintf("%x", hash.Sum(nil)) != a.digest {
			return fmt.Errorf("invalid size or SHA-256 for %s", a.name)
		}
		return nil
	})
}

// install publishes a private cache entry atomically after a successful write.
func install(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = write(tmp)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// prepareGraph verifies the INT8 graph or rebuilds it privately from the pinned ONNX export.
func (m *embeddings) prepareGraph(ctx context.Context) error {
	path := filepath.Join(m.dir, int8Model.name)
	if ok, err := int8Model.verified(path); err != nil || ok {
		return err
	}
	dir, err := os.MkdirTemp(m.dir, ".quantize-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := weights.load(ctx, dir, modelBase); err != nil {
		return err
	}
	tmp := filepath.Join(dir, int8Model.name)
	source := filepath.Join(dir, filepath.Base(weights.name))
	if err := quantize.Convert(ctx, source, tmp); err != nil {
		return fmt.Errorf("quantize ONNX graph: %w", err)
	}
	if ok, err := int8Model.verified(tmp); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("unexpected ONNX INT8 graph size or SHA-256")
	}
	return os.Rename(tmp, path)
}
