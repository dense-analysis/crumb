package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVerifiedCache checks first download, offline reuse, corruption recovery and digest failure.
func TestVerifiedCache(t *testing.T) {
	const data = "verified"
	dir := t.TempDir()
	asset := modelAsset{"vocab.txt", int64(len(data)), fmt.Sprintf("%x", sha256.Sum256([]byte(data)))}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/vocab.txt" {
			t.Error("unexpected download URL")
		}
		if calls.Add(1) <= 2 {
			w.Write([]byte(data))
		} else {
			w.Write([]byte("tampered"))
		}
	}))
	defer server.Close()
	check := func(base string) {
		t.Helper()
		if err := asset.load(t.Context(), dir, base); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, asset.name))
		if err != nil || string(got) != data {
			t.Fatalf("load: %q, %v", got, err)
		}
	}
	check(server.URL)
	check("invalid") // A valid cache must work offline.
	if err := os.WriteFile(filepath.Join(dir, asset.name), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	check(server.URL)
	other := t.TempDir()
	if err := asset.load(t.Context(), other, server.URL); err == nil || calls.Load() != 3 {
		t.Fatal("bad digest was accepted or cache was bypassed")
	}
	if _, err := os.Stat(filepath.Join(other, asset.name)); !os.IsNotExist(err) {
		t.Fatal("unverified model was installed")
	}
}

// privateCache isolates each offline test from any real model or user data.
func privateCache(t testing.TB) *embeddings {
	t.Helper()
	m, _ := privateCacheWithRoot(t)
	return m
}

// privateCacheWithRoot returns the isolated embeddings and their temporary home directory.
func privateCacheWithRoot(t testing.TB) (*embeddings, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	m, err := newEmbeddings()
	if err != nil || !strings.HasPrefix(m.dir, dir) {
		t.Fatalf("could not isolate embedding cache: %v", err)
	}
	t.Cleanup(m.close)
	return m, dir
}

// seedVector inserts a known two-axis vector into a test cache without running ONNX.
func seedVector(t testing.TB, m *embeddings, text string, x, y float32) {
	t.Helper()
	v := make([]float32, dimensions)
	v[0], v[1] = x, y
	path, key := m.entry(text)
	if err := saveVector(path, key, v); err != nil {
		t.Fatal(err)
	}
}

// TestVectorCache checks exact recovery of every component across sessions without inference.
func TestVectorCache(t *testing.T) {
	const text = "private summary"
	m := privateCache(t)
	want := make([]float32, dimensions)
	for i := range want {
		want[i] = float32(i-dimensions/2) / 37
	}
	path, key := m.entry(text)
	if err := saveVector(path, key, want); err != nil {
		t.Fatal(err)
	}
	fresh, err := newEmbeddings()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	got, err := fresh.vector(t.Context(), text)
	if err != nil || !slices.Equal(got, want) || fresh.session != nil {
		t.Fatalf("cached embedding did not round-trip exactly: %v", err)
	}
}

// TestVectorCacheIntegrity rejects misfiled, truncated, oversized and corrupt entries.
func TestVectorCacheIntegrity(t *testing.T) {
	const text = "private summary"
	m := privateCache(t)
	seedVector(t, m, text, 3, 4)
	path, key := m.entry(text)
	other, otherKey := m.entry(text + "\n")
	if path == other || strings.Contains(path, text) {
		t.Fatal("cache filename must identify the exact text without revealing it")
	}
	if v, err := cachedVector(path, otherKey); err != nil || v != nil {
		t.Fatal("accepted a vector for another summary")
	}
	assertCacheCorruption(t, path, key)
}

// assertCacheCorruption checks the exact record length as well as the vector checksum.
func assertCacheCorruption(t *testing.T, path string, key [sha256.Size]byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	damaged := filepath.Join(root.Name(), "damaged")
	corrupt := slices.Clone(raw)
	corrupt[0] ^= 1
	for _, data := range [][]byte{nil, raw[:len(raw)-1], append(raw, 0), corrupt} {
		if err := root.WriteFile("damaged", data, 0600); err != nil {
			t.Fatal(err)
		}
		if v, err := cachedVector(damaged, key); err != nil || v != nil {
			t.Fatalf("expected a cache miss for a damaged %d-byte entry, got %v", len(data), err)
		}
	}
}

// TestPreparedReferences checks that trials reuse only the exact references loaded before generation.
func TestPreparedReferences(t *testing.T) {
	const first = "Retry requests."
	const second = first + "\n"
	const answer = "Try again."
	m := privateCache(t)
	seedVector(t, m, first, 1, 0)
	seedVector(t, m, second, 0, 1)
	refs := []reference{{want: first}, {want: second}, {want: first}}
	if err := m.prepare(t.Context(), []testCase{{references: refs}}); err != nil {
		t.Fatal(err)
	}

	// Replace the disk entries so a second read would change the scores.
	seedVector(t, m, first, -1, 0)
	seedVector(t, m, second, 0, -1)
	scores := metrics{embed: m}
	check := func(text string, want float64) {
		t.Helper()
		got, err := scores.similarity(t.Context(), text, answer)
		if err != nil || got != want {
			t.Fatalf("similarity for %q = %v, %v, want %v", text, got, err, want)
		}
	}
	seedVector(t, m, answer, 3, 4)
	check(first, 0.6)
	check(second, 0.8)
	seedVector(t, m, answer, 4, 3)
	check(first, 0.8)
}

// BenchmarkVectorCacheHit measures a complete disk lookup including the key and checksum.
func BenchmarkVectorCacheHit(b *testing.B) {
	const text = "Retry failed requests up to three times, then return the last error."
	m := privateCache(b)
	seedVector(b, m, text, 3, 4)
	ctx := b.Context()
	for b.Loop() {
		if _, err := m.vector(ctx, text); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPreparedSimilarity measures a trial with a prepared reference and a cached answer.
func BenchmarkPreparedSimilarity(b *testing.B) {
	const want = "Retry failed requests up to three times, then return the last error."
	const answer = "Retry a failed request at most three times and return its final error."
	m := privateCache(b)
	seedVector(b, m, want, 1, 0)
	seedVector(b, m, answer, 3, 4)
	ctx := b.Context()
	refs := []reference{{want: want}}
	if err := m.prepare(ctx, []testCase{{references: refs}}); err != nil {
		b.Fatal(err)
	}
	scores := metrics{embed: m}
	for b.Loop() {
		if _, err := scores.similarity(ctx, want, answer); err != nil {
			b.Fatal(err)
		}
	}
}

// TestLangCacheNegation exercises the actual tokenizer, graph and CPU precision settings on demand.
func TestLangCacheNegation(t *testing.T) {
	if os.Getenv("CRUMB_TEST_ONNX") != "1" {
		t.Skip("set CRUMB_TEST_ONNX=1 to run real local inference")
	}
	m, err := newEmbeddings()
	if err != nil {
		t.Fatal(err)
	}
	defer m.close()
	if err := m.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	reference := inferText(t, m, "Retries failed requests.")
	paraphrase := inferText(t, m, "Retries requests that fail.")
	negation := inferText(t, m, "Does not retry failed requests.")
	same, err := cosine(reference, paraphrase)
	if err != nil {
		t.Fatal(err)
	}
	opposite, err := cosine(reference, negation)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("paraphrase %.6f, negation %.6f", same, opposite)
	if same < .75 || same-opposite < .1 {
		t.Fatal("negation lost in the quantized model")
	}
}

// inferText bypasses saved vectors to exercise the local model on every integration test.
func inferText(t *testing.T, m *embeddings, text string) []float32 {
	t.Helper()
	v, err := m.infer(t.Context(), text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
