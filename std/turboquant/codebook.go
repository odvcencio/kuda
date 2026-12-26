// Package turboquant implements TurboQuant (arXiv 2504.19874) MSE-optimal
// Lloyd-Max quantization, unbiased 1-bit QJL residual inner-product estimation,
// fractional bit-width split-channel quantizers, quantized KV-cache pages, and
// portable WGSL / SPIR-V / MSL prepared-query ADC compute shaders.
package turboquant

import (
	"errors"
	"math"
	"sync"
)

// Codebook holds sorted Lloyd-Max centroids and decision boundaries for
// standard normal N(0, 1) coordinates after unit-norm scaling by sqrt(d).
type Codebook struct {
	Bits       int
	Centroids  []float32
	Boundaries []float32
}

type cbCacheKey struct {
	bits int
}

var (
	cbCache   = make(map[cbCacheKey]Codebook)
	cbCacheMu sync.RWMutex
)

// GetCodebook returns the cached optimal Gaussian Lloyd-Max codebook for bits in [1, 8].
func GetCodebook(bits int) (Codebook, error) {
	if bits < 1 || bits > 8 {
		return Codebook{}, errors.New("turboquant: bits must be in [1, 8]")
	}
	key := cbCacheKey{bits: bits}
	cbCacheMu.RLock()
	cb, ok := cbCache[key]
	cbCacheMu.RUnlock()
	if ok {
		return cb, nil
	}
	cbCacheMu.Lock()
	defer cbCacheMu.Unlock()
	if cb, ok = cbCache[key]; ok {
		return cb, nil
	}
	cb = solveGaussianLloydMax(bits)
	cbCache[key] = cb
	return cb, nil
}

// solveGaussianLloydMax solves the 1D Lloyd-Max optimality conditions for
// standard normal N(0, 1) using closed-form CDF (erf) and first-moment (phi)
// integrals:
//
//	P(a <= X <= b)     = 0.5 * (erf(b/sqrt(2)) - erf(a/sqrt(2)))
//	E[X * 1_{a<=X<=b}] = phi(a) - phi(b)
func solveGaussianLloydMax(bits int) Codebook {
	levels := 1 << bits
	centroids := make([]float64, levels)
	boundaries := make([]float64, levels-1)

	if levels == 2 {
		c := math.Sqrt(2.0 / math.Pi)
		return Codebook{
			Bits:       1,
			Centroids:  []float32{float32(-c), float32(c)},
			Boundaries: []float32{0},
		}
	}

	// Symmetric quantile initialization across [-3.2, 3.2].
	span := 2.4 + 0.35*float64(bits)
	if span > 4.2 {
		span = 4.2
	}
	for i := 0; i < levels; i++ {
		t := (float64(i) + 0.5) / float64(levels)
		centroids[i] = -span + 2.0*span*t
	}

	invSqrt2 := 1.0 / math.Sqrt2
	invSqrt2Pi := 1.0 / math.Sqrt(2.0*math.Pi)
	phi := func(x float64) float64 {
		if math.IsInf(x, 0) {
			return 0
		}
		return invSqrt2Pi * math.Exp(-0.5*x*x)
	}
	cdf := func(x float64) float64 {
		if math.IsInf(x, -1) {
			return 0
		}
		if math.IsInf(x, 1) {
			return 1
		}
		return 0.5 * (1.0 + math.Erf(x*invSqrt2))
	}

	const maxIter = 400
	for iter := 0; iter < maxIter; iter++ {
		for i := 0; i < levels-1; i++ {
			boundaries[i] = 0.5 * (centroids[i] + centroids[i+1])
		}
		maxShift := 0.0
		for i := 0; i < levels; i++ {
			lo := math.Inf(-1)
			hi := math.Inf(1)
			if i > 0 {
				lo = boundaries[i-1]
			}
			if i < levels-1 {
				hi = boundaries[i]
			}
			mass := cdf(hi) - cdf(lo)
			if mass < 1e-15 {
				continue
			}
			newC := (phi(lo) - phi(hi)) / mass
			if d := math.Abs(newC - centroids[i]); d > maxShift {
				maxShift = d
			}
			centroids[i] = newC
		}
		if maxShift < 1e-10 {
			break
		}
	}

	// Final midpoint boundaries and exact odd symmetry enforcement.
	for i := 0; i < levels/2; i++ {
		j := levels - 1 - i
		mag := 0.5 * (math.Abs(centroids[i]) + math.Abs(centroids[j]))
		centroids[i] = -mag
		centroids[j] = mag
	}
	for i := 0; i < levels-1; i++ {
		boundaries[i] = 0.5 * (centroids[i] + centroids[i+1])
	}

	c32 := make([]float32, levels)
	b32 := make([]float32, levels-1)
	for i := range c32 {
		c32[i] = float32(centroids[i])
	}
	for i := range b32 {
		b32[i] = float32(boundaries[i])
	}
	return Codebook{
		Bits:       bits,
		Centroids:  c32,
		Boundaries: b32,
	}
}

func (cb Codebook) nearestIndex(x float32) uint8 {
	b := cb.Boundaries
	switch len(b) {
	case 1:
		if x >= b[0] {
			return 1
		}
		return 0
	case 3:
		if x < b[1] {
			if x < b[0] {
				return 0
			}
			return 1
		}
		if x < b[2] {
			return 2
		}
		return 3
	}
	// Binary search over sorted boundaries.
	lo, hi := 0, len(b)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if x >= b[mid] {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return uint8(lo)
}

// PackedSize returns the exact number of bytes required to pack dim indices at bits width.
func PackedSize(dim, bits int) int {
	if dim <= 0 || bits <= 0 {
		return 0
	}
	return (dim*bits + 7) / 8
}

// PackIndices packs dim quantization indices (each in [0, 2^bits-1]) LSB-first into dst.
func PackIndices(dst []byte, indices []uint8, bits int) error {
	if bits < 1 || bits > 8 {
		return errors.New("turboquant: PackIndices bits must be in [1, 8]")
	}
	need := PackedSize(len(indices), bits)
	if len(dst) < need {
		return errors.New("turboquant: PackIndices destination buffer too small")
	}
	clear(dst[:need])
	switch bits {
	case 1:
		for i, v := range indices {
			if v&1 != 0 {
				dst[i>>3] |= 1 << uint(i&7)
			}
		}
	case 2:
		for i, v := range indices {
			dst[i>>2] |= (v & 0x03) << uint((i&3)*2)
		}
	case 4:
		for i, v := range indices {
			dst[i>>1] |= (v & 0x0f) << uint((i&1)*4)
		}
	case 8:
		copy(dst[:len(indices)], indices)
	default:
		mask := uint32((1 << bits) - 1)
		var acc uint32
		accBits := 0
		out := 0
		for _, v := range indices {
			acc |= (uint32(v) & mask) << uint(accBits)
			accBits += bits
			for accBits >= 8 {
				dst[out] = byte(acc)
				out++
				acc >>= 8
				accBits -= 8
			}
		}
		if accBits > 0 {
			dst[out] = byte(acc)
		}
	}
	return nil
}

// UnpackIndices unpacks dim LSB-first quantization indices from src into dst.
func UnpackIndices(dst []uint8, src []byte, dim, bits int) error {
	if bits < 1 || bits > 8 {
		return errors.New("turboquant: UnpackIndices bits must be in [1, 8]")
	}
	need := PackedSize(dim, bits)
	if len(src) < need || len(dst) < dim {
		return errors.New("turboquant: UnpackIndices buffer too small")
	}
	switch bits {
	case 1:
		for i := 0; i < dim; i++ {
			dst[i] = (src[i>>3] >> uint(i&7)) & 1
		}
	case 2:
		for i := 0; i < dim; i++ {
			dst[i] = (src[i>>2] >> uint((i&3)*2)) & 0x03
		}
	case 4:
		for i := 0; i < dim; i++ {
			dst[i] = (src[i>>1] >> uint((i&1)*4)) & 0x0f
		}
	case 8:
		copy(dst[:dim], src[:dim])
	default:
		mask := uint32((1 << bits) - 1)
		var acc uint32
		accBits := 0
		in := 0
		for i := 0; i < dim; i++ {
			for accBits < bits {
				acc |= uint32(src[in]) << uint(accBits)
				in++
				accBits += 8
			}
			dst[i] = uint8(acc & mask)
			acc >>= uint(bits)
			accBits -= bits
		}
	}
	return nil
}
