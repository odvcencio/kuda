package sci

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/cmplx"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestViewNDAndTensorOperations(t *testing.T) {
	arena := NewArena(64 * 1024)

	// 1. Row-Major (Base0) vs Column-Major (Fortran Base1)
	rm, err := arena.AllocTensorF64(LayoutRowMajor, Base0, 3, 4)
	if err != nil {
		t.Fatalf("AllocTensorF64 rm: %v", err)
	}
	for i := 0; i < 3; i++ {
		for j := 0; j < 4; j++ {
			rm.Set2D(i, j, float64(i*10+j))
		}
	}
	if got := rm.At2D(2, 3); got != 23 {
		t.Fatalf("RowMajor At2D(2,3) = %v, want 23", got)
	}
	// Switch Base0 -> Base1 in O(1) without copying
	rm1 := rm.WithBase(Base1)
	if got := rm1.At2D(3, 4); got != 23 {
		t.Fatalf("RowMajor Base1 At2D(3,4) = %v, want 23", got)
	}
	if _, err := rm1.At(0, 1); err != ErrIndexOutOfBounds {
		t.Fatalf("expected ErrIndexOutOfBounds for Base1 idx=0, got %v", err)
	}

	// Column-Major Fortran 1-based matrix A(1:3, 1:4)
	ft, err := arena.AllocTensorF64(LayoutColMajor, Base1, 3, 4)
	if err != nil {
		t.Fatalf("AllocTensorF64 fortran: %v", err)
	}
	for j := 1; j <= 4; j++ {
		for i := 1; i <= 3; i++ {
			ft.Set2D(i, j, float64(i*100+j))
		}
	}
	// Verify physical Fortran column-major storage: A(2,1) is at offset 1, A(1,2) is at offset 3
	if ft.Data[1] != 201 || ft.Data[3] != 102 {
		t.Fatalf("Fortran col-major backing mismatch: data[1]=%v data[3]=%v", ft.Data[1], ft.Data[3])
	}

	// 2. O(1) Zero-copy Transpose
	rmT, err := rm.Transpose()
	if err != nil {
		t.Fatalf("Transpose: %v", err)
	}
	if rmT.View.Shape[0] != 4 || rmT.View.Shape[1] != 3 || rmT.View.Layout != LayoutColMajor {
		t.Fatalf("Transpose metadata wrong: %+v", rmT.View)
	}
	for i := 0; i < 3; i++ {
		for j := 0; j < 4; j++ {
			if rmT.At2D(j, i) != rm.At2D(i, j) {
				t.Fatalf("Transpose mismatch at (%d,%d)", j, i)
			}
		}
	}

	// 3. O(1) Zero-copy Slice (respecting Base0 and Base1) + Select
	sl, err := rm.Slice(1, 1, 4, 2) // columns 1, 3
	if err != nil {
		t.Fatalf("Slice Base0: %v", err)
	}
	if sl.View.Shape[0] != 3 || sl.View.Shape[1] != 2 || sl.At2D(2, 0) != 21 || sl.At2D(2, 1) != 23 {
		t.Fatalf("Slice Base0 wrong: shape=%v vals=(%v,%v)", sl.View.Shape[:2], sl.At2D(2, 0), sl.At2D(2, 1))
	}
	// Non-contiguous slice must reject zero-copy Reshape
	if _, err := sl.Reshape(6); err != ErrNonContiguous {
		t.Fatalf("expected ErrNonContiguous on strided slice reshape, got %v", err)
	}

	// Base1 Fortran slice: rows 2..3 (stop=4 half-open in Base1)
	fsl, err := ft.Slice(0, 2, 4, 1)
	if err != nil {
		t.Fatalf("Slice Base1: %v", err)
	}
	if fsl.View.Shape[0] != 2 || fsl.At2D(1, 2) != 202 || fsl.At2D(2, 4) != 304 {
		t.Fatalf("Slice Base1 wrong: (%v, %v)", fsl.At2D(1, 2), fsl.At2D(2, 4))
	}

	row1, err := rm.Select(0, 1)
	if err != nil || row1.View.Rank != 1 || row1.At1D(3) != 13 {
		t.Fatalf("Select failed: err=%v rank=%d val=%v", err, row1.View.Rank, row1.At1D(3))
	}

	// 4. O(1) Zero-copy Reshape (including -1 inference) on both RowMajor & ColMajor
	rs, err := rm.Reshape(2, -1, 3)
	if err != nil {
		t.Fatalf("Reshape rm: %v", err)
	}
	if rs.View.Shape[0] != 2 || rs.View.Shape[1] != 2 || rs.View.Shape[2] != 3 {
		t.Fatalf("Reshape shape mismatch: %v", rs.View.Shape[:3])
	}
	v0, _ := rs.At(1, 1, 2)
	if v0 != 23 {
		t.Fatalf("Reshape(2,2,3) At(1,1,2) = %v, want 23", v0)
	}
	// Transposed view is ColMajor contiguous, so Reshape succeeds in O(1)!
	if _, err := rmT.Reshape(6, 2); err != nil {
		t.Fatalf("expected ColMajor-contiguous transposed Reshape to succeed: %v", err)
	}

	// 5. O(1) Zero-copy BroadcastTo (stride 0)
	vecData := []float64{10, 20, 30, 40}
	vecView, _ := RowMajorView(1, 4)
	vec, _ := NewTensor(vecData, vecView)
	bc, err := vec.BroadcastTo(2, 3, 4)
	if err != nil {
		t.Fatalf("BroadcastTo: %v", err)
	}
	if bc.View.Strides[0] != 0 || bc.View.Strides[1] != 0 || bc.View.Strides[2] != 1 {
		t.Fatalf("Broadcast strides wrong: %v", bc.View.Strides[:3])
	}
	for b := 0; b < 2; b++ {
		for r := 0; r < 3; r++ {
			for c := 0; c < 4; c++ {
				got, err := bc.At(b, r, c)
				if err != nil || got != vecData[c] {
					t.Fatalf("Broadcast At(%d,%d,%d) = %v, want %v (err=%v)", b, r, c, got, vecData[c], err)
				}
			}
		}
	}
	if _, err := vec.BroadcastTo(2, 3, 5); err != ErrBroadcastMismatch {
		t.Fatalf("expected ErrBroadcastMismatch, got %v", err)
	}

	// 6. Permute 3D
	p3, err := rs.Permute(2, 0, 1)
	if err != nil {
		t.Fatalf("Permute: %v", err)
	}
	vp, _ := p3.At(2, 1, 1)
	if vp != 23 {
		t.Fatalf("Permute At(2,1,1) = %v, want 23", vp)
	}

	// 7. Verify 0 heap allocations for Arena + ViewND operations
	if allocs := testing.AllocsPerRun(50, func() {
		mk := arena.Mark()
		v, _ := RowMajorView(4, 8)
		vt, _ := v.Transpose()
		vs, _ := vt.Slice(0, 1, 7, 2)
		vb, _ := v.BroadcastTo(2, 4, 8)
		_, _ = arena.AllocF32Raw(64)
		_ = vs.Offset2D(1, 2) + vb.Offset3D(1, 2, 3)
		arena.Restore(mk)
	}); allocs != 0 {
		t.Fatalf("ViewND + Arena hot path allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestSGEMMAndDGEMMParityAndViews(t *testing.T) {
	arena := NewArena(8 * 1024 * 1024)
	rng := NewPhilox4x32(0x1337C0DE)

	// Edge shapes + production 256x256
	shapes := [][3]int{
		{1, 1, 1},
		{5, 7, 3},
		{6, 16, 1},
		{7, 19, 13},
		{33, 49, 27},
		{64, 64, 64},
		{256, 256, 256},
	}

	for _, sh := range shapes {
		m, n, k := sh[0], sh[1], sh[2]
		a := make([]float32, m*k)
		b := make([]float32, k*n)
		cAsm := make([]float32, m*n)
		cPure := make([]float32, m*n)
		for i := range a {
			a[i] = rng.Float32()*2 - 1
		}
		for i := range b {
			b[i] = rng.Float32()*2 - 1
		}
		for i := range cAsm {
			v := rng.Float32() - 0.5
			cAsm[i], cPure[i] = v, v
		}
		alpha, beta := float32(1.25), float32(0.5)
		if err := SGEMM(false, false, m, n, k, alpha, a, k, b, n, beta, cAsm, n, arena); err != nil {
			t.Fatalf("SGEMM(%v): %v", sh, err)
		}
		if err := SGEMMPureGo(false, false, m, n, k, alpha, a, k, b, n, beta, cPure, n, arena); err != nil {
			t.Fatalf("SGEMMPureGo(%v): %v", sh, err)
		}
		maxDiff := 0.0
		for i := range cAsm {
			d := math.Abs(float64(cAsm[i] - cPure[i]))
			if d > maxDiff {
				maxDiff = d
			}
		}
		if maxDiff > 1e-4 {
			t.Fatalf("SGEMM(%v) asm vs purego maxDiff = %e > 1e-4", sh, maxDiff)
		}
	}

	// Verify all 4 transpose combinations (NN, NT, TN, TT) + RowMajor/ColMajor Fortran views
	m, n, k := 19, 23, 17
	aRM, _ := arena.AllocTensorF64(LayoutRowMajor, Base0, m, k)
	bRM, _ := arena.AllocTensorF64(LayoutRowMajor, Base0, k, n)
	cRM, _ := arena.AllocTensorF64(LayoutRowMajor, Base0, m, n)
	aCM, _ := arena.AllocTensorF64(LayoutColMajor, Base1, m, k) // Fortran 1-based!
	bCM, _ := arena.AllocTensorF64(LayoutColMajor, Base1, k, n)
	cCM, _ := arena.AllocTensorF64(LayoutColMajor, Base1, m, n)
	for i := 0; i < m; i++ {
		for p := 0; p < k; p++ {
			v := rng.Float64()*2 - 1
			aRM.Set2D(i, p, v)
			aCM.Set2D(i+1, p+1, v)
		}
	}
	for p := 0; p < k; p++ {
		for j := 0; j < n; j++ {
			v := rng.Float64()*2 - 1
			bRM.Set2D(p, j, v)
			bCM.Set2D(p+1, j+1, v)
		}
	}
	if err := DGEMMView(1.0, aRM, bRM, 0.0, cRM, arena); err != nil {
		t.Fatalf("DGEMMView RM: %v", err)
	}
	if err := DGEMMView(1.0, aCM, bCM, 0.0, cCM, arena); err != nil {
		t.Fatalf("DGEMMView Fortran CM: %v", err)
	}
	// Check exact match between RowMajor, Fortran ColMajor, and scalar reference
	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			var ref float64
			for p := 0; p < k; p++ {
				ref += aRM.At2D(i, p) * bRM.At2D(p, j)
			}
			if d := math.Abs(cRM.At2D(i, j) - ref); d > 1e-12 {
				t.Fatalf("DGEMMView RM err(%d,%d) = %e", i, j, d)
			}
			if d := math.Abs(cCM.At2D(i+1, j+1) - ref); d > 1e-12 {
				t.Fatalf("DGEMMView Fortran CM err(%d,%d) = %e", i+1, j+1, d)
			}
		}
	}

	// DGEMM 128x128 parity: Asm vs PureGo
	dn := 128
	da := make([]float64, dn*dn)
	db := make([]float64, dn*dn)
	dcAsm := make([]float64, dn*dn)
	dcPure := make([]float64, dn*dn)
	for i := range da {
		da[i] = rng.Float64()*2 - 1
		db[i] = rng.Float64()*2 - 1
	}
	if err := DGEMM(false, true, dn, dn, dn, 1.0, da, dn, db, dn, 0.0, dcAsm, dn, arena); err != nil {
		t.Fatalf("DGEMM 128: %v", err)
	}
	if err := DGEMMPureGo(false, true, dn, dn, dn, 1.0, da, dn, db, dn, 0.0, dcPure, dn, arena); err != nil {
		t.Fatalf("DGEMMPureGo 128: %v", err)
	}
	for i := range dcAsm {
		if d := math.Abs(dcAsm[i] - dcPure[i]); d > 1e-11 {
			t.Fatalf("DGEMM 128 asm vs purego diff[%d] = %e", i, d)
		}
	}

	// Verify 0 heap allocations with Arena
	sa := make([]float32, 64*64)
	sb := make([]float32, 64*64)
	sc := make([]float32, 64*64)
	if allocs := testing.AllocsPerRun(20, func() {
		_ = SGEMM(false, false, 64, 64, 64, 1, sa, 64, sb, 64, 0, sc, 64, arena)
	}); allocs != 0 {
		t.Fatalf("SGEMM with Arena allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestQ8_0QuantizeAndMatVecParity(t *testing.T) {
	arena := NewArena(16 * 1024 * 1024)
	rng := NewPhilox4x32(0x98008800)

	cases := [][2]int{{1, 32}, {13, 96}, {64, 256}, {512, 1024}}
	for _, tc := range cases {
		rows, cols := tc[0], tc[1]
		wFP32 := make([]float32, rows*cols)
		x := make([]float32, cols)
		rng.FillNormalF32(wFP32)
		rng.FillNormalF32(x)

		mk := arena.Mark()
		qw, err := QuantizeQ8_0(wFP32, rows, cols, arena)
		if err != nil {
			t.Fatalf("QuantizeQ8_0(%dx%d): %v", rows, cols, err)
		}
		yAsm := make([]float32, rows)
		yPure := make([]float32, rows)
		if err := Q8_0MatVec(yAsm, qw, x); err != nil {
			t.Fatalf("Q8_0MatVec: %v", err)
		}
		if err := Q8_0MatVecPureGo(yPure, qw, x); err != nil {
			t.Fatalf("Q8_0MatVecPureGo: %v", err)
		}

		// Compute FP32 reference and cosine similarity
		var dotRef, nRef, nQ8 float64
		maxAsmDiff := 0.0
		for r := 0; r < rows; r++ {
			if d := math.Abs(float64(yAsm[r] - yPure[r])); d > maxAsmDiff {
				maxAsmDiff = d
			}
			var ref float64
			for c := 0; c < cols; c++ {
				ref += float64(wFP32[r*cols+c]) * float64(x[c])
			}
			dotRef += ref * float64(yAsm[r])
			nRef += ref * ref
			nQ8 += float64(yAsm[r]) * float64(yAsm[r])
		}
		if maxAsmDiff > 1e-4 {
			t.Fatalf("Q8_0(%dx%d) asm vs purego maxDiff = %e", rows, cols, maxAsmDiff)
		}
		if rows >= 13 {
			cosSim := dotRef / (math.Sqrt(nRef) * math.Sqrt(nQ8))
			if cosSim < 0.9995 {
				t.Fatalf("Q8_0(%dx%d) cosine similarity vs FP32 = %.6f < 0.9995", rows, cols, cosSim)
			}
		}
		arena.Restore(mk)
	}

	// Zero-allocation check on Q8_0MatVec
	rows, cols := 128, 256
	wFP32 := make([]float32, rows*cols)
	x := make([]float32, cols)
	y := make([]float32, rows)
	rng.FillNormalF32(wFP32)
	rng.FillNormalF32(x)
	qw, _ := QuantizeQ8_0(wFP32, rows, cols, arena)
	if allocs := testing.AllocsPerRun(50, func() {
		_ = Q8_0MatVec(y, qw, x)
	}); allocs != 0 {
		t.Fatalf("Q8_0MatVec allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestFFTComplex128AndComplex64(t *testing.T) {
	arena := NewArena(2 * 1024 * 1024)
	rng := NewPhilox4x32(0xFF704096)

	// 1. Direct O(N^2) DFT verification on N = 64
	nSmall := 64
	planSmall, err := NewFFTPlanC128(nSmall, arena)
	if err != nil {
		t.Fatalf("NewFFTPlanC128(64): %v", err)
	}
	re := make([]float64, nSmall)
	im := make([]float64, nSmall)
	inC := make([]complex128, nSmall)
	for i := 0; i < nSmall; i++ {
		re[i] = rng.Float64()*2 - 1
		im[i] = rng.Float64()*2 - 1
		inC[i] = complex(re[i], im[i])
	}
	if err := FFT128(planSmall, re, im, false); err != nil {
		t.Fatalf("FFT128(64): %v", err)
	}
	for k := 0; k < nSmall; k++ {
		var dft complex128
		for j := 0; j < nSmall; j++ {
			ang := -2.0 * math.Pi * float64(j*k) / float64(nSmall)
			s, c := math.Sincos(ang)
			dft += inC[j] * complex(c, s)
		}
		if d := cmplx.Abs(complex(re[k], im[k]) - dft); d > 1e-11 {
			t.Fatalf("FFT128(64) bin %d vs direct DFT diff = %e", k, d)
		}
	}

	// 2. N = 4096: Asm vs PureGo + Parseval + Round-Trip + Complex128 + Complex64
	const nBig = 4096
	plan128, err := NewFFTPlanC128(nBig, arena)
	if err != nil {
		t.Fatalf("NewFFTPlanC128(4096): %v", err)
	}
	plan64, err := NewFFTPlanC64(nBig, arena)
	if err != nil {
		t.Fatalf("NewFFTPlanC64(4096): %v", err)
	}

	origRe := make([]float64, nBig)
	origIm := make([]float64, nBig)
	asmRe := make([]float64, nBig)
	asmIm := make([]float64, nBig)
	pureRe := make([]float64, nBig)
	pureIm := make([]float64, nBig)
	c128 := make([]complex128, nBig)
	c64 := make([]complex64, nBig)
	c64Orig := make([]complex64, nBig)

	var timeEnergy float64
	for i := 0; i < nBig; i++ {
		r := rng.Float64()*2 - 1
		m := rng.Float64()*2 - 1
		origRe[i], origIm[i] = r, m
		asmRe[i], asmIm[i] = r, m
		pureRe[i], pureIm[i] = r, m
		c128[i] = complex(r, m)
		c64[i] = complex(float32(r), float32(m))
		c64Orig[i] = c64[i]
		timeEnergy += r*r + m*m
	}

	_ = FFT128(plan128, asmRe, asmIm, false)
	_ = FFT128PureGo(plan128, pureRe, pureIm, false)
	_ = FFTComplex128(plan128, c128, false)

	var freqEnergy float64
	for i := 0; i < nBig; i++ {
		if d := math.Abs(asmRe[i]-pureRe[i]) + math.Abs(asmIm[i]-pureIm[i]); d > 1e-11 {
			t.Fatalf("FFT128(4096) asm vs purego diff[%d] = %e", i, d)
		}
		if d := cmplx.Abs(complex(asmRe[i], asmIm[i]) - c128[i]); d > 1e-11 {
			t.Fatalf("FFT128 vs FFTComplex128 diff[%d] = %e", i, d)
		}
		freqEnergy += asmRe[i]*asmRe[i] + asmIm[i]*asmIm[i]
	}
	if rel := math.Abs(timeEnergy-freqEnergy/float64(nBig)) / timeEnergy; rel > 1e-12 {
		t.Fatalf("Parseval energy mismatch rel = %e", rel)
	}

	// Inverse FFT round-trip
	_ = FFT128(plan128, asmRe, asmIm, true)
	for i := 0; i < nBig; i++ {
		if d := math.Abs(asmRe[i]-origRe[i]) + math.Abs(asmIm[i]-origIm[i]); d > 1e-12 {
			t.Fatalf("FFT128 round-trip err[%d] = %e", i, d)
		}
	}

	_ = FFTComplex64(plan64, c64, false)
	_ = FFTComplex64(plan64, c64, true)
	for i := 0; i < nBig; i++ {
		dr := math.Abs(float64(real(c64[i]) - real(c64Orig[i])))
		di := math.Abs(float64(imag(c64[i]) - imag(c64Orig[i])))
		if dr+di > 1e-4 {
			t.Fatalf("FFTComplex64 round-trip err[%d] = %e", i, dr+di)
		}
	}

	// Zero-allocation check
	if allocs := testing.AllocsPerRun(50, func() {
		_ = FFT128(plan128, asmRe, asmIm, false)
	}); allocs != 0 {
		t.Fatalf("FFT128 allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestCholeskyDPOTRFAndDPOTRS(t *testing.T) {
	rng := NewPhilox4x32(0xC01E5C1)
	const n = 128

	// Construct SPD matrix A = G * G^T + (n/2)*I
	g := make([]float64, n*n)
	for i := range g {
		g[i] = rng.Float64()*2 - 1
	}
	aRMOrig := make([]float64, n*n)
	aCMOrig := make([]float64, n*n)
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
			aRMOrig[i*n+j] = s
			aCMOrig[j*n+i] = s
		}
		bOrig[i] = rng.Float64()*4 - 2
	}

	for _, layout := range []Layout{LayoutRowMajor, LayoutColMajor} {
		aWork := make([]float64, n*n)
		aPure := make([]float64, n*n)
		bWork := make([]float64, n)
		bPure := make([]float64, n)
		if layout == LayoutRowMajor {
			copy(aWork, aRMOrig)
			copy(aPure, aRMOrig)
		} else {
			copy(aWork, aCMOrig)
			copy(aPure, aCMOrig)
		}
		copy(bWork, bOrig)
		copy(bPure, bOrig)

		if err := CholeskyFactorize(aWork, n, layout); err != nil {
			t.Fatalf("CholeskyFactorize(%s): %v", layout, err)
		}
		if err := CholeskySolve(aWork, bWork, n, layout); err != nil {
			t.Fatalf("CholeskySolve(%s): %v", layout, err)
		}
		if err := CholeskyFactorizePureGo(aPure, n, layout); err != nil {
			t.Fatalf("CholeskyFactorizePureGo(%s): %v", layout, err)
		}
		if err := CholeskySolvePureGo(aPure, bPure, n, layout); err != nil {
			t.Fatalf("CholeskySolvePureGo(%s): %v", layout, err)
		}

		// Verify ||Ax - b||_inf < 1e-12 and exact Asm vs PureGo parity
		maxRes := 0.0
		maxParity := 0.0
		for i := 0; i < n; i++ {
			var ax float64
			for j := 0; j < n; j++ {
				ax += aRMOrig[i*n+j] * bWork[j]
			}
			if r := math.Abs(ax - bOrig[i]); r > maxRes {
				maxRes = r
			}
			if p := math.Abs(bWork[i] - bPure[i]); p > maxParity {
				maxParity = p
			}
		}
		if maxRes >= 1e-12 {
			t.Fatalf("Cholesky(%s) 128x128 residual = %e >= 1e-12", layout, maxRes)
		}
		if maxParity >= 1e-12 {
			t.Fatalf("Cholesky(%s) asm vs purego diff = %e >= 1e-12", layout, maxParity)
		}
	}

	// Reject non-SPD matrix
	bad := []float64{1, 2, 2, 1}
	if err := CholeskyFactorize(bad, 2, LayoutRowMajor); err != ErrNotPositiveDefinite {
		t.Fatalf("expected ErrNotPositiveDefinite, got %v", err)
	}

	// Zero-allocation check
	aBuf := make([]float64, n*n)
	bBuf := make([]float64, n)
	if allocs := testing.AllocsPerRun(10, func() {
		copy(aBuf, aRMOrig)
		copy(bBuf, bOrig)
		_ = CholeskyFactorize(aBuf, n, LayoutRowMajor)
		_ = CholeskySolve(aBuf, bBuf, n, LayoutRowMajor)
	}); allocs != 0 {
		t.Fatalf("Cholesky DPOTRF+DPOTRS allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestPhilox4x32KATAndPCG64(t *testing.T) {
	// Official Salmon et al. (SC11) Random123 Philox4x32-10 Known-Answer Tests:
	kats := []struct {
		ctr  [4]uint32
		key  [2]uint32
		want [4]uint32
	}{
		{
			ctr:  [4]uint32{0, 0, 0, 0},
			key:  [2]uint32{0, 0},
			want: [4]uint32{0x6627e8d5, 0xe169c58d, 0xbc57ac4c, 0x9b00dbd8},
		},
		{
			ctr:  [4]uint32{0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
			key:  [2]uint32{0xffffffff, 0xffffffff},
			want: [4]uint32{0x408f276d, 0x41c83b0e, 0xa20bc7c6, 0x6d5451fd},
		},
		{
			ctr:  [4]uint32{0x243f6a88, 0x85a308d3, 0x13198a2e, 0x03707344},
			key:  [2]uint32{0xa4093822, 0x299f31d0},
			want: [4]uint32{0xd16cfe09, 0x94fdcceb, 0x5001e420, 0x24126ea1},
		},
	}
	for idx, tc := range kats {
		got := Philox4x32Block(tc.ctr, tc.key)
		if got != tc.want {
			t.Fatalf("Philox4x32-10 KAT[%d] got %#x, want %#x", idx, got, tc.want)
		}
	}

	// Bit-exact AVX2 Plan 9 `.s` vs PureGo FillUint32 across sizes & uint32 wrap-around
	for _, sz := range []int{1, 4, 7, 16, 17, 1023, 4096} {
		pAsm := NewPhilox4x32(0xDEADBEEFCAFEBABE)
		pPure := NewPhilox4x32(0xDEADBEEFCAFEBABE)
		if sz == 17 {
			// Force uint32 c0 carry wrap-around edge case!
			pAsm.Seek([4]uint32{0xFFFFFFFE, 7, 3, 1})
			pPure.Seek([4]uint32{0xFFFFFFFE, 7, 3, 1})
		}
		outAsm := make([]uint32, sz)
		outPure := make([]uint32, sz)
		pAsm.FillUint32(outAsm)
		pPure.FillUint32PureGo(outPure)
		for i := range outAsm {
			if outAsm[i] != outPure[i] {
				t.Fatalf("Philox FillUint32(sz=%d) mismatch at %d: asm=%#x pure=%#x", sz, i, outAsm[i], outPure[i])
			}
		}
	}

	// Splittability & O(1) Seek check
	parent := NewPhilox4x32(42)
	s0 := parent.Split(0)
	s1 := parent.Split(1)
	if s0.NextBlock() == s1.NextBlock() {
		t.Fatalf("Philox Split(0) collided with Split(1)")
	}
	parent.Seek([4]uint32{10, 0, 0, 0})
	b10 := parent.NextBlock()
	ref := NewPhilox4x32(42)
	for i := 0; i < 10; i++ {
		_ = ref.NextBlock()
	}
	if b10 != ref.NextBlock() {
		t.Fatalf("Philox Seek(10) != 10 sequential blocks")
	}

	// PCG64 determinism + O(log N) Advance(delta) verification
	g1 := NewPCG64(0, 42, 0, 54)
	g2 := NewPCG64(0, 42, 0, 54)
	for i := 0; i < 1000; i++ {
		_ = g1.NextUint64()
	}
	g2.Advance(0, 1000)
	for i := 0; i < 16; i++ {
		v1, v2 := g1.NextUint64(), g2.NextUint64()
		if v1 != v2 {
			t.Fatalf("PCG64 Advance(1000) diverged at +%d: %#x vs %#x", i, v1, v2)
		}
	}

	// Zero-allocation check on FillUint32
	p := NewPhilox4x32(99)
	buf := make([]uint32, 4096)
	if allocs := testing.AllocsPerRun(50, func() {
		p.FillUint32(buf)
	}); allocs != 0 {
		t.Fatalf("Philox4x32.FillUint32 allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestAutodiffDualAndArenaTapeAndMLP2(t *testing.T) {
	arena := NewArena(8 * 1024 * 1024)

	// 1. 32-D Rosenbrock: Forward Dual vs Reverse Tape vs Central Finite Differences (< 1e-6)
	const rn = 32
	rx := make([]float64, rn)
	for i := range rx {
		rx[i] = -0.8 + 0.07*float64(i)
	}
	gDual := make([]float64, rn)
	gTape := make([]float64, rn)
	valDual := DualRosenbrockGrad(rx, gDual)

	tape, err := NewTape(arena, 4096)
	if err != nil {
		t.Fatalf("NewTape: %v", err)
	}
	valTape := TapeRosenbrockGrad(tape, rx, gTape)
	if math.Abs(valDual-valTape) > 1e-11 {
		t.Fatalf("Rosenbrock value mismatch: dual=%v tape=%v", valDual, valTape)
	}
	const eps = 1e-6
	maxDualTape := 0.0
	maxFD := 0.0
	for i := 0; i < rn; i++ {
		if d := math.Abs(gDual[i] - gTape[i]); d > maxDualTape {
			maxDualTape = d
		}
		orig := rx[i]
		rx[i] = orig + eps
		fp := RosenbrockValue(rx)
		rx[i] = orig - eps
		fm := RosenbrockValue(rx)
		rx[i] = orig
		fd := (fp - fm) / (2.0 * eps)
		if d := math.Abs(gDual[i] - fd); d > maxFD {
			maxFD = d
		}
	}
	if maxDualTape > 1e-10 {
		t.Fatalf("Rosenbrock Dual vs Tape maxDiff = %e > 1e-10", maxDualTape)
	}
	if maxFD >= 1e-6 {
		t.Fatalf("Rosenbrock Dual vs Central FD maxDiff = %e >= 1e-6", maxFD)
	}

	// 2. 2-Layer MLP (B=16, Din=32, H=64, Dout=8): Fused Arena vs PureGo vs General Tape vs Central FD (< 1e-6)
	const (
		B    = 16
		Din  = 32
		H    = 64
		Dout = 8
	)
	p := MLP2Params{
		Din: Din, H: H, Dout: Dout,
		W1: make([]float64, H*Din),
		B1: make([]float64, H),
		W2: make([]float64, Dout*H),
		B2: make([]float64, Dout),
	}
	x := make([]float64, B*Din)
	target := make([]float64, B*Dout)
	for i := range x {
		x[i] = float64(((i*17+3)%23)-11) * 0.08
	}
	for i := range target {
		target[i] = float64(((i*13+5)%19)-9) * 0.1
	}
	for i := range p.W1 {
		p.W1[i] = float64(((i*29+7)%31)-15) * 0.02
	}
	for i := range p.B1 {
		p.B1[i] = float64((i%11)-5) * 0.03
	}
	for i := range p.W2 {
		p.W2[i] = float64(((i*23+11)%29)-14) * 0.03
	}
	for i := range p.B2 {
		p.B2[i] = float64((i%7)-3) * 0.05
	}

	newGrads := func() MLP2Grads {
		return MLP2Grads{
			DW1: make([]float64, H*Din),
			DB1: make([]float64, H),
			DW2: make([]float64, Dout*H),
			DB2: make([]float64, Dout),
		}
	}
	gFused := newGrads()
	gPure := newGrads()
	gMLP := newGrads()

	lossFused, err := MLP2ForwardBackward(p, gFused, B, x, target, arena)
	if err != nil {
		t.Fatalf("MLP2ForwardBackward: %v", err)
	}
	lossPure, err := MLP2ForwardBackwardPureGo(p, gPure, B, x, target, arena)
	if err != nil {
		t.Fatalf("MLP2ForwardBackwardPureGo: %v", err)
	}
	mlpTape, err := NewTape(arena, 131072)
	if err != nil {
		t.Fatalf("NewTape MLP: %v", err)
	}
	lossTape := TapeMLP2ForwardBackward(mlpTape, p, gMLP, B, x, target)

	if math.Abs(lossFused-lossPure) > 1e-12 || math.Abs(lossFused-lossTape) > 1e-12 {
		t.Fatalf("MLP2 loss mismatch: fused=%v pure=%v tape=%v", lossFused, lossPure, lossTape)
	}

	checkSlice := func(name string, a, b []float64, tol float64) {
		for i := range a {
			if d := math.Abs(a[i] - b[i]); d > tol {
				t.Fatalf("MLP2 %s[%d] diff = %e > %e", name, i, d, tol)
			}
		}
	}
	checkSlice("DW1 fused vs pure", gFused.DW1, gPure.DW1, 1e-12)
	checkSlice("DB1 fused vs pure", gFused.DB1, gPure.DB1, 1e-12)
	checkSlice("DW2 fused vs pure", gFused.DW2, gPure.DW2, 1e-12)
	checkSlice("DB2 fused vs pure", gFused.DB2, gPure.DB2, 1e-12)
	checkSlice("DW1 fused vs tape", gFused.DW1, gMLP.DW1, 1e-12)
	checkSlice("DB1 fused vs tape", gFused.DB1, gMLP.DB1, 1e-12)
	checkSlice("DW2 fused vs tape", gFused.DW2, gMLP.DW2, 1e-12)
	checkSlice("DB2 fused vs tape", gFused.DB2, gMLP.DB2, 1e-12)

	// Central finite differences across W1, B1, W2, B2 (< 1e-6 required)
	maxMLPFD := 0.0
	checkParamFD := func(params, grads []float64, stride int) {
		for i := 0; i < len(params); i += stride {
			orig := params[i]
			params[i] = orig + eps
			lp, _ := MLP2Loss(p, B, x, target, arena)
			params[i] = orig - eps
			lm, _ := MLP2Loss(p, B, x, target, arena)
			params[i] = orig
			fd := (lp - lm) / (2.0 * eps)
			if d := math.Abs(grads[i] - fd); d > maxMLPFD {
				maxMLPFD = d
			}
		}
	}
	checkParamFD(p.W1, gFused.DW1, 17)
	checkParamFD(p.B1, gFused.DB1, 1)
	checkParamFD(p.W2, gFused.DW2, 5)
	checkParamFD(p.B2, gFused.DB2, 1)
	if maxMLPFD >= 1e-6 {
		t.Fatalf("MLP2 reverse autodiff vs central FD maxDiff = %e >= 1e-6", maxMLPFD)
	}

	// Zero-allocation proofs for Dual, Tape, and Fused Arena MLP2
	if allocs := testing.AllocsPerRun(20, func() {
		_ = DualRosenbrockGrad(rx, gDual)
	}); allocs != 0 {
		t.Fatalf("DualRosenbrockGrad allocated %.1f allocs/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(20, func() {
		_ = TapeRosenbrockGrad(tape, rx, gTape)
	}); allocs != 0 {
		t.Fatalf("TapeRosenbrockGrad allocated %.1f allocs/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(20, func() {
		_, _ = MLP2ForwardBackward(p, gFused, B, x, target, arena)
	}); allocs != 0 {
		t.Fatalf("MLP2ForwardBackward allocated %.1f allocs/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(5, func() {
		_ = TapeMLP2ForwardBackward(mlpTape, p, gMLP, B, x, target)
	}); allocs != 0 {
		t.Fatalf("TapeMLP2ForwardBackward allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestConcurrentPreemptionAndRaceSafety(t *testing.T) {
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			arena := NewArena(2 * 1024 * 1024)
			rng := NewPhilox4x32(uint64(1000 + w))

			// SGEMM
			a := make([]float32, 32*32)
			b := make([]float32, 32*32)
			c := make([]float32, 32*32)
			rng.FillUniformF32(a)
			rng.FillUniformF32(b)
			for iter := 0; iter < 10; iter++ {
				if err := SGEMM(false, false, 32, 32, 32, 1, a, 32, b, 32, 0, c, 32, arena); err != nil {
					t.Errorf("worker %d SGEMM: %v", w, err)
					return
				}
			}

			// Q8_0 MatVec
			qw, _ := QuantizeQ8_0(a, 32, 32, arena)
			y := make([]float32, 32)
			x := make([]float32, 32)
			rng.FillUniformF32(x)
			_ = Q8_0MatVec(y, qw, x)

			// FFT-256
			plan, _ := NewFFTPlanC128(256, arena)
			re := make([]float64, 256)
			im := make([]float64, 256)
			for i := range re {
				re[i] = rng.Float64()
			}
			_ = FFT128(plan, re, im, false)
			_ = FFT128(plan, re, im, true)

			// Philox AVX2 fill
			u := make([]uint32, 256)
			rng.FillUint32(u)
		}()
	}
	wg.Wait()
}

func findFTLC() string {
	if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
		if env == "none" {
			return ""
		}
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

func TestFTLCNativeParityFactsAndWasmSIMD128(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("ftlc native verification runs on linux/amd64")
	}
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found (set FTLC=/path/to/ftlc or FTLC=none)")
	}

	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "bench_native")
	factsPath := filepath.Join(tmpDir, "facts.json")

	// 1. Compile c23/bench_native.c with ftlc -std=gnu23 -O3 -march=native --facts
	cmd := exec.Command(ftlc,
		"--cache=off", "-std=gnu23", "-O3", "-march=native",
		"-Wall", "-Wextra",
		"--facts="+factsPath,
		filepath.Join("c23", "bench_native.c"),
		"-o", binPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile bench_native.c failed: %v\n%s", err, string(out))
	}

	// 2. Audit ftlc --facts: 0 heap allocations across 100% of kernel functions + AVX2 vectorization
	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatalf("read ftlc facts: %v", err)
	}
	var facts struct {
		Functions []struct {
			Name      string `json:"name"`
			Runtime   bool   `json:"runtime"`
			CodeBytes int    `json:"code_bytes"`
			Allocates any    `json:"allocates"`
			Syscall   any    `json:"syscall"`
			Loops     []struct {
				Vectorized bool   `json:"vectorized"`
				How        string `json:"how"`
			} `json:"loops"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(factsRaw, &facts); err != nil {
		t.Fatalf("parse ftlc facts: %v", err)
	}
	vecCount := 0
	kernelCount := 0
	for _, fn := range facts.Functions {
		if fn.Runtime {
			continue
		}
		if fn.Allocates != nil {
			t.Fatalf("ftlc --facts detected heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
		if fn.Name != "main" && fn.Name != "now_ns" {
			kernelCount++
			if fn.Syscall != nil {
				t.Fatalf("ftlc --facts detected unexpected syscall in kernel %s: %v", fn.Name, fn.Syscall)
			}
		}
		for _, lp := range fn.Loops {
			if lp.Vectorized {
				vecCount++
			}
		}
	}
	if kernelCount < 10 {
		t.Fatalf("expected >= 10 analyzed kuda_sci kernel functions in ftlc --facts, got %d", kernelCount)
	}
	if vecCount < 10 {
		t.Fatalf("expected >= 10 auto-vectorized AVX2 loops in ftlc --facts, got %d", vecCount)
	}

	// 3. Execute native static binary and verify accuracy + cross-language parity with Go!
	runOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("bench_native execution failed: %v\n%s", err, string(runOut))
	}
	var rep struct {
		SGEMMMaxErr         float64 `json:"sgemm_max_err"`
		DGEMMMaxErr         float64 `json:"dgemm_max_err"`
		Q8MaxErr            float64 `json:"q8_max_err"`
		FFTRTErr            float64 `json:"fft_rt_err"`
		CholeskyRC          int     `json:"cholesky_rc"`
		CholeskyResidual    float64 `json:"cholesky_residual"`
		PhiloxKATOK         bool    `json:"philox_kat_ok"`
		PCG64First          string  `json:"pcg64_first"`
		DualRosenbrockFDErr float64 `json:"dual_rosenbrock_fd_err"`
		MLP2Loss            float64 `json:"mlp2_loss"`
		MLP2FDErr           float64 `json:"mlp2_fd_err"`
	}
	if err := json.Unmarshal(runOut, &rep); err != nil {
		t.Fatalf("parse bench_native JSON: %v\nraw:\n%s", err, string(runOut))
	}
	if rep.SGEMMMaxErr >= 1e-5 {
		t.Fatalf("native SGEMM max_err = %e", rep.SGEMMMaxErr)
	}
	if rep.DGEMMMaxErr >= 1e-12 {
		t.Fatalf("native DGEMM max_err = %e", rep.DGEMMMaxErr)
	}
	if rep.Q8MaxErr >= 1e-4 {
		t.Fatalf("native Q8_0 max_err = %e", rep.Q8MaxErr)
	}
	if rep.FFTRTErr >= 1e-12 {
		t.Fatalf("native FFT-4096 round-trip err = %e", rep.FFTRTErr)
	}
	if rep.CholeskyRC != 0 || rep.CholeskyResidual >= 1e-12 {
		t.Fatalf("native Cholesky rc=%d residual=%e", rep.CholeskyRC, rep.CholeskyResidual)
	}
	if !rep.PhiloxKATOK {
		t.Fatalf("native Philox4x32-10 KAT failed")
	}
	// Bit-exact Go <-> C23 PCG64 verification!
	goPCG := NewPCG64(0, 42, 0, 54)
	if got := strconv.FormatUint(goPCG.NextUint64(), 10); got != rep.PCG64First {
		t.Fatalf("PCG64 Go vs C23 mismatch: go=%s c23=%s", got, rep.PCG64First)
	}
	if rep.DualRosenbrockFDErr >= 1e-6 {
		t.Fatalf("native Dual Rosenbrock FD err = %e >= 1e-6", rep.DualRosenbrockFDErr)
	}
	if rep.MLP2FDErr >= 1e-6 {
		t.Fatalf("native MLP2 reverse AD FD err = %e >= 1e-6", rep.MLP2FDErr)
	}

	// 4. Verify freestanding wasm32 + simd128 compilation if zig is installed
	if zigPath, err := exec.LookPath("zig"); err == nil {
		wasmPath := filepath.Join(tmpDir, "kuda_sci.wasm")
		wcmd := exec.Command(zigPath,
			"cc", "-std=gnu2x", "--target=wasm32-freestanding", "-nostdlib",
			"-msimd128", "-O3", "-Wall", "-Wextra",
			"-Wl,--no-entry", "-Wl,--strip-all",
			filepath.Join("c23", "wasm_entry.c"),
			"-o", wasmPath,
		)
		if out, err := wcmd.CombinedOutput(); err != nil {
			t.Fatalf("zig cc wasm32+simd128 failed: %v\n%s", err, string(out))
		}
		wasmBytes, err := os.ReadFile(wasmPath)
		if err != nil {
			t.Fatalf("read wasm: %v", err)
		}
		imports, exports, simdPrefixes, err := inspectWasmModule(wasmBytes)
		if err != nil {
			t.Fatalf("inspect wasm: %v", err)
		}
		if imports != 0 {
			t.Fatalf("expected 0 freestanding wasm imports, got %d", imports)
		}
		if exports < 8 {
			t.Fatalf("expected >= 8 wasm exports, got %d", exports)
		}
		if simdPrefixes == 0 {
			t.Fatalf("expected simd128 (0xfd) instructions in wasm code section, got 0")
		}
		t.Logf("WASM32+SIMD128 verified: %d B raw, %d imports, %d exports, %d 0xfd SIMD prefix bytes",
			len(wasmBytes), imports, exports, simdPrefixes)
	}
}

// inspectWasmModule parses standard WebAssembly binary sections in pure Go
// to verify 0 imports, exported functions, and presence of 0xfd simd128 opcodes.
func inspectWasmModule(b []byte) (imports, exports, simdPrefixBytes int, err error) {
	if len(b) < 8 || !bytes.Equal(b[:8], []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}) {
		return 0, 0, 0, fmt.Errorf("invalid wasm magic/version")
	}
	readULEB := func(pos int) (uint32, int, error) {
		var val uint32
		var shift uint
		for {
			if pos >= len(b) {
				return 0, pos, fmt.Errorf("truncated uleb128")
			}
			c := b[pos]
			pos++
			val |= uint32(c&0x7f) << shift
			if c&0x80 == 0 {
				return val, pos, nil
			}
			shift += 7
		}
	}
	pos := 8
	for pos < len(b) {
		secID := b[pos]
		pos++
		secLen, next, err := readULEB(pos)
		if err != nil {
			return 0, 0, 0, err
		}
		pos = next
		end := pos + int(secLen)
		if end > len(b) {
			return 0, 0, 0, fmt.Errorf("truncated section %d", secID)
		}
		switch secID {
		case 2: // Import section
			cnt, _, err := readULEB(pos)
			if err != nil {
				return 0, 0, 0, err
			}
			imports = int(cnt)
		case 7: // Export section
			cnt, _, err := readULEB(pos)
			if err != nil {
				return 0, 0, 0, err
			}
			exports = int(cnt)
		case 10: // Code section
			simdPrefixBytes = bytes.Count(b[pos:end], []byte{0xfd})
		}
		pos = end
	}
	return imports, exports, simdPrefixBytes, nil
}
