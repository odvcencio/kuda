package turboquant

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"sync"
)

// SelectOutlierChannels ranks channels by sample variance across calibration
// samples and returns the top-k channel indices sorted ascending.
func SelectOutlierChannels(samples [][]float32, k int) []int {
	if len(samples) == 0 || k <= 0 {
		return nil
	}
	dim := len(samples[0])
	if dim == 0 {
		return nil
	}
	if k > dim {
		k = dim
	}
	mean := make([]float64, dim)
	valid := 0
	for _, s := range samples {
		if len(s) != dim {
			continue
		}
		valid++
		for j, v := range s {
			mean[j] += float64(v)
		}
	}
	if valid == 0 {
		return nil
	}
	invN := 1.0 / float64(valid)
	for j := range mean {
		mean[j] *= invN
	}
	vars := make([]float64, dim)
	for _, s := range samples {
		if len(s) != dim {
			continue
		}
		for j, v := range s {
			d := float64(v) - mean[j]
			vars[j] += d * d
		}
	}
	type chanVar struct {
		idx int
		v   float64
	}
	items := make([]chanVar, dim)
	for j := 0; j < dim; j++ {
		items[j] = chanVar{idx: j, v: vars[j]}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].v != items[j].v {
			return items[i].v > items[j].v
		}
		return items[i].idx < items[j].idx
	})
	out := make([]int, k)
	for i := 0; i < k; i++ {
		out[i] = items[i].idx
	}
	sort.Ints(out)
	return out
}

// SplitIPQuantizer partitions dimensions into high-variance outlier channels
// and regular channels, realizing fractional bit widths (e.g. 2.5-bit LLM keys:
// 32 outlier channels at 4 bits + 96 regular channels at 2 bits over head_dim=128).
type SplitIPQuantizer struct {
	dim         int
	outlierIdx  []int
	regularIdx  []int
	outlierQ    *IPQuantizer
	regularQ    *IPQuantizer
	outlierBits int
	regularBits int
	pool        sync.Pool
}

// SplitIPCode holds the two disjoint quantized channel sub-vectors.
type SplitIPCode struct {
	Outlier IPCode
	Regular IPCode
}

// SplitPreparedQuery holds prepared query projections for both channel partitions.
type SplitPreparedQuery struct {
	Outlier PreparedQuery
	Regular PreparedQuery
}

type splitScratch struct {
	outBuf []float32
	regBuf []float32
}

// NewSplitIPQuantizer constructs a fractional bit-width split-channel IP quantizer.
func NewSplitIPQuantizer(dim int, outlierChannels []int, outlierBits, regularBits int, seed uint64) (*SplitIPQuantizer, error) {
	if dim <= 0 {
		return nil, errors.New("turboquant: dim must be > 0")
	}
	seen := make([]bool, dim)
	var outIdx []int
	for _, ch := range outlierChannels {
		if ch < 0 || ch >= dim {
			return nil, errors.New("turboquant: outlier channel index out of range")
		}
		if !seen[ch] {
			seen[ch] = true
			outIdx = append(outIdx, ch)
		}
	}
	sort.Ints(outIdx)
	var regIdx []int
	for i := 0; i < dim; i++ {
		if !seen[i] {
			regIdx = append(regIdx, i)
		}
	}
	var outQ, regQ *IPQuantizer
	var err error
	if len(outIdx) > 0 {
		outQ, err = NewIPQuantizer(len(outIdx), outlierBits, seed)
		if err != nil {
			return nil, err
		}
	}
	if len(regIdx) > 0 {
		regQ, err = NewIPQuantizer(len(regIdx), regularBits, seed^0xd6e8feb86659fd93)
		if err != nil {
			return nil, err
		}
	}
	sq := &SplitIPQuantizer{
		dim:         dim,
		outlierIdx:  outIdx,
		regularIdx:  regIdx,
		outlierQ:    outQ,
		regularQ:    regQ,
		outlierBits: outlierBits,
		regularBits: regularBits,
	}
	sq.pool.New = func() any {
		return &splitScratch{
			outBuf: make([]float32, len(outIdx)),
			regBuf: make([]float32, len(regIdx)),
		}
	}
	return sq, nil
}

// EffectiveBits returns the average bits per original dimension.
func (s *SplitIPQuantizer) EffectiveBits() float64 {
	return float64(len(s.outlierIdx)*s.outlierBits+len(s.regularIdx)*s.regularBits) / float64(s.dim)
}

func (s *SplitIPQuantizer) Quantize(x []float32) (SplitIPCode, error) {
	if len(x) != s.dim {
		return SplitIPCode{}, errors.New("turboquant: SplitIPQuantizer input dimension mismatch")
	}
	var code SplitIPCode
	var err error
	sc := s.pool.Get().(*splitScratch)
	defer s.pool.Put(sc)
	if s.outlierQ != nil {
		for i, idx := range s.outlierIdx {
			sc.outBuf[i] = x[idx]
		}
		code.Outlier, err = s.outlierQ.Quantize(sc.outBuf)
		if err != nil {
			return SplitIPCode{}, err
		}
	}
	if s.regularQ != nil {
		for i, idx := range s.regularIdx {
			sc.regBuf[i] = x[idx]
		}
		code.Regular, err = s.regularQ.Quantize(sc.regBuf)
		if err != nil {
			return SplitIPCode{}, err
		}
	}
	return code, nil
}

func (s *SplitIPQuantizer) PrepareQuery(q []float32, dst *SplitPreparedQuery) error {
	if len(q) != s.dim {
		return errors.New("turboquant: SplitIPQuantizer query dimension mismatch")
	}
	sc := s.pool.Get().(*splitScratch)
	defer s.pool.Put(sc)
	if s.outlierQ != nil {
		for i, idx := range s.outlierIdx {
			sc.outBuf[i] = q[idx]
		}
		if err := s.outlierQ.PrepareQuery(sc.outBuf, &dst.Outlier); err != nil {
			return err
		}
	}
	if s.regularQ != nil {
		for i, idx := range s.regularIdx {
			sc.regBuf[i] = q[idx]
		}
		if err := s.regularQ.PrepareQuery(sc.regBuf, &dst.Regular); err != nil {
			return err
		}
	}
	return nil
}

func (s *SplitIPQuantizer) ScorePrepared(code *SplitIPCode, pq *SplitPreparedQuery) float32 {
	var sum float32
	if s.outlierQ != nil {
		sum += s.outlierQ.ScorePrepared(&code.Outlier, &pq.Outlier)
	}
	if s.regularQ != nil {
		sum += s.regularQ.ScorePrepared(&code.Regular, &pq.Regular)
	}
	return sum
}

// ── Quantized Append-Only KV Cache Page ───────────────────────────────────────

const kvMagic = "TJKV\x01"

// KVCachePage stores append-only quantized keys (unbiased IPQuantizer) and
// values (MSE Quantizer) in flat contiguous slabs with zero per-token allocations.
type KVCachePage struct {
	keyDim   int
	keyBits  int
	valDim   int
	valBits  int
	capacity int
	seed     uint64
	length   int

	keyQ *IPQuantizer
	valQ *Quantizer

	keyMSEBytes int
	keyQJLBytes int
	valBytes    int

	keyMSE      []byte
	keyQJL      []byte
	keyNorms    []float32
	keyResNorms []float32
	valPacked   []byte
	valNorms    []float32

	scratchPool sync.Pool
}

type kvScratch struct {
	pq     PreparedQuery
	scores []float32
	tmpVal []float32
}

// NewKVCachePage creates a fixed-capacity quantized KV cache page.
func NewKVCachePage(keyDim, keyBits, valDim, valBits, capacity int, seed uint64) (*KVCachePage, error) {
	if capacity <= 0 {
		return nil, errors.New("turboquant: KVCachePage capacity must be > 0")
	}
	keyQ, err := NewIPQuantizer(keyDim, keyBits, seed)
	if err != nil {
		return nil, err
	}
	valQ, err := NewQuantizer(valDim, valBits, seed^0x517cc1b727220a95)
	if err != nil {
		return nil, err
	}
	km := keyQ.MSEPackedBytes()
	kq := keyQ.QJLSignBytes()
	vb := valQ.PackedBytes()
	p := &KVCachePage{
		keyDim:      keyDim,
		keyBits:     keyBits,
		valDim:      valDim,
		valBits:     valBits,
		capacity:    capacity,
		seed:        seed,
		keyQ:        keyQ,
		valQ:        valQ,
		keyMSEBytes: km,
		keyQJLBytes: kq,
		valBytes:    vb,
		keyMSE:      make([]byte, capacity*km),
		keyQJL:      make([]byte, capacity*kq),
		keyNorms:    make([]float32, capacity),
		keyResNorms: make([]float32, capacity),
		valPacked:   make([]byte, capacity*vb),
		valNorms:    make([]float32, capacity),
	}
	p.scratchPool.New = func() any {
		return &kvScratch{
			scores: make([]float32, capacity),
			tmpVal: make([]float32, valDim),
		}
	}
	return p, nil
}

func (p *KVCachePage) Len() int      { return p.length }
func (p *KVCachePage) Capacity() int { return p.capacity }

// StorageBytes returns the exact quantized slab footprint in bytes.
func (p *KVCachePage) StorageBytes() int {
	return len(p.keyMSE) + len(p.keyQJL) + len(p.valPacked) +
		(len(p.keyNorms)+len(p.keyResNorms)+len(p.valNorms))*4
}

// Append quantizes and appends one (key, value) token pair with 0 heap allocations.
func (p *KVCachePage) Append(k, v []float32) error {
	if p.length >= p.capacity {
		return errors.New("turboquant: KVCachePage full")
	}
	idx := p.length
	code := IPCode{
		MSEPacked: p.keyMSE[idx*p.keyMSEBytes : (idx+1)*p.keyMSEBytes],
		QJLSigns:  p.keyQJL[idx*p.keyQJLBytes : (idx+1)*p.keyQJLBytes],
	}
	if err := p.keyQ.QuantizeInto(k, &code); err != nil {
		return err
	}
	vNorm, err := p.valQ.Quantize(v, p.valPacked[idx*p.valBytes:(idx+1)*p.valBytes])
	if err != nil {
		return err
	}
	p.keyNorms[idx] = code.Norm
	p.keyResNorms[idx] = code.ResNorm
	p.valNorms[idx] = vNorm
	p.length++
	return nil
}

// ScoreKeys computes unbiased attention logits <q, k_t> for all appended tokens
// into caller-owned scoresOut (len >= Len()).
func (p *KVCachePage) ScoreKeys(q []float32, scoresOut []float32) error {
	if len(scoresOut) < p.length {
		return errors.New("turboquant: ScoreKeys output slice too small")
	}
	sc := p.scratchPool.Get().(*kvScratch)
	defer p.scratchPool.Put(sc)
	if err := p.keyQ.PrepareQuery(q, &sc.pq); err != nil {
		return err
	}
	for i := 0; i < p.length; i++ {
		code := IPCode{
			MSEPacked: p.keyMSE[i*p.keyMSEBytes : (i+1)*p.keyMSEBytes],
			QJLSigns:  p.keyQJL[i*p.keyQJLBytes : (i+1)*p.keyQJLBytes],
			Norm:      p.keyNorms[i],
			ResNorm:   p.keyResNorms[i],
		}
		scoresOut[i] = p.keyQ.ScorePrepared(&code, &sc.pq)
	}
	return nil
}

// AttentionOutput computes softmax(scale * <q, K>) * V directly into caller-owned out.
func (p *KVCachePage) AttentionOutput(q []float32, scale float32, out []float32) error {
	if len(out) != p.valDim {
		return errors.New("turboquant: AttentionOutput output dimension mismatch")
	}
	clear(out)
	if p.length == 0 {
		return nil
	}
	sc := p.scratchPool.Get().(*kvScratch)
	defer p.scratchPool.Put(sc)

	if err := p.keyQ.PrepareQuery(q, &sc.pq); err != nil {
		return err
	}
	maxScore := float32(-math.MaxFloat32)
	for i := 0; i < p.length; i++ {
		code := IPCode{
			MSEPacked: p.keyMSE[i*p.keyMSEBytes : (i+1)*p.keyMSEBytes],
			QJLSigns:  p.keyQJL[i*p.keyQJLBytes : (i+1)*p.keyQJLBytes],
			Norm:      p.keyNorms[i],
			ResNorm:   p.keyResNorms[i],
		}
		s := p.keyQ.ScorePrepared(&code, &sc.pq) * scale
		sc.scores[i] = s
		if s > maxScore {
			maxScore = s
		}
	}

	var denom float64
	for i := 0; i < p.length; i++ {
		w := math.Exp(float64(sc.scores[i] - maxScore))
		sc.scores[i] = float32(w)
		denom += w
	}
	invDenom := float32(1.0 / denom)
	for i := 0; i < p.length; i++ {
		w := sc.scores[i] * invDenom
		if w == 0 {
			continue
		}
		if err := p.valQ.Dequantize(p.valPacked[i*p.valBytes:(i+1)*p.valBytes], p.valNorms[i], sc.tmpVal); err != nil {
			return err
		}
		for j := 0; j < p.valDim; j++ {
			out[j] += w * sc.tmpVal[j]
		}
	}
	return nil
}

// MarshalBinary serializes the page header and populated quantized slabs.
func (p *KVCachePage) MarshalBinary() ([]byte, error) {
	n := p.length
	hdrSize := len(kvMagic) + 6*4 + 8
	bodySize := n * (p.keyMSEBytes + p.keyQJLBytes + p.valBytes + 12)
	buf := make([]byte, hdrSize+bodySize)
	off := copy(buf, kvMagic)
	binary.LittleEndian.PutUint32(buf[off:], uint32(p.keyDim))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], uint32(p.keyBits))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], uint32(p.valDim))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], uint32(p.valBits))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], uint32(p.capacity))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], uint32(n))
	off += 4
	binary.LittleEndian.PutUint64(buf[off:], p.seed)
	off += 8

	off += copy(buf[off:], p.keyMSE[:n*p.keyMSEBytes])
	off += copy(buf[off:], p.keyQJL[:n*p.keyQJLBytes])
	off += copy(buf[off:], p.valPacked[:n*p.valBytes])
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(buf[off:], math.Float32bits(p.keyNorms[i]))
		off += 4
	}
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(buf[off:], math.Float32bits(p.keyResNorms[i]))
		off += 4
	}
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(buf[off:], math.Float32bits(p.valNorms[i]))
		off += 4
	}
	return buf, nil
}

// UnmarshalBinary reconstructs a KVCachePage from bytes emitted by MarshalBinary.
func (p *KVCachePage) UnmarshalBinary(data []byte) error {
	hdrSize := len(kvMagic) + 6*4 + 8
	if len(data) < hdrSize || string(data[:len(kvMagic)]) != kvMagic {
		return errors.New("turboquant: invalid KVCachePage binary header")
	}
	off := len(kvMagic)
	keyDim := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	keyBits := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	valDim := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	valBits := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	capacity := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	n := int(binary.LittleEndian.Uint32(data[off:]))
	off += 4
	seed := binary.LittleEndian.Uint64(data[off:])
	off += 8

	if n < 0 || capacity <= 0 || n > capacity {
		return errors.New("turboquant: invalid KVCachePage length/capacity")
	}
	fresh, err := NewKVCachePage(keyDim, keyBits, valDim, valBits, capacity, seed)
	if err != nil {
		return err
	}
	need := hdrSize + n*(fresh.keyMSEBytes+fresh.keyQJLBytes+fresh.valBytes+12)
	if len(data) != need {
		return errors.New("turboquant: KVCachePage binary size mismatch")
	}
	fresh.length = n
	off += copy(fresh.keyMSE[:n*fresh.keyMSEBytes], data[off:off+n*fresh.keyMSEBytes])
	off += copy(fresh.keyQJL[:n*fresh.keyQJLBytes], data[off:off+n*fresh.keyQJLBytes])
	off += copy(fresh.valPacked[:n*fresh.valBytes], data[off:off+n*fresh.valBytes])
	for i := 0; i < n; i++ {
		fresh.keyNorms[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
		off += 4
	}
	for i := 0; i < n; i++ {
		fresh.keyResNorms[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
		off += 4
	}
	for i := 0; i < n; i++ {
		fresh.valNorms[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
		off += 4
	}
	p.keyDim = fresh.keyDim
	p.keyBits = fresh.keyBits
	p.valDim = fresh.valDim
	p.valBits = fresh.valBits
	p.capacity = fresh.capacity
	p.seed = fresh.seed
	p.length = fresh.length
	p.keyQ = fresh.keyQ
	p.valQ = fresh.valQ
	p.keyMSEBytes = fresh.keyMSEBytes
	p.keyQJLBytes = fresh.keyQJLBytes
	p.valBytes = fresh.valBytes
	p.keyMSE = fresh.keyMSE
	p.keyQJL = fresh.keyQJL
	p.keyNorms = fresh.keyNorms
	p.keyResNorms = fresh.keyResNorms
	p.valPacked = fresh.valPacked
	p.valNorms = fresh.valNorms
	p.scratchPool = sync.Pool{
		New: func() any {
			return &kvScratch{
				scores: make([]float32, capacity),
				tmpVal: make([]float32, valDim),
			}
		},
	}
	return nil
}
