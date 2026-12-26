package sci

import "math"

// Q8BlockSize is the symmetric quantization group size (32 weights per scale).
const Q8BlockSize = 32

// Q8_0Matrix stores a row-major quantized weight matrix in SoA block-32 format:
//   - Qs:     [Rows * Cols] int8 weights (32-byte SIMD friendly)
//   - Scales: [Rows * (Cols/32)] float32 block scales (36 B / 32 weights = 1.125 B/wt)
//
// Inspired by Eos & TurboQuant quantized LLM inference kernels.
type Q8_0Matrix struct {
	Rows   int
	Cols   int
	Qs     []int8
	Scales []float32
}

// WeightBytes returns the total weight storage footprint in bytes.
func (m Q8_0Matrix) WeightBytes() int64 {
	return int64(len(m.Qs)) + int64(len(m.Scales))*4
}

// MatVecTrafficBytes returns the total bytes read/written by one Q8_0MatVec call.
func (m Q8_0Matrix) MatVecTrafficBytes() int64 {
	return m.WeightBytes() + int64(m.Cols)*4 + int64(m.Rows)*4
}

// QuantizeQ8_0 quantizes a row-major [rows x cols] float32 matrix into Q8_0
// block-32 format. Cols must be a positive multiple of 32.
// If arena != nil, Qs and Scales are allocated inside the Arena (zero heap churn).
func QuantizeQ8_0(src []float32, rows, cols int, arena *Arena) (Q8_0Matrix, error) {
	if rows <= 0 || cols <= 0 || cols%Q8BlockSize != 0 || len(src) < rows*cols {
		return Q8_0Matrix{}, ErrDimensionMismatch
	}
	nblocks := cols / Q8BlockSize
	var qs []int8
	var scales []float32
	var err error
	if arena != nil {
		qs, err = arena.AllocI8Raw(rows * cols)
		if err != nil {
			return Q8_0Matrix{}, err
		}
		scales, err = arena.AllocF32Raw(rows * nblocks)
		if err != nil {
			return Q8_0Matrix{}, err
		}
	} else {
		qs = make([]int8, rows*cols)
		scales = make([]float32, rows*nblocks)
	}

	totalBlocks := rows * nblocks
	for b := 0; b < totalBlocks; b++ {
		s := src[b*Q8BlockSize : (b+1)*Q8BlockSize]
		q := qs[b*Q8BlockSize : (b+1)*Q8BlockSize]
		var amax float32
		for j := 0; j < Q8BlockSize; j++ {
			a := float32(math.Abs(float64(s[j])))
			if a > amax {
				amax = a
			}
		}
		scale := amax * (1.0 / 127.0)
		var inv float32
		if scale > 0 {
			inv = 127.0 / amax
		}
		scales[b] = scale
		for j := 0; j < Q8BlockSize; j++ {
			v := s[j] * inv
			var qi int32
			if v >= 0 {
				qi = int32(v + 0.5)
			} else {
				qi = int32(v - 0.5)
			}
			if qi > 127 {
				qi = 127
			} else if qi < -127 {
				qi = -127
			}
			q[j] = int8(qi)
		}
	}
	return Q8_0Matrix{Rows: rows, Cols: cols, Qs: qs, Scales: scales}, nil
}

// DequantizeQ8_0 reconstructs the float32 approximation of m into dst.
func DequantizeQ8_0(m Q8_0Matrix, dst []float32) error {
	if m.Rows <= 0 || m.Cols <= 0 || m.Cols%Q8BlockSize != 0 || len(dst) < m.Rows*m.Cols {
		return ErrDimensionMismatch
	}
	totalBlocks := m.Rows * (m.Cols / Q8BlockSize)
	for b := 0; b < totalBlocks; b++ {
		sc := m.Scales[b]
		q := m.Qs[b*Q8BlockSize : (b+1)*Q8BlockSize]
		d := dst[b*Q8BlockSize : (b+1)*Q8BlockSize]
		for j := 0; j < Q8BlockSize; j++ {
			d[j] = float32(q[j]) * sc
		}
	}
	return nil
}

// Q8_0MatVec computes y = W * x for a Q8_0 block-32 weight matrix W [Rows x Cols]
// and float32 activation vector x [Cols]. Zero heap allocations.
// Uses the 4-row-tiled AVX2+FMA Plan 9 `.s` kernel on amd64 (!race && !purego).
func Q8_0MatVec(y []float32, w Q8_0Matrix, x []float32) error {
	return q8MatVecImpl(y, w, x, false)
}

// Q8_0MatVecPureGo is the pure-Go reference implementation of Q8_0MatVec.
func Q8_0MatVecPureGo(y []float32, w Q8_0Matrix, x []float32) error {
	return q8MatVecImpl(y, w, x, true)
}

func q8MatVecImpl(y []float32, w Q8_0Matrix, x []float32, forcePureGo bool) error {
	if w.Rows <= 0 || w.Cols <= 0 || w.Cols%Q8BlockSize != 0 {
		return ErrDimensionMismatch
	}
	nblocks := w.Cols / Q8BlockSize
	if len(y) < w.Rows || len(x) < w.Cols || len(w.Qs) < w.Rows*w.Cols || len(w.Scales) < w.Rows*nblocks {
		return ErrDimensionMismatch
	}

	r := 0
	for ; r+4 <= w.Rows; r += 4 {
		y4 := y[r : r+4]
		qs4 := w.Qs[r*w.Cols : (r+4)*w.Cols]
		sc4 := w.Scales[r*nblocks : (r+4)*nblocks]
		if forcePureGo {
			pureGoQ8Gemv4Rows(y4, qs4, sc4, x, nblocks)
		} else {
			q8Gemv4RowsKernel(y4, qs4, sc4, x, nblocks)
		}
	}
	for ; r < w.Rows; r++ {
		qr := w.Qs[r*w.Cols : (r+1)*w.Cols]
		sr := w.Scales[r*nblocks : (r+1)*nblocks]
		var acc float32
		for b := 0; b < nblocks; b++ {
			off := b * Q8BlockSize
			qb := qr[off : off+Q8BlockSize : off+Q8BlockSize]
			xb := x[off : off+Q8BlockSize : off+Q8BlockSize]
			var p float32
			for j := 0; j < Q8BlockSize; j++ {
				p += float32(qb[j]) * xb[j]
			}
			acc += p * sr[b]
		}
		y[r] = acc
	}
	return nil
}
