package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	bin "encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

const (
	dimensions       = 768
	embeddingVariant = "onnxruntime-" + runtimeVersion + "-int8-channel-cls-v2"
	embeddingVersion = embeddingModel + "@" + embeddingRevision + "/" + embeddingVariant
)

// encoder owns the tokenizer and native CPU session for one evaluation.
type encoder interface {
	encode(context.Context, string) ([]float32, error)
	close()
}

// embeddings serves verified vectors from disk and starts a local encoder on the first miss.
type embeddings struct {
	dir        string               // Cache directory scoped to the model revision and inference settings.
	session    encoder              // One lazy CPU session shared by the serial evaluation matrix.
	references map[string][]float32 // Read-only vectors keyed by exact reference text for this run.
}

// newEmbeddings prepares private model and vector directories in the OS user cache.
func newEmbeddings() (*embeddings, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "crumb", "embeddings", embeddingModel, embeddingRevision, embeddingVariant)
	if err := os.MkdirAll(filepath.Join(dir, "vectors"), 0700); err != nil {
		return nil, err
	}
	return &embeddings{dir: dir}, nil
}

// prepare loads distinct reference embeddings before generation and retains them across trials.
func (m *embeddings) prepare(ctx context.Context, cases []testCase) error {
	m.references = make(map[string][]float32)
	for _, tc := range cases {
		for _, ref := range tc.references {
			v, err := m.vector(ctx, ref.want)
			if err != nil {
				return err
			}
			m.references[ref.want] = v
		}
	}
	return nil
}

// entry binds the exact summary bytes and encoder version to a private cache path.
func (m *embeddings) entry(text string) (string, [sha256.Size]byte) {
	key := sha256.Sum256([]byte(embeddingVersion + "\x00" + text))
	return filepath.Join(m.dir, "vectors", fmt.Sprintf("%x", key)), key
}

// vector reuses a prepared reference or disk entry and atomically saves new embeddings.
func (m *embeddings) vector(ctx context.Context, text string) ([]float32, error) {
	if v := m.references[text]; v != nil {
		return v, nil
	}
	path, key := m.entry(text)
	if v, err := cachedVector(path, key); err != nil || v != nil {
		return v, err
	}
	if m.session == nil {
		if err := m.start(ctx); err != nil {
			return nil, err
		}
	}
	v, err := m.infer(ctx, text)
	if err != nil {
		m.close()
		return nil, err
	}
	return v, saveVector(path, key, v)
}

// infer encodes one summary through the active session and validates its CLS embedding.
func (m *embeddings) infer(ctx context.Context, text string) ([]float32, error) {
	v, err := m.session.encode(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("ONNX inference failed: %w", err)
	}
	if len(v) != dimensions {
		return nil, fmt.Errorf("expected %d embedding dimensions, got %d", dimensions, len(v))
	}
	if _, err := cosine(v, v); err != nil {
		return nil, err
	}
	return v, nil
}

// cachedVector discards truncated or corrupt entries, including vectors filed under the wrong key.
func cachedVector(path string, key [sha256.Size]byte) ([]float32, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	const vectorSize = dimensions * 4
	const recordSize = vectorSize + sha256.Size

	// Reserve a prefix for the key and read one extra byte to detect oversized entries.
	var buf [sha256.Size + recordSize + 1]byte
	record := buf[sha256.Size:]
	n, err := file.ReadAt(record, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if n != recordSize {
		return nil, nil
	}
	copy(buf[:], key[:])
	sum := sha256.Sum256(buf[:sha256.Size+vectorSize])
	if !bytes.Equal(record[vectorSize:recordSize], sum[:]) {
		return nil, nil
	}
	v := make([]float32, dimensions)
	for i := range v {
		v[i] = math.Float32frombits(bin.LittleEndian.Uint32(record[4*i:]))
	}
	return v, nil
}

// saveVector stores only the binary embedding and a checksum bound to the summary key.
func saveVector(path string, key [sha256.Size]byte, v []float32) error {
	return install(path, func(w io.Writer) error {
		hash := sha256.New()
		hash.Write(key[:])
		if err := bin.Write(io.MultiWriter(w, hash), bin.LittleEndian, v); err != nil {
			return err
		}
		_, err := w.Write(hash.Sum(nil))
		return err
	})
}

// close releases the native model if the evaluation needed any uncached embeddings.
func (m *embeddings) close() {
	if m.session != nil {
		m.session.close()
		m.session = nil
	}
}
