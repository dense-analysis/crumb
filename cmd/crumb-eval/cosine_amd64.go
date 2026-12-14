//go:build goexperiment.simd

package main

import "simd/archsimd"

// cosineProducts accumulates four components at a time in float64 to preserve the full float32 range.
func cosineProducts(a, b []float32) (float64, float64, float64) {
	if !archsimd.X86.AVX2() || len(a) != dimensions || len(b) != dimensions {
		return scalarProducts(a, b)
	}
	var dot, aa, bb archsimd.Float64x4
	for i := 0; i < dimensions; i += 4 {
		x := archsimd.LoadFloat32x4(a[i : i+4]).ConvertToFloat64()
		y := archsimd.LoadFloat32x4(b[i : i+4]).ConvertToFloat64()
		dot = dot.Add(x.Mul(y))
		aa = aa.Add(x.Mul(x))
		bb = bb.Add(y.Mul(y))
	}
	var products, squaresA, squaresB [4]float64
	dot.StoreArray(&products)
	aa.StoreArray(&squaresA)
	bb.StoreArray(&squaresB)
	// Avoid the AVX-to-SSE transition penalty in the scalar reduction and subsequent cache reads.
	archsimd.ClearAVXUpperBits()
	return sumLanes(products), sumLanes(squaresA), sumLanes(squaresB)
}

// sumLanes combines the four partial sums in pairs to limit rounding error.
func sumLanes(sums [4]float64) float64 {
	return (sums[0] + sums[1]) + (sums[2] + sums[3])
}
