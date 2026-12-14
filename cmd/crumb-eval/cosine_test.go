package main

import (
	"math"
	"testing"
)

// cosineInputs returns dense signed vectors at the model's embedding width.
func cosineInputs() ([]float32, []float32) {
	a := make([]float32, dimensions)
	b := make([]float32, dimensions)
	for i := range a {
		a[i] = float32(math.Sin(float64(i) * 0.3))
		b[i] = float32(math.Cos(float64(i) * 0.8))
	}
	return a, b
}

// TestCosineProducts compares the selected implementation with scalar accumulation at several widths.
func TestCosineProducts(t *testing.T) {
	a, b := cosineInputs()
	for _, n := range []int{2, 4, 7, 16, dimensions - 1, dimensions} {
		for _, y := range [][]float32{a[:n], b[:n]} {
			dot, aa, bb := scalarProducts(a[:n], y)
			want := dot / (math.Sqrt(aa) * math.Sqrt(bb))
			got, err := cosine(a[:n], y)
			if err != nil || math.IsNaN(got) || math.Abs(got-want) > 1e-13 {
				t.Errorf("width %d: got %.17g, %v, want %.17g", n, got, err, want)
			}
		}
	}
}

// TestCosineRange checks extreme, zero and non-finite components in every SIMD lane.
func TestCosineRange(t *testing.T) {
	a := make([]float32, dimensions)
	b := make([]float32, dimensions)
	for i := dimensions - 4; i < dimensions; i++ {
		a[i] = math.MaxFloat32
		b[i] = -math.SmallestNonzeroFloat32
		if got, err := cosine(a, b); err != nil || got != -1 {
			t.Fatalf("component %d lost range: %g, %v", i, got, err)
		}
		for _, bad := range []float32{0, float32(math.NaN()), float32(math.Inf(1))} {
			b[i] = bad
			if _, err := cosine(a, b); err == nil {
				t.Errorf("accepted undefined cosine at component %d", i)
			}
		}
		a[i], b[i] = 0, 0
	}
}

// BenchmarkCosine measures one signed similarity calculation without inference or cache access.
func BenchmarkCosine(b *testing.B) {
	x, y := cosineInputs()
	for b.Loop() {
		if _, err := cosine(x, y); err != nil {
			b.Fatal(err)
		}
	}
}
