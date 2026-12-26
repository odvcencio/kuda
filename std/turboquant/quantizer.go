package turboquant

import (
	"errors"
	"math"
	"sync"
)

// splitMix64 is a deterministic, platform-independent 64-bit PRNG for orthogonal rotations.
type splitMix64 struct {
	state uint64
}

func (r *splitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func nextPow2(n int) int {
	if n <= 1 {
		return 1
	}
	v := n - 1
	v |= v >> 1
	v |= v >> 2
	v |= v >> 4
	v |= v >> 8
	v |= v >> 16
	return v + 1
}

// srhtRotation implements an O(d log d) deterministic orthogonal transform via
// seeded multi-round Rademacher sign flips and in-place Fast Walsh-Hadamard Transforms.
type srhtRotation struct {
	dim    int
	padDim int
	rounds int
	signs  [][]float32 // [rounds][padDim], each +1 or -1
	perms  [][]int     // [rounds][padDim] deterministic coordinate permutations
	invP   [][]int     // inverse permutations for O(d log d) adjoint
	scale  float32     // 1 / sqrt(padDim)
}

func newSRHTRotation(dim, rounds int, seed uint64) *srhtRotation {
	pad := nextPow2(dim)
	if rounds < 1 {
		rounds = 3
	}
	rng := splitMix64{state: seed}
	signs := make([][]float32, rounds)
	perms := make([][]int, rounds)
	invP := make([][]int, rounds)
	for r := 0; r < rounds; r++ {
		s := make([]float32, pad)
		for i := 0; i < pad; i++ {
			if rng.next()&1 == 0 {
				s[i] = 1
			} else {
				s[i] = -1
			}
		}
		p := make([]int, pad)
		for i := 0; i < pad; i++ {
			p[i] = i
		}
		// Fisher-Yates permutation using splitMix64.
		for i := pad - 1; i > 0; i-- {
			j := int(rng.next() % uint64(i+1))
			p[i], p[j] = p[j], p[i]
		}
		ip := make([]int, pad)
		for i, pi := range p {
			ip[pi] = i
		}
		signs[r] = s
		perms[r] = p
		invP[r] = ip
	}
	return &srhtRotation{
		dim:    dim,
		padDim: pad,
		rounds: rounds,
		signs:  signs,
		perms:  perms,
		invP:   invP,
		scale:  float32(1.0 / math.Sqrt(float64(pad))),
	}
}

// fwhtInPlace applies the unnormalized Fast Walsh-Hadamard Transform in place.
func fwhtInPlace(buf []float32) {
	n := len(buf)
	for h := 1; h < n; h <<= 1 {
		step := h << 1
		for i := 0; i < n; i += step {
			for j := i; j < i+h; j++ {
				u := buf[j]
				v := buf[j+h]
				buf[j] = u + v
				buf[j+h] = u - v
			}
		}
	}
}

// forward computes dst = R(src) using work (len >= padDim). src is zero-padded beyond dim.
func (r *srhtRotation) forward(dst, src, work []float32) {
	pad := r.padDim
	copy(work[:r.dim], src[:r.dim])
	clear(work[r.dim:pad])

	for round := 0; round < r.rounds; round++ {
		s := r.signs[round]
		p := r.perms[round]
		for i := 0; i < pad; i++ {
			dst[i] = work[p[i]] * s[i]
		}
		fwhtInPlace(dst[:pad])
		sc := r.scale
		for i := 0; i < pad; i++ {
			work[i] = dst[i] * sc
		}
	}
	copy(dst[:pad], work[:pad])
}

// inverse computes dst = R^T(src) using work (len >= padDim).
func (r *srhtRotation) inverse(dst, src, work []float32) {
	pad := r.padDim
	copy(work[:pad], src[:pad])
	for round := r.rounds - 1; round >= 0; round-- {
		fwhtInPlace(work[:pad])
		sc := r.scale
		s := r.signs[round]
		ip := r.invP[round]
		for i := 0; i < pad; i++ {
			dst[i] = (work[ip[i]] * sc) * s[ip[i]]
		}
		copy(work[:pad], dst[:pad])
	}
}

func vecNormL2(x []float32) float32 {
	var sum float64
	for _, v := range x {
		fv := float64(v)
		sum += fv * fv
	}
	return float32(math.Sqrt(sum))
}

// PreparedQuery holds a rotated query vector and optional ADC lookup table
// reused across many zero-allocation ScorePrepared calls.
type PreparedQuery struct {
	Dim     int
	Bits    int
	PadDim  int
	RotQ    []float32 // MSE-rotated query (len PadDim)
	QJLProj []float32 // QJL-rotated query (len PadDim, for IPQuantizer)
	LUT     []float32 // Optional ADC LUT [PadDim * numLevels] for bits <= 4
}

// Quantizer implements deterministic MSE-optimal TurboQuant vector quantization
// using an O(d log d) Fast Walsh-Hadamard rotation and Gaussian Lloyd-Max codebooks.
type Quantizer struct {
	dim     int
	padDim  int
	bits    int
	seed    uint64
	cb      Codebook
	rot     *srhtRotation
	sqrtPad float32
	invSqrt float32
	pool    sync.Pool
}

type quantScratch struct {
	rot     []float32
	work    []float32
	indices []uint8
}

// NewQuantizer constructs a thread-safe, deterministic MSE Quantizer.
func NewQuantizer(dim, bits int, seed uint64) (*Quantizer, error) {
	if dim <= 0 {
		return nil, errors.New("turboquant: dim must be > 0")
	}
	cb, err := GetCodebook(bits)
	if err != nil {
		return nil, err
	}
	rot := newSRHTRotation(dim, 3, seed)
	pad := rot.padDim
	q := &Quantizer{
		dim:     dim,
		padDim:  pad,
		bits:    bits,
		seed:    seed,
		cb:      cb,
		rot:     rot,
		sqrtPad: float32(math.Sqrt(float64(pad))),
		invSqrt: float32(1.0 / math.Sqrt(float64(pad))),
	}
	q.pool.New = func() any {
		return &quantScratch{
			rot:     make([]float32, pad),
			work:    make([]float32, pad),
			indices: make([]uint8, pad),
		}
	}
	return q, nil
}

func (q *Quantizer) Dim() int         { return q.dim }
func (q *Quantizer) PadDim() int      { return q.padDim }
func (q *Quantizer) Bits() int        { return q.bits }
func (q *Quantizer) PackedBytes() int { return PackedSize(q.padDim, q.bits) }

// Quantize encodes x into caller-owned dst (len >= PackedBytes()) and returns ||x||_2.
func (q *Quantizer) Quantize(x []float32, dst []byte) (float32, error) {
	if len(x) != q.dim {
		return 0, errors.New("turboquant: input vector dimension mismatch")
	}
	need := q.PackedBytes()
	if len(dst) < need {
		return 0, errors.New("turboquant: packed destination buffer too small")
	}
	norm := vecNormL2(x)
	if norm == 0 || math.IsNaN(float64(norm)) || math.IsInf(float64(norm), 0) {
		clear(dst[:need])
		return 0, nil
	}
	sc := q.pool.Get().(*quantScratch)
	defer q.pool.Put(sc)

	q.rot.forward(sc.rot, x, sc.work)
	scale := q.sqrtPad / norm
	for i := 0; i < q.padDim; i++ {
		sc.indices[i] = q.cb.nearestIndex(sc.rot[i] * scale)
	}
	err := PackIndices(dst[:need], sc.indices[:q.padDim], q.bits)
	return norm, err
}

// Dequantize reconstructs the quantized vector scaled by norm into caller-owned dst.
func (q *Quantizer) Dequantize(code []byte, norm float32, dst []float32) error {
	if len(dst) != q.dim {
		return errors.New("turboquant: output vector dimension mismatch")
	}
	if norm == 0 {
		clear(dst)
		return nil
	}
	need := q.PackedBytes()
	if len(code) < need {
		return errors.New("turboquant: packed code too short")
	}
	sc := q.pool.Get().(*quantScratch)
	defer q.pool.Put(sc)

	if err := UnpackIndices(sc.indices[:q.padDim], code[:need], q.padDim, q.bits); err != nil {
		return err
	}
	scale := norm * q.invSqrt
	c := q.cb.Centroids
	for i := 0; i < q.padDim; i++ {
		sc.rot[i] = c[sc.indices[i]] * scale
	}
	q.rot.inverse(sc.rot, sc.rot, sc.work)
	copy(dst, sc.rot[:q.dim])
	return nil
}

// PrepareQuery rotates query vector q once and builds an ADC LUT for bits <= 4.
func (q *Quantizer) PrepareQuery(query []float32, dst *PreparedQuery) error {
	if len(query) != q.dim {
		return errors.New("turboquant: query dimension mismatch")
	}
	if dst == nil {
		return errors.New("turboquant: nil PreparedQuery destination")
	}
	pad := q.padDim
	if cap(dst.RotQ) < pad {
		dst.RotQ = make([]float32, pad)
	} else {
		dst.RotQ = dst.RotQ[:pad]
	}
	sc := q.pool.Get().(*quantScratch)
	defer q.pool.Put(sc)
	q.rot.forward(dst.RotQ, query, sc.work)

	invSqrt := q.invSqrt
	for i := 0; i < pad; i++ {
		dst.RotQ[i] *= invSqrt
	}
	dst.Dim = q.dim
	dst.Bits = q.bits
	dst.PadDim = pad

	if q.bits <= 4 {
		levels := len(q.cb.Centroids)
		lutLen := pad * levels
		if cap(dst.LUT) < lutLen {
			dst.LUT = make([]float32, lutLen)
		} else {
			dst.LUT = dst.LUT[:lutLen]
		}
		c := q.cb.Centroids
		for i := 0; i < pad; i++ {
			qi := dst.RotQ[i]
			base := i * levels
			for l := 0; l < levels; l++ {
				dst.LUT[base+l] = c[l] * qi
			}
		}
	} else {
		dst.LUT = dst.LUT[:0]
	}
	return nil
}

// ScorePrepared computes the ADC inner product estimate <x_hat, q> with 0 heap allocations.
func (q *Quantizer) ScorePrepared(code []byte, norm float32, pq *PreparedQuery) float32 {
	if norm == 0 || pq == nil || len(code) < q.PackedBytes() {
		return 0
	}
	return norm * scorePackedADC(code, q.padDim, q.bits, q.cb.Centroids, pq.RotQ, pq.LUT)
}

func scorePackedADC(code []byte, padDim, bits int, centroids, rotQ, lut []float32) float32 {
	var sum float32
	switch bits {
	case 1:
		if len(lut) >= padDim*2 {
			for i := 0; i < padDim; i++ {
				idx := int((code[i>>3] >> uint(i&7)) & 1)
				sum += lut[i*2+idx]
			}
			return sum
		}
		for i := 0; i < padDim; i++ {
			idx := (code[i>>3] >> uint(i&7)) & 1
			sum += centroids[idx] * rotQ[i]
		}
	case 2:
		if len(lut) >= padDim*4 {
			for i := 0; i < padDim; i++ {
				idx := int((code[i>>2] >> uint((i&3)*2)) & 0x03)
				sum += lut[i*4+idx]
			}
			return sum
		}
		for i := 0; i < padDim; i++ {
			idx := (code[i>>2] >> uint((i&3)*2)) & 0x03
			sum += centroids[idx] * rotQ[i]
		}
	case 4:
		if len(lut) >= padDim*16 {
			for i := 0; i < padDim; i++ {
				idx := int((code[i>>1] >> uint((i&1)*4)) & 0x0f)
				sum += lut[i*16+idx]
			}
			return sum
		}
		for i := 0; i < padDim; i++ {
			idx := (code[i>>1] >> uint((i&1)*4)) & 0x0f
			sum += centroids[idx] * rotQ[i]
		}
	case 8:
		for i := 0; i < padDim; i++ {
			sum += centroids[code[i]] * rotQ[i]
		}
	default:
		mask := uint32((1 << bits) - 1)
		levels := 1 << bits
		useLUT := bits <= 4 && len(lut) >= padDim*levels
		var acc uint32
		accBits := 0
		in := 0
		for i := 0; i < padDim; i++ {
			for accBits < bits {
				acc |= uint32(code[in]) << uint(accBits)
				in++
				accBits += 8
			}
			idx := int(acc & mask)
			acc >>= uint(bits)
			accBits -= bits
			if useLUT {
				sum += lut[i*levels+idx]
			} else {
				sum += centroids[idx] * rotQ[i]
			}
		}
	}
	return sum
}

// BatchScorePrepared scores a batch of packed vectors into caller-owned scoresOut.
func (q *Quantizer) BatchScorePrepared(codes [][]byte, norms []float32, pq *PreparedQuery, scoresOut []float32) error {
	n := len(codes)
	if len(norms) < n || len(scoresOut) < n {
		return errors.New("turboquant: BatchScorePrepared slice length mismatch")
	}
	for i := 0; i < n; i++ {
		scoresOut[i] = q.ScorePrepared(codes[i], norms[i], pq)
	}
	return nil
}

// ── Unbiased Inner-Product Quantizer (MSE + 1-bit QJL Residual) ───────────────

// IPCode holds an unbiased inner-product quantized vector.
type IPCode struct {
	MSEPacked []byte
	QJLSigns  []byte
	Norm      float32
	ResNorm   float32
}

// IPQuantizer implements TurboQuant Algorithm 2: for bits == 1 it uses pure
// 1-bit QJL; for bits in [2, 8] it combines (bits-1)-bit MSE quantization with
// a 1-bit QJL residual estimator so E[<x_hat + r_qjl, y>] == <x, y>.
type IPQuantizer struct {
	dim      int
	padDim   int
	bits     int
	mse      *Quantizer // nil when bits == 1
	qjlRot   *srhtRotation
	qjlScale float32 // sqrt(pi / (2 * padDim))
	pool     sync.Pool
}

type ipScratch struct {
	xRot    []float32
	res     []float32
	proj    []float32
	work    []float32
	indices []uint8
}

// NewIPQuantizer constructs a thread-safe unbiased inner-product quantizer.
func NewIPQuantizer(dim, bits int, seed uint64) (*IPQuantizer, error) {
	if dim <= 0 {
		return nil, errors.New("turboquant: dim must be > 0")
	}
	if bits < 1 || bits > 8 {
		return nil, errors.New("turboquant: bits must be in [1, 8]")
	}
	var mse *Quantizer
	var err error
	var pad int
	if bits > 1 {
		mse, err = NewQuantizer(dim, bits-1, seed)
		if err != nil {
			return nil, err
		}
		pad = mse.padDim
	} else {
		pad = nextPow2(dim)
	}
	qjlRot := newSRHTRotation(dim, 3, seed^0x9e3779b97f4a7c15)
	if qjlRot.padDim != pad {
		pad = qjlRot.padDim
	}
	// When bits > 1, residuals live in the rotated MSE coordinate space of length pad.
	if bits > 1 {
		qjlRot = newSRHTRotation(pad, 3, seed^0x9e3779b97f4a7c15)
	}
	ipq := &IPQuantizer{
		dim:      dim,
		padDim:   pad,
		bits:     bits,
		mse:      mse,
		qjlRot:   qjlRot,
		qjlScale: float32(math.Sqrt(math.Pi / (2.0 * float64(pad)))),
	}
	ipq.pool.New = func() any {
		return &ipScratch{
			xRot:    make([]float32, pad),
			res:     make([]float32, pad),
			proj:    make([]float32, pad),
			work:    make([]float32, pad),
			indices: make([]uint8, pad),
		}
	}
	return ipq, nil
}

func (q *IPQuantizer) Dim() int    { return q.dim }
func (q *IPQuantizer) PadDim() int { return q.padDim }
func (q *IPQuantizer) Bits() int   { return q.bits }

func (q *IPQuantizer) MSEPackedBytes() int {
	if q.mse == nil {
		return 0
	}
	return q.mse.PackedBytes()
}

func (q *IPQuantizer) QJLSignBytes() int {
	return (q.padDim + 7) / 8
}

// Quantize allocates and returns a new IPCode encoding x.
func (q *IPQuantizer) Quantize(x []float32) (IPCode, error) {
	code := IPCode{
		MSEPacked: make([]byte, q.MSEPackedBytes()),
		QJLSigns:  make([]byte, q.QJLSignBytes()),
	}
	err := q.QuantizeInto(x, &code)
	return code, err
}

// QuantizeInto encodes x into caller-owned dst buffers with 0 heap allocations.
func (q *IPQuantizer) QuantizeInto(x []float32, dst *IPCode) error {
	if len(x) != q.dim {
		return errors.New("turboquant: IPQuantizer input dimension mismatch")
	}
	if dst == nil {
		return errors.New("turboquant: nil IPCode destination")
	}
	mseNeed := q.MSEPackedBytes()
	qjlNeed := q.QJLSignBytes()
	if len(dst.MSEPacked) < mseNeed || len(dst.QJLSigns) < qjlNeed {
		return errors.New("turboquant: IPCode buffers too small")
	}

	norm := vecNormL2(x)
	dst.Norm = norm
	if norm == 0 || math.IsNaN(float64(norm)) || math.IsInf(float64(norm), 0) {
		clear(dst.MSEPacked[:mseNeed])
		clear(dst.QJLSigns[:qjlNeed])
		dst.Norm = 0
		dst.ResNorm = 0
		return nil
	}

	sc := q.pool.Get().(*ipScratch)
	defer q.pool.Put(sc)

	if q.mse == nil {
		// Pure 1-bit QJL estimator.
		q.qjlRot.forward(sc.proj, x, sc.work)
		packSignBits(dst.QJLSigns[:qjlNeed], sc.proj[:q.padDim])
		dst.ResNorm = norm
		return nil
	}

	// Stage 1: (bits-1)-bit MSE quantization in the rotated MSE domain.
	q.mse.rot.forward(sc.xRot, x, sc.work)
	scale := q.mse.sqrtPad / norm
	c := q.mse.cb.Centroids
	recScale := norm * q.mse.invSqrt
	for i := 0; i < q.padDim; i++ {
		idx := q.mse.cb.nearestIndex(sc.xRot[i] * scale)
		sc.indices[i] = idx
		sc.res[i] = sc.xRot[i] - c[idx]*recScale
	}
	if err := PackIndices(dst.MSEPacked[:mseNeed], sc.indices[:q.padDim], q.mse.bits); err != nil {
		return err
	}

	// Stage 2: 1-bit QJL projection of exact rotated-domain residual.
	resNorm := vecNormL2(sc.res[:q.padDim])
	dst.ResNorm = resNorm
	if resNorm == 0 {
		clear(dst.QJLSigns[:qjlNeed])
		return nil
	}
	q.qjlRot.forward(sc.proj, sc.res[:q.padDim], sc.work)
	packSignBits(dst.QJLSigns[:qjlNeed], sc.proj[:q.padDim])
	return nil
}

func packSignBits(dst []byte, v []float32) {
	clear(dst)
	for i, x := range v {
		if x >= 0 {
			dst[i>>3] |= 1 << uint(i&7)
		}
	}
}

func scoreQJLSigns(signs []byte, proj []float32, dim int) float32 {
	var sum float32
	fullBytes := dim >> 3
	for b := 0; b < fullBytes; b++ {
		sb := signs[b]
		base := b << 3
		if sb&0x01 != 0 {
			sum += proj[base]
		} else {
			sum -= proj[base]
		}
		if sb&0x02 != 0 {
			sum += proj[base+1]
		} else {
			sum -= proj[base+1]
		}
		if sb&0x04 != 0 {
			sum += proj[base+2]
		} else {
			sum -= proj[base+2]
		}
		if sb&0x08 != 0 {
			sum += proj[base+3]
		} else {
			sum -= proj[base+3]
		}
		if sb&0x10 != 0 {
			sum += proj[base+4]
		} else {
			sum -= proj[base+4]
		}
		if sb&0x20 != 0 {
			sum += proj[base+5]
		} else {
			sum -= proj[base+5]
		}
		if sb&0x40 != 0 {
			sum += proj[base+6]
		} else {
			sum -= proj[base+6]
		}
		if sb&0x80 != 0 {
			sum += proj[base+7]
		} else {
			sum -= proj[base+7]
		}
	}
	for i := fullBytes << 3; i < dim; i++ {
		if signs[i>>3]&(1<<uint(i&7)) != 0 {
			sum += proj[i]
		} else {
			sum -= proj[i]
		}
	}
	return sum
}

// PrepareQuery rotates query vector y into both MSE and QJL spaces once.
func (q *IPQuantizer) PrepareQuery(query []float32, dst *PreparedQuery) error {
	if len(query) != q.dim {
		return errors.New("turboquant: IPQuantizer query dimension mismatch")
	}
	if dst == nil {
		return errors.New("turboquant: nil PreparedQuery destination")
	}
	pad := q.padDim
	if cap(dst.QJLProj) < pad {
		dst.QJLProj = make([]float32, pad)
	} else {
		dst.QJLProj = dst.QJLProj[:pad]
	}

	sc := q.pool.Get().(*ipScratch)
	defer q.pool.Put(sc)

	if q.mse == nil {
		q.qjlRot.forward(dst.QJLProj, query, sc.work)
		dst.Dim = q.dim
		dst.Bits = q.bits
		dst.PadDim = pad
		dst.RotQ = dst.RotQ[:0]
		dst.LUT = dst.LUT[:0]
		return nil
	}

	// MSE prepare rotates query and builds LUT in RotQ/LUT.
	if err := q.mse.PrepareQuery(query, dst); err != nil {
		return err
	}
	// QJL residual query lives in the unscaled MSE-rotated space:
	// dst.RotQ was multiplied by invSqrt, so reconstruct exact R_mse(y) in sc.xRot.
	sqrtPad := q.mse.sqrtPad
	for i := 0; i < pad; i++ {
		sc.xRot[i] = dst.RotQ[i] * sqrtPad
	}
	q.qjlRot.forward(dst.QJLProj, sc.xRot[:pad], sc.work)
	dst.Bits = q.bits
	return nil
}

// ScorePrepared evaluates the unbiased inner product estimate <x, y> with 0 heap allocations.
func (q *IPQuantizer) ScorePrepared(code *IPCode, pq *PreparedQuery) float32 {
	if code == nil || pq == nil || code.Norm == 0 {
		return 0
	}
	var sum float32
	if q.mse != nil {
		sum = q.mse.ScorePrepared(code.MSEPacked, code.Norm, pq)
	}
	if code.ResNorm > 0 && len(code.QJLSigns) >= q.QJLSignBytes() && len(pq.QJLProj) >= q.padDim {
		sum += q.qjlScale * code.ResNorm * scoreQJLSigns(code.QJLSigns, pq.QJLProj, q.padDim)
	}
	return sum
}

// InnerProduct computes an unbiased inner-product estimate <x, y> without keeping a PreparedQuery.
func (q *IPQuantizer) InnerProduct(code *IPCode, query []float32) (float32, error) {
	var pq PreparedQuery
	if err := q.PrepareQuery(query, &pq); err != nil {
		return 0, err
	}
	return q.ScorePrepared(code, &pq), nil
}
