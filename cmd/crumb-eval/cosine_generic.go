//go:build !goexperiment.simd || (!amd64 && !arm64)

package main

// cosineProducts uses scalar arithmetic on targets without the SIMD implementation.
func cosineProducts(a, b []float32) (float64, float64, float64) {
	return scalarProducts(a, b)
}
