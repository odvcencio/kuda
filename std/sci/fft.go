package sci

import "math"

// FFTPlanC128 stores precomputed radix-2 bit-reversal indices and stage-contiguous
// twiddle factors for zero-allocation in-place Complex128 FFT/IFFT transforms.
type FFTPlanC128 struct {
	N         int
	BitRev    []uint32
	TwRe      []float64
	TwIm      []float64
	StageTwRe []float64 // Stage-contiguous twiddles: stage `half` lives at [half : 2*half]
	StageTwIm []float64
}

// FFTPlanC64 stores precomputed radix-2 bit-reversal indices and twiddle factors
// for zero-allocation in-place Complex64 FFT/IFFT transforms of length N (power of 2).
type FFTPlanC64 struct {
	N      int
	BitRev []uint32
	TwRe   []float32
	TwIm   []float32
}

func isPow2(n int) bool {
	return n > 0 && (n&(n-1)) == 0
}

func computeBitRev(dst []uint32, n int) {
	bits := 0
	for (1 << bits) < n {
		bits++
	}
	for i := 0; i < n; i++ {
		x := uint32(i)
		var r uint32
		for b := 0; b < bits; b++ {
			r = (r << 1) | (x & 1)
			x >>= 1
		}
		dst[i] = r
	}
}

// NewFFTPlanC128 initializes a reusable Complex128 FFT plan of length n (power of 2).
// If arena != nil, plan buffers are allocated in the Arena (zero GC overhead).
func NewFFTPlanC128(n int, arena *Arena) (*FFTPlanC128, error) {
	if !isPow2(n) {
		return nil, ErrInvalidFFTLength
	}
	half := n >> 1
	if half == 0 {
		half = 1
	}
	var bitRev []uint32
	var twRe, twIm, stageTwRe, stageTwIm []float64
	var err error
	if arena != nil {
		bitRev, err = arena.AllocU32Raw(n)
		if err != nil {
			return nil, err
		}
		twRe, err = arena.AllocF64Raw(half)
		if err != nil {
			return nil, err
		}
		twIm, err = arena.AllocF64Raw(half)
		if err != nil {
			return nil, err
		}
		stageTwRe, err = arena.AllocF64Raw(n)
		if err != nil {
			return nil, err
		}
		stageTwIm, err = arena.AllocF64Raw(n)
		if err != nil {
			return nil, err
		}
	} else {
		bitRev = make([]uint32, n)
		twRe = make([]float64, half)
		twIm = make([]float64, half)
		stageTwRe = make([]float64, n)
		stageTwIm = make([]float64, n)
	}
	computeBitRev(bitRev, n)
	step := -2.0 * math.Pi / float64(n)
	for k := 0; k < n>>1; k++ {
		s, c := math.Sincos(step * float64(k))
		twRe[k] = c
		twIm[k] = s
	}
	for h := 1; h < n; h <<= 1 {
		stride := (n >> 1) / h
		for k := 0; k < h; k++ {
			stageTwRe[h+k] = twRe[k*stride]
			stageTwIm[h+k] = twIm[k*stride]
		}
	}
	return &FFTPlanC128{
		N: n, BitRev: bitRev, TwRe: twRe, TwIm: twIm,
		StageTwRe: stageTwRe, StageTwIm: stageTwIm,
	}, nil
}

// NewFFTPlanC64 initializes a reusable Complex64 FFT plan of length n (power of 2).
func NewFFTPlanC64(n int, arena *Arena) (*FFTPlanC64, error) {
	if !isPow2(n) {
		return nil, ErrInvalidFFTLength
	}
	half := n >> 1
	if half == 0 {
		half = 1
	}
	var bitRev []uint32
	var twRe, twIm []float32
	var err error
	if arena != nil {
		bitRev, err = arena.AllocU32Raw(n)
		if err != nil {
			return nil, err
		}
		twRe, err = arena.AllocF32Raw(half)
		if err != nil {
			return nil, err
		}
		twIm, err = arena.AllocF32Raw(half)
		if err != nil {
			return nil, err
		}
	} else {
		bitRev = make([]uint32, n)
		twRe = make([]float32, half)
		twIm = make([]float32, half)
	}
	computeBitRev(bitRev, n)
	step := -2.0 * math.Pi / float64(n)
	for k := 0; k < n>>1; k++ {
		s, c := math.Sincos(step * float64(k))
		twRe[k] = float32(c)
		twIm[k] = float32(s)
	}
	return &FFTPlanC64{N: n, BitRev: bitRev, TwRe: twRe, TwIm: twIm}, nil
}

// FFT128 performs an in-place zero-allocation Radix-2 iterative FFT (or IFFT)
// on split real/imag float64 buffers (optimal for AVX2+FMA vectorization).
func FFT128(plan *FFTPlanC128, re, im []float64, inverse bool) error {
	return fft128Impl(plan, re, im, inverse, false)
}

// FFT128PureGo is the pure-Go reference implementation of FFT128.
func FFT128PureGo(plan *FFTPlanC128, re, im []float64, inverse bool) error {
	return fft128Impl(plan, re, im, inverse, true)
}

func fft128Impl(plan *FFTPlanC128, re, im []float64, inverse bool, forcePureGo bool) error {
	if plan == nil || len(re) < plan.N || len(im) < plan.N {
		return ErrDimensionMismatch
	}
	n := plan.N
	if n <= 1 {
		return nil
	}
	re = re[:n:n]
	im = im[:n:n]
	br := plan.BitRev[:n:n]

	// Bit-reversal permutation
	for i := 0; i < n; i++ {
		j := int(br[i])
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	if inverse {
		for i := 0; i < n; i++ {
			im[i] = -im[i]
		}
	}
	// Stage half=1 (twiddle = 1+0i, zero multiplications)
	for j := 0; j < n; j += 2 {
		ur, ui := re[j], im[j]
		vr, vi := re[j+1], im[j+1]
		re[j], im[j] = ur+vr, ui+vi
		re[j+1], im[j+1] = ur-vr, ui-vi
	}
	// Stage half=2 (twiddles = 1 and -i, zero multiplications)
	if n >= 4 {
		for j := 0; j < n; j += 4 {
			u0r, u0i := re[j], im[j]
			v0r, v0i := re[j+2], im[j+2]
			re[j], im[j] = u0r+v0r, u0i+v0i
			re[j+2], im[j+2] = u0r-v0r, u0i-v0i

			u1r, u1i := re[j+1], im[j+1]
			v1r, v1i := re[j+3], im[j+3]
			// (v1r + i*v1i) * (-i) = v1i - i*v1r
			tr, ti := v1i, -v1r
			re[j+1], im[j+1] = u1r+tr, u1i+ti
			re[j+3], im[j+3] = u1r-tr, u1i-ti
		}
	}
	for half := 4; half < n; half <<= 1 {
		twR := plan.StageTwRe[half : 2*half]
		twI := plan.StageTwIm[half : 2*half]
		if forcePureGo {
			pureGoFFTStageF64(re, im, twR, twI, n, half)
		} else {
			fftStageF64Kernel(re, im, twR, twI, n, half)
		}
	}
	if inverse {
		invN := 1.0 / float64(n)
		for i := 0; i < n; i++ {
			re[i] *= invN
			im[i] = -im[i] * invN
		}
	}
	return nil
}

// FFTComplex128 performs an in-place zero-allocation Radix-2 iterative FFT/IFFT
// directly on interleaved []complex128 data.
func FFTComplex128(plan *FFTPlanC128, data []complex128, inverse bool) error {
	if plan == nil || len(data) < plan.N {
		return ErrDimensionMismatch
	}
	n := plan.N
	if n <= 1 {
		return nil
	}
	data = data[:n:n]
	br := plan.BitRev[:n:n]
	for i := 0; i < n; i++ {
		j := int(br[i])
		if i < j {
			data[i], data[j] = data[j], data[i]
		}
	}
	if inverse {
		for i := 0; i < n; i++ {
			data[i] = complex(real(data[i]), -imag(data[i]))
		}
	}
	twRe := plan.TwRe
	twIm := plan.TwIm
	for half := 1; half < n; half <<= 1 {
		step := half << 1
		twStride := (n >> 1) / half
		for j := 0; j < n; j += step {
			for k := 0; k < half; k++ {
				ti := k * twStride
				wr, wi := twRe[ti], twIm[ti]
				u := data[j+k]
				v := data[j+k+half]
				vr, vi := real(v), imag(v)
				t := complex(vr*wr-vi*wi, vr*wi+vi*wr)
				data[j+k] = u + t
				data[j+k+half] = u - t
			}
		}
	}
	if inverse {
		invN := 1.0 / float64(n)
		for i := 0; i < n; i++ {
			data[i] = complex(real(data[i])*invN, -imag(data[i])*invN)
		}
	}
	return nil
}

// FFTComplex64 performs an in-place zero-allocation Radix-2 iterative FFT/IFFT
// directly on interleaved []complex64 data.
func FFTComplex64(plan *FFTPlanC64, data []complex64, inverse bool) error {
	if plan == nil || len(data) < plan.N {
		return ErrDimensionMismatch
	}
	n := plan.N
	if n <= 1 {
		return nil
	}
	data = data[:n:n]
	br := plan.BitRev[:n:n]
	for i := 0; i < n; i++ {
		j := int(br[i])
		if i < j {
			data[i], data[j] = data[j], data[i]
		}
	}
	if inverse {
		for i := 0; i < n; i++ {
			data[i] = complex(real(data[i]), -imag(data[i]))
		}
	}
	twRe := plan.TwRe
	twIm := plan.TwIm
	for half := 1; half < n; half <<= 1 {
		step := half << 1
		twStride := (n >> 1) / half
		for j := 0; j < n; j += step {
			for k := 0; k < half; k++ {
				ti := k * twStride
				wr, wi := twRe[ti], twIm[ti]
				u := data[j+k]
				v := data[j+k+half]
				vr, vi := real(v), imag(v)
				t := complex(vr*wr-vi*wi, vr*wi+vi*wr)
				data[j+k] = u + t
				data[j+k+half] = u - t
			}
		}
	}
	if inverse {
		invN := float32(1.0 / float64(n))
		for i := 0; i < n; i++ {
			data[i] = complex(real(data[i])*invN, -imag(data[i])*invN)
		}
	}
	return nil
}
