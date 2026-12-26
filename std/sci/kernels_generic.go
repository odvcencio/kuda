//go:build race || !amd64 || purego

package sci

// BackendMode reports which dual-mode execution backend was selected at compile time.
func BackendMode() string {
	return "purego"
}

func sgemmUK6x16Kernel(k int, ap, bp, c []float32, ldc int) {
	pureGoSGEMMUK6x16(k, ap, bp, c, ldc)
}

func dgemmUK4x8Kernel(k int, ap, bp, c []float64, ldc int) {
	pureGoDGEMMUK4x8(k, ap, bp, c, ldc)
}

func q8Gemv4RowsKernel(y4 []float32, qs4 []int8, sc4 []float32, x []float32, nblocks int) {
	pureGoQ8Gemv4Rows(y4, qs4, sc4, x, nblocks)
}

func dotF64Kernel(a, b []float64, n int) float64 {
	return pureGoDotF64(a, b, n)
}

func axpyF64Kernel(alpha float64, x, y []float64, n int) {
	pureGoAxpyF64(alpha, x, y, n)
}

func fftStageF64Kernel(re, im, twRe, twIm []float64, n, half int) {
	pureGoFFTStageF64(re, im, twRe, twIm, n, half)
}

func philoxFillU32Kernel(out []uint32, nblocks int, c0, c1, c2, c3, k0, k1 uint32) {
	pureGoPhiloxFillU32(out, nblocks, c0, c1, c2, c3, k0, k1)
}
