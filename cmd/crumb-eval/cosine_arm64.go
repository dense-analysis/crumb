//go:build goexperiment.simd

package main

import "simd/archsimd"

// cosineProducts uses two NEON vectors per sum to match the four float64 lanes of the AVX2 calculation.
func cosineProducts(a, b []float32) (float64, float64, float64) {
	if len(a) != dimensions || len(b) != dimensions {
		return scalarProducts(a, b)
	}
	var dotLo, dotHi, aaLo, aaHi, bbLo, bbHi archsimd.Float64x2
	for i := 0; i < dimensions; i += 4 {
		x := archsimd.LoadFloat32x4(a[i : i+4])
		y := archsimd.LoadFloat32x4(b[i : i+4])
		xLo, xHi := x.ConvertLo2ToFloat64(), x.HiToLo().ConvertLo2ToFloat64()
		yLo, yHi := y.ConvertLo2ToFloat64(), y.HiToLo().ConvertLo2ToFloat64()
		dotLo = xLo.MulAdd(yLo, dotLo)
		dotHi = xHi.MulAdd(yHi, dotHi)
		aaLo = xLo.MulAdd(xLo, aaLo)
		aaHi = xHi.MulAdd(xHi, aaHi)
		bbLo = yLo.MulAdd(yLo, bbLo)
		bbHi = yHi.MulAdd(yHi, bbHi)
	}
	return sumLanes(dotLo, dotHi), sumLanes(aaLo, aaHi), sumLanes(bbLo, bbHi)
}

// sumLanes combines adjacent pairs before adding the low and high halves.
func sumLanes(lo, hi archsimd.Float64x2) float64 {
	pairs := lo.ConcatAddPairs(hi)
	return pairs.GetElem(0) + pairs.GetElem(1)
}
