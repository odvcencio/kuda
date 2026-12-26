package sci

import "testing"

func BenchmarkSGEMM256_Bridge(b *testing.B) {
	benchSGEMM256(b, false)
}

func BenchmarkSGEMM256_PureGo(b *testing.B) {
	benchSGEMM256(b, true)
}

func benchSGEMM256(b *testing.B, pureGo bool) {
	const n = 256
	arena := NewArena(4 * 1024 * 1024)
	rng := NewPhilox4x32(1)
	a := make([]float32, n*n)
	bm := make([]float32, n*n)
	c := make([]float32, n*n)
	rng.FillUniformF32(a)
	rng.FillUniformF32(bm)
	flops := 2.0 * float64(n) * float64(n) * float64(n)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			_ = SGEMMPureGo(false, false, n, n, n, 1, a, n, bm, n, 0, c, n, arena)
		} else {
			_ = SGEMM(false, false, n, n, n, 1, a, n, bm, n, 0, c, n, arena)
		}
	}
	elapsed := b.Elapsed().Seconds()
	if elapsed > 0 {
		b.ReportMetric(flops*float64(b.N)/elapsed/1e9, "GFLOP/s")
	}
}

func BenchmarkDGEMM128_Bridge(b *testing.B) {
	benchDGEMM128(b, false)
}

func BenchmarkDGEMM128_PureGo(b *testing.B) {
	benchDGEMM128(b, true)
}

func benchDGEMM128(b *testing.B, pureGo bool) {
	const n = 128
	arena := NewArena(4 * 1024 * 1024)
	rng := NewPhilox4x32(2)
	a := make([]float64, n*n)
	bm := make([]float64, n*n)
	c := make([]float64, n*n)
	for i := range a {
		a[i] = rng.Float64()
		bm[i] = rng.Float64()
	}
	flops := 2.0 * float64(n) * float64(n) * float64(n)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			_ = DGEMMPureGo(false, false, n, n, n, 1, a, n, bm, n, 0, c, n, arena)
		} else {
			_ = DGEMM(false, false, n, n, n, 1, a, n, bm, n, 0, c, n, arena)
		}
	}
	elapsed := b.Elapsed().Seconds()
	if elapsed > 0 {
		b.ReportMetric(flops*float64(b.N)/elapsed/1e9, "GFLOP/s")
	}
}

func BenchmarkQ8_0MatVec4096x1024_Bridge(b *testing.B) {
	benchQ8MatVec(b, false)
}

func BenchmarkQ8_0MatVec4096x1024_PureGo(b *testing.B) {
	benchQ8MatVec(b, true)
}

func benchQ8MatVec(b *testing.B, pureGo bool) {
	const rows, cols = 4096, 1024
	arena := NewArena(8 * 1024 * 1024)
	rng := NewPhilox4x32(3)
	wFP32 := make([]float32, rows*cols)
	x := make([]float32, cols)
	y := make([]float32, rows)
	rng.FillNormalF32(wFP32)
	rng.FillNormalF32(x)
	qw, err := QuantizeQ8_0(wFP32, rows, cols, arena)
	if err != nil {
		b.Fatal(err)
	}
	traffic := float64(qw.MatVecTrafficBytes())
	flops := 2.0 * float64(rows) * float64(cols)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			_ = Q8_0MatVecPureGo(y, qw, x)
		} else {
			_ = Q8_0MatVec(y, qw, x)
		}
	}
	elapsed := b.Elapsed().Seconds()
	if elapsed > 0 {
		b.ReportMetric(traffic*float64(b.N)/elapsed/1e9, "GB/s")
		b.ReportMetric(flops*float64(b.N)/elapsed/1e9, "GFLOP/s")
	}
}

func BenchmarkFFT4096_Bridge(b *testing.B) {
	benchFFT4096(b, false)
}

func BenchmarkFFT4096_PureGo(b *testing.B) {
	benchFFT4096(b, true)
}

func benchFFT4096(b *testing.B, pureGo bool) {
	const n = 4096
	arena := NewArena(1024 * 1024)
	plan, err := NewFFTPlanC128(n, arena)
	if err != nil {
		b.Fatal(err)
	}
	rng := NewPhilox4x32(4)
	re := make([]float64, n)
	im := make([]float64, n)
	for i := 0; i < n; i++ {
		re[i] = rng.Float64()
		im[i] = rng.Float64()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			_ = FFT128PureGo(plan, re, im, false)
		} else {
			_ = FFT128(plan, re, im, false)
		}
	}
}

func BenchmarkCholesky128_Bridge(b *testing.B) {
	benchCholesky128(b, false)
}

func BenchmarkCholesky128_PureGo(b *testing.B) {
	benchCholesky128(b, true)
}

func benchCholesky128(b *testing.B, pureGo bool) {
	const n = 128
	rng := NewPhilox4x32(5)
	g := make([]float64, n*n)
	for i := range g {
		g[i] = rng.Float64()*2 - 1
	}
	aOrig := make([]float64, n*n)
	bOrig := make([]float64, n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			var s float64
			for k := 0; k < n; k++ {
				s += g[i*n+k] * g[j*n+k]
			}
			if i == j {
				s += float64(n) * 0.5
			}
			aOrig[i*n+j] = s
		}
		bOrig[i] = rng.Float64()
	}
	aBuf := make([]float64, n*n)
	bBuf := make([]float64, n)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(aBuf, aOrig)
		copy(bBuf, bOrig)
		if pureGo {
			_ = CholeskyFactorizePureGo(aBuf, n, LayoutRowMajor)
			_ = CholeskySolvePureGo(aBuf, bBuf, n, LayoutRowMajor)
		} else {
			_ = CholeskyFactorize(aBuf, n, LayoutRowMajor)
			_ = CholeskySolve(aBuf, bBuf, n, LayoutRowMajor)
		}
	}
}

func BenchmarkPhilox16K_Bridge(b *testing.B) {
	benchPhilox16K(b, false)
}

func BenchmarkPhilox16K_PureGo(b *testing.B) {
	benchPhilox16K(b, true)
}

func benchPhilox16K(b *testing.B, pureGo bool) {
	p := NewPhilox4x32(6)
	dst := make([]uint32, 16384)
	bytesPerOp := float64(len(dst) * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			p.FillUint32PureGo(dst)
		} else {
			p.FillUint32(dst)
		}
	}
	elapsed := b.Elapsed().Seconds()
	if elapsed > 0 {
		b.ReportMetric(bytesPerOp*float64(b.N)/elapsed/1e9, "GB/s")
	}
}

func BenchmarkMLP2Autodiff_Bridge(b *testing.B) {
	benchMLP2Autodiff(b, false)
}

func BenchmarkMLP2Autodiff_PureGo(b *testing.B) {
	benchMLP2Autodiff(b, true)
}

func benchMLP2Autodiff(b *testing.B, pureGo bool) {
	const (
		B    = 16
		Din  = 32
		H    = 64
		Dout = 8
	)
	arena := NewArena(1024 * 1024)
	rng := NewPhilox4x32(7)
	p := MLP2Params{
		Din: Din, H: H, Dout: Dout,
		W1: make([]float64, H*Din),
		B1: make([]float64, H),
		W2: make([]float64, Dout*H),
		B2: make([]float64, Dout),
	}
	g := MLP2Grads{
		DW1: make([]float64, H*Din),
		DB1: make([]float64, H),
		DW2: make([]float64, Dout*H),
		DB2: make([]float64, Dout),
	}
	x := make([]float64, B*Din)
	target := make([]float64, B*Dout)
	for i := range x {
		x[i] = rng.Float64() - 0.5
	}
	for i := range target {
		target[i] = rng.Float64() - 0.5
	}
	for i := range p.W1 {
		p.W1[i] = (rng.Float64() - 0.5) * 0.1
	}
	for i := range p.W2 {
		p.W2[i] = (rng.Float64() - 0.5) * 0.1
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if pureGo {
			_, _ = MLP2ForwardBackwardPureGo(p, g, B, x, target, arena)
		} else {
			_, _ = MLP2ForwardBackward(p, g, B, x, target, arena)
		}
	}
}

func BenchmarkDualRosenbrock32(b *testing.B) {
	const n = 32
	x := make([]float64, n)
	g := make([]float64, n)
	for i := range x {
		x[i] = -0.8 + 0.07*float64(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DualRosenbrockGrad(x, g)
	}
}

func BenchmarkTapeRosenbrock32(b *testing.B) {
	const n = 32
	arena := NewArena(256 * 1024)
	tape, err := NewTape(arena, 4096)
	if err != nil {
		b.Fatal(err)
	}
	x := make([]float64, n)
	g := make([]float64, n)
	for i := range x {
		x[i] = -0.8 + 0.07*float64(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = TapeRosenbrockGrad(tape, x, g)
	}
}
