package sci

import (
	"math"
	"math/bits"
)

// Standard Salmon et al. (SC11) Random123 Philox4x32-10 constants.
const (
	philoxM0 uint32 = 0xD2511F53
	philoxM1 uint32 = 0xCD9E8D57
	philoxW0 uint32 = 0x9E3779B9
	philoxW1 uint32 = 0xBB67AE85
)

// Philox4x32Block computes one 128-bit (4x uint32) block of the counter-based
// Philox4x32-10 PRNG. Pure, stateless, and bit-exact with Random123 & C23.
func Philox4x32Block(ctr [4]uint32, key [2]uint32) [4]uint32 {
	c0, c1, c2, c3 := ctr[0], ctr[1], ctr[2], ctr[3]
	k0, k1 := key[0], key[1]
	for r := 0; r < 10; r++ {
		p0 := uint64(philoxM0) * uint64(c0)
		p1 := uint64(philoxM1) * uint64(c2)
		hi0, lo0 := uint32(p0>>32), uint32(p0)
		hi1, lo1 := uint32(p1>>32), uint32(p1)
		c0, c1, c2, c3 = hi1^c1^k0, lo1, hi0^c3^k1, lo0
		k0 += philoxW0
		k1 += philoxW1
	}
	return [4]uint32{c0, c1, c2, c3}
}

// Philox4x32 is a splittable, counter-based deterministic scientific PRNG
// implementing Philox4x32-10 for reproducible ML initialization, parallel
// Monte Carlo, and `kuda verify`.
type Philox4x32 struct {
	Key     [2]uint32
	Counter [4]uint32
	buf     [4]uint32
	bufIdx  int
}

// NewPhilox4x32 creates a deterministic Philox4x32-10 stream from a 64-bit seed.
func NewPhilox4x32(seed uint64) Philox4x32 {
	return Philox4x32{
		Key:    [2]uint32{uint32(seed), uint32(seed >> 32)},
		bufIdx: 4,
	}
}

// Split derives an independent, collision-free parallel substream keyed by
// streamID without mutating the parent stream's counter.
func (p *Philox4x32) Split(streamID uint64) Philox4x32 {
	// Mix parent key and streamID through one Philox4x32-10 bijection for avalanche.
	mixed := Philox4x32Block(
		[4]uint32{uint32(streamID), uint32(streamID >> 32), p.Counter[0], p.Counter[1]},
		p.Key,
	)
	return Philox4x32{
		Key:     [2]uint32{mixed[0] ^ mixed[2], mixed[1] ^ mixed[3]},
		Counter: [4]uint32{0, 0, p.Counter[2] + 1, p.Counter[3]},
		bufIdx:  4,
	}
}

// Seek jumps to an exact 128-bit block counter in O(1) time.
func (p *Philox4x32) Seek(ctr [4]uint32) {
	p.Counter = ctr
	p.bufIdx = 4
}

func (p *Philox4x32) incCounter(blocks uint64) {
	c0, carry := bits.Add32(p.Counter[0], uint32(blocks), 0)
	c1, carry := bits.Add32(p.Counter[1], uint32(blocks>>32), carry)
	c2, carry := bits.Add32(p.Counter[2], 0, carry)
	c3, _ := bits.Add32(p.Counter[3], 0, carry)
	p.Counter = [4]uint32{c0, c1, c2, c3}
}

// NextBlock produces the next 4 deterministic uint32 words.
func (p *Philox4x32) NextBlock() [4]uint32 {
	out := Philox4x32Block(p.Counter, p.Key)
	p.incCounter(1)
	return out
}

// NextUint32 returns the next deterministic uint32 word.
func (p *Philox4x32) NextUint32() uint32 {
	if p.bufIdx >= 4 {
		p.buf = p.NextBlock()
		p.bufIdx = 0
	}
	v := p.buf[p.bufIdx]
	p.bufIdx++
	return v
}

// NextUint64 returns the next deterministic uint64 word.
func (p *Philox4x32) NextUint64() uint64 {
	lo := uint64(p.NextUint32())
	hi := uint64(p.NextUint32())
	return lo | (hi << 32)
}

// Float32 returns a deterministic uniform float32 in [0, 1).
func (p *Philox4x32) Float32() float32 {
	return float32(p.NextUint32()>>8) * (1.0 / 16777216.0)
}

// Float64 returns a deterministic uniform float64 in [0, 1) with 53-bit precision.
func (p *Philox4x32) Float64() float64 {
	return float64(p.NextUint64()>>11) * (1.0 / 9007199254740992.0)
}

// FillUint32 fills dst with deterministic Philox4x32-10 words using the active
// backend (8-lane AVX2 Plan 9 `.s` kernel on amd64 !race !purego). Zero allocs.
func (p *Philox4x32) FillUint32(dst []uint32) {
	p.fillUint32Impl(dst, false)
}

// FillUint32PureGo is the pure-Go reference implementation of FillUint32.
func (p *Philox4x32) FillUint32PureGo(dst []uint32) {
	p.fillUint32Impl(dst, true)
}

func (p *Philox4x32) fillUint32Impl(dst []uint32, forcePureGo bool) {
	i := 0
	// Drain any buffered words first
	for i < len(dst) && p.bufIdx < 4 {
		dst[i] = p.buf[p.bufIdx]
		p.bufIdx++
		i++
	}
	rem := len(dst) - i
	nblocks := rem / 4
	if nblocks > 0 {
		out := dst[i : i+nblocks*4]
		if forcePureGo {
			pureGoPhiloxFillU32(out, nblocks, p.Counter[0], p.Counter[1], p.Counter[2], p.Counter[3], p.Key[0], p.Key[1])
		} else {
			philoxFillU32Kernel(out, nblocks, p.Counter[0], p.Counter[1], p.Counter[2], p.Counter[3], p.Key[0], p.Key[1])
		}
		p.incCounter(uint64(nblocks))
		i += nblocks * 4
	}
	for i < len(dst) {
		dst[i] = p.NextUint32()
		i++
	}
}

// FillUniformF32 fills dst with uniform [0, 1) float32 values (zero alloc).
func (p *Philox4x32) FillUniformF32(dst []float32) {
	const scale = float32(1.0 / 16777216.0)
	for i := range dst {
		dst[i] = float32(p.NextUint32()>>8) * scale
	}
}

// FillNormalF32 fills dst with standard normal N(0, 1) float32 values using
// Box-Muller transform (zero alloc).
func (p *Philox4x32) FillNormalF32(dst []float32) {
	const twoPi = 2.0 * math.Pi
	for i := 0; i < len(dst); i += 2 {
		u1 := float64(p.NextUint32()>>8+1) * (1.0 / 16777217.0)
		u2 := float64(p.NextUint32()>>8) * (1.0 / 16777216.0)
		r := math.Sqrt(-2.0 * math.Log(u1))
		s, c := math.Sincos(twoPi * u2)
		dst[i] = float32(r * c)
		if i+1 < len(dst) {
			dst[i+1] = float32(r * s)
		}
	}
}

// PCG64 implements the 128-bit-state PCG-XSL-RR-128/64 PRNG (O'Neill, 2014),
// bit-exact with c23/kuda_sci.h `kuda_pcg64_t`. Supports O(log N) Advance and Split.
type PCG64 struct {
	StateHi uint64
	StateLo uint64
	IncHi   uint64
	IncLo   uint64
}

const (
	pcg64MultHi uint64 = 0x2360ED051FC65DA4
	pcg64MultLo uint64 = 0x4385DF649FCCF645
)

func u128Add(aHi, aLo, bHi, bLo uint64) (uint64, uint64) {
	lo, carry := bits.Add64(aLo, bLo, 0)
	hi, _ := bits.Add64(aHi, bHi, carry)
	return hi, lo
}

func u128Mul(aHi, aLo, bHi, bLo uint64) (uint64, uint64) {
	hi, lo := bits.Mul64(aLo, bLo)
	hi += aHi*bLo + aLo*bHi
	return hi, lo
}

// NewPCG64 seeds a PCG64 generator with a 128-bit seed and 128-bit stream selector.
func NewPCG64(seedHi, seedLo, seqHi, seqLo uint64) PCG64 {
	incHi := (seqHi << 1) | (seqLo >> 63)
	incLo := (seqLo << 1) | 1
	g := PCG64{IncHi: incHi, IncLo: incLo}
	_ = g.NextUint64()
	g.StateHi, g.StateLo = u128Add(g.StateHi, g.StateLo, seedHi, seedLo)
	_ = g.NextUint64()
	return g
}

// NextUint64 advances the 128-bit LCG state and returns the XSL-RR output word.
func (g *PCG64) NextUint64() uint64 {
	mHi, mLo := u128Mul(g.StateHi, g.StateLo, pcg64MultHi, pcg64MultLo)
	g.StateHi, g.StateLo = u128Add(mHi, mLo, g.IncHi, g.IncLo)
	x := g.StateHi ^ g.StateLo
	rot := uint(g.StateHi >> 58)
	return bits.RotateLeft64(x, -int(rot))
}

// Float64 returns a uniform float64 in [0, 1) with 53-bit precision.
func (g *PCG64) Float64() float64 {
	return float64(g.NextUint64()>>11) * (1.0 / 9007199254740992.0)
}

// Float32 returns a uniform float32 in [0, 1).
func (g *PCG64) Float32() float32 {
	return float32(g.NextUint64()>>40) * (1.0 / 16777216.0)
}

// Advance jumps the PCG64 state forward by delta steps in O(log delta) time
// (Brown's LCG jump-ahead algorithm), matching calling NextUint64() delta times.
func (g *PCG64) Advance(deltaHi, deltaLo uint64) {
	accMultHi, accMultLo := uint64(0), uint64(1)
	accPlusHi, accPlusLo := uint64(0), uint64(0)
	curMultHi, curMultLo := pcg64MultHi, pcg64MultLo
	curPlusHi, curPlusLo := g.IncHi, g.IncLo

	dHi, dLo := deltaHi, deltaLo
	for dHi != 0 || dLo != 0 {
		if dLo&1 != 0 {
			accMultHi, accMultLo = u128Mul(accMultHi, accMultLo, curMultHi, curMultLo)
			pHi, pLo := u128Mul(accPlusHi, accPlusLo, curMultHi, curMultLo)
			accPlusHi, accPlusLo = u128Add(pHi, pLo, curPlusHi, curPlusLo)
		}
		// curPlus = (curMult + 1) * curPlus
		m1Hi, m1Lo := u128Add(curMultHi, curMultLo, 0, 1)
		curPlusHi, curPlusLo = u128Mul(m1Hi, m1Lo, curPlusHi, curPlusLo)
		curMultHi, curMultLo = u128Mul(curMultHi, curMultLo, curMultHi, curMultLo)
		dLo = (dLo >> 1) | (dHi << 63)
		dHi >>= 1
	}
	sHi, sLo := u128Mul(accMultHi, accMultLo, g.StateHi, g.StateLo)
	g.StateHi, g.StateLo = u128Add(sHi, sLo, accPlusHi, accPlusLo)
}

// Split derives an independent child PCG64 stream with a distinct odd increment.
func (g *PCG64) Split(stream uint64) PCG64 {
	sLo := g.NextUint64()
	sHi := g.NextUint64()
	return NewPCG64(sHi, sLo, g.IncHi^stream, g.IncLo^(stream*0x9E3779B97F4A7C15))
}
