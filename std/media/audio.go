package media

import (
	"encoding/binary"
	"math"
	"sync/atomic"
)

// AudioFrame carries a coarse audio block (e.g. 10-20 ms of PCM samples).
type AudioFrame struct {
	SampleRate int
	Channels   int
	Samples    int
	DataI16    []int16
	DataF32    []float32
}

// ── IMA-ADPCM 4:1 Real-Time Audio Codec ───────────────────────────────────────

var imaIndexTable = [16]int{
	-1, -1, -1, -1, 2, 4, 6, 8,
	-1, -1, -1, -1, 2, 4, 6, 8,
}

var imaStepTable = [89]int32{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17,
	19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118,
	130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
	337, 371, 408, 449, 494, 544, 598, 658, 724, 796,
	876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358,
	5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

// IMAState maintains predictor and step-index state across encoded/decoded blocks.
type IMAState struct {
	Predictor int32
	Index     int
}

// EncodeIMAADPCMSample encodes a single 16-bit PCM sample into a 4-bit nibble.
func EncodeIMAADPCMSample(sample int16, st *IMAState) uint8 {
	step := imaStepTable[st.Index]
	diff := int32(sample) - st.Predictor
	var nib uint8
	if diff < 0 {
		nib = 8
		diff = -diff
	}
	vpdiff := step >> 3
	if diff >= step {
		nib |= 4
		diff -= step
		vpdiff += step
	}
	if diff >= step>>1 {
		nib |= 2
		diff -= step >> 1
		vpdiff += step >> 1
	}
	if diff >= step>>2 {
		nib |= 1
		vpdiff += step >> 2
	}
	if nib&8 != 0 {
		st.Predictor -= vpdiff
	} else {
		st.Predictor += vpdiff
	}
	if st.Predictor > 32767 {
		st.Predictor = 32767
	} else if st.Predictor < -32768 {
		st.Predictor = -32768
	}
	st.Index += imaIndexTable[nib]
	if st.Index < 0 {
		st.Index = 0
	} else if st.Index > 88 {
		st.Index = 88
	}
	return nib
}

// DecodeIMAADPCMSample decodes a 4-bit IMA-ADPCM nibble back to 16-bit PCM.
func DecodeIMAADPCMSample(nib uint8, st *IMAState) int16 {
	step := imaStepTable[st.Index]
	vpdiff := step >> 3
	if nib&4 != 0 {
		vpdiff += step
	}
	if nib&2 != 0 {
		vpdiff += step >> 1
	}
	if nib&1 != 0 {
		vpdiff += step >> 2
	}
	if nib&8 != 0 {
		st.Predictor -= vpdiff
	} else {
		st.Predictor += vpdiff
	}
	if st.Predictor > 32767 {
		st.Predictor = 32767
	} else if st.Predictor < -32768 {
		st.Predictor = -32768
	}
	st.Index += imaIndexTable[nib&0x0f]
	if st.Index < 0 {
		st.Index = 0
	} else if st.Index > 88 {
		st.Index = 88
	}
	return int16(st.Predictor)
}

// EncodeIMAADPCM packs mono 16-bit PCM samples into 4-bit nibbles (2 samples/byte).
func EncodeIMAADPCM(dst []byte, pcm []int16, st *IMAState) (int, error) {
	need := (len(pcm) + 1) / 2
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	clear(dst[:need])
	for i, s := range pcm {
		n := EncodeIMAADPCMSample(s, st)
		if i&1 == 0 {
			dst[i>>1] = n & 0x0f
		} else {
			dst[i>>1] |= (n & 0x0f) << 4
		}
	}
	return need, nil
}

// DecodeIMAADPCM expands packed 4-bit IMA-ADPCM bytes into dst PCM samples.
func DecodeIMAADPCM(dst []int16, src []byte, st *IMAState) (int, error) {
	need := (len(dst) + 1) / 2
	if len(src) < need {
		return 0, ErrTruncated
	}
	for i := range dst {
		var n uint8
		if i&1 == 0 {
			n = src[i>>1] & 0x0f
		} else {
			n = (src[i>>1] >> 4) & 0x0f
		}
		dst[i] = DecodeIMAADPCMSample(n, st)
	}
	return len(dst), nil
}

// ── Fixed-Order LPC + Golomb-Rice Lossless Audio Codec (FLAC-family core) ─────

func zigzagEncodeI32(v int32) uint32 {
	return uint32((v << 1) ^ (v >> 31))
}

func zigzagDecodeI32(u uint32) int32 {
	return int32((u >> 1) ^ -(u & 1))
}

func lpcPredict(samples []int16, idx, order int) int32 {
	switch order {
	case 0:
		return 0
	case 1:
		return int32(samples[idx-1])
	case 2:
		return 2*int32(samples[idx-1]) - int32(samples[idx-2])
	case 3:
		return 3*int32(samples[idx-1]) - 3*int32(samples[idx-2]) + int32(samples[idx-3])
	default:
		return 4*int32(samples[idx-1]) - 6*int32(samples[idx-2]) + 4*int32(samples[idx-3]) - int32(samples[idx-4])
	}
}

// EncodeLPCFrame losslessly compresses mono int16 PCM samples using the best
// fixed LPC order (0..4) and Golomb-Rice parameter k (0..14).
func EncodeLPCFrame(dst []byte, pcm []int16) (int, error) {
	n := len(pcm)
	if n == 0 || n > 65535 {
		return 0, ErrInvalidFormat
	}
	if len(dst) < 6 {
		return 0, ErrBufferTooSmall
	}
	// Select best fixed predictor order (0..min(4, n)).
	maxOrder := 4
	if maxOrder > n {
		maxOrder = n
	}
	bestOrder := 0
	bestSum := uint64(math.MaxUint64)
	for ord := 0; ord <= maxOrder; ord++ {
		var sum uint64
		for i := ord; i < n; i++ {
			r := int32(pcm[i]) - lpcPredict(pcm, i, ord)
			sum += uint64(zigzagEncodeI32(r))
		}
		if sum < bestSum {
			bestSum = sum
			bestOrder = ord
		}
	}
	resCount := n - bestOrder
	bestK := 0
	if resCount > 0 {
		avg := bestSum / uint64(resCount)
		for bestK < 14 && (uint64(1)<<uint(bestK)) < avg {
			bestK++
		}
	}

	binary.LittleEndian.PutUint16(dst[0:2], uint16(n))
	dst[2] = byte(bestOrder)
	dst[3] = byte(bestK)
	off := 4
	for i := 0; i < bestOrder; i++ {
		if off+2 > len(dst) {
			return 0, ErrBufferTooSmall
		}
		binary.LittleEndian.PutUint16(dst[off:off+2], uint16(pcm[i]))
		off += 2
	}
	bw := NewBitWriter(dst[off:])
	for i := bestOrder; i < n; i++ {
		r := int32(pcm[i]) - lpcPredict(pcm, i, bestOrder)
		if err := bw.WriteRice(zigzagEncodeI32(r), bestK); err != nil {
			return 0, err
		}
	}
	if err := bw.ByteAlign(); err != nil {
		return 0, err
	}
	return off + bw.BytesWritten(), nil
}

// DecodeLPCFrame losslessly reconstructs mono int16 PCM samples from EncodeLPCFrame output.
func DecodeLPCFrame(dst []int16, src []byte) (int, error) {
	if len(src) < 4 {
		return 0, ErrTruncated
	}
	n := int(binary.LittleEndian.Uint16(src[0:2]))
	order := int(src[2])
	k := int(src[3])
	if n == 0 || order > 4 || order > n || k > 14 {
		return 0, ErrInvalidFormat
	}
	if len(dst) < n {
		return 0, ErrBufferTooSmall
	}
	off := 4
	if off+order*2 > len(src) {
		return 0, ErrTruncated
	}
	for i := 0; i < order; i++ {
		dst[i] = int16(binary.LittleEndian.Uint16(src[off : off+2]))
		off += 2
	}
	br := NewBitReader(src[off:])
	for i := order; i < n; i++ {
		u, err := br.ReadRice(k)
		if err != nil {
			return 0, err
		}
		dst[i] = int16(lpcPredict(dst, i, order) + zigzagDecodeI32(u))
	}
	return n, nil
}

// ── MDCT / IMDCT (Princen-Bradley Sine Window) ────────────────────────────────

// MDCT computes N frequency coefficients from 2*N windowed time samples into dst (len N).
func MDCT(dst, src []float64) {
	n := len(dst)
	if len(src) < 2*n || n == 0 {
		return
	}
	twoN := float64(2 * n)
	nHalf := float64(n) * 0.5
	for k := 0; k < n; k++ {
		kf := float64(k) + 0.5
		var sum float64
		for i := 0; i < 2*n; i++ {
			win := math.Sin(math.Pi * (float64(i) + 0.5) / twoN)
			ang := math.Pi / float64(n) * (float64(i) + 0.5 + nHalf) * kf
			sum += src[i] * win * math.Cos(ang)
		}
		dst[k] = sum
	}
}

// IMDCT synthesizes 2*N windowed time samples from N MDCT coefficients into dst (len 2*N).
func IMDCT(dst, coeffs []float64) {
	n := len(coeffs)
	if len(dst) < 2*n || n == 0 {
		return
	}
	twoN := float64(2 * n)
	nHalf := float64(n) * 0.5
	scale := 2.0 / float64(n)
	for i := 0; i < 2*n; i++ {
		win := math.Sin(math.Pi * (float64(i) + 0.5) / twoN)
		var sum float64
		for k := 0; k < n; k++ {
			ang := math.Pi / float64(n) * (float64(i) + 0.5 + nHalf) * (float64(k) + 0.5)
			sum += coeffs[k] * math.Cos(ang)
		}
		dst[i] = sum * scale * win
	}
}

// ── Biquad Audio Filter ───────────────────────────────────────────────────────

// Biquad implements a Direct Form II Transposed second-order IIR filter.
type Biquad struct {
	B0, B1, B2 float64
	A1, A2     float64
	Z1, Z2     float64
}

// NewBiquadLowPass returns a cookbook low-pass biquad filter.
func NewBiquadLowPass(sampleRate, cutoffHz, q float64) Biquad {
	w0 := 2.0 * math.Pi * cutoffHz / sampleRate
	alpha := math.Sin(w0) / (2.0 * q)
	cw := math.Cos(w0)
	a0 := 1.0 + alpha
	return Biquad{
		B0: ((1.0 - cw) * 0.5) / a0,
		B1: (1.0 - cw) / a0,
		B2: ((1.0 - cw) * 0.5) / a0,
		A1: (-2.0 * cw) / a0,
		A2: (1.0 - alpha) / a0,
	}
}

// ProcessInPlace filters samples in place with zero heap allocations.
func (f *Biquad) ProcessInPlace(samples []float32) {
	for i, s := range samples {
		in := float64(s)
		out := f.B0*in + f.Z1
		f.Z1 = f.B1*in - f.A1*out + f.Z2
		f.Z2 = f.B2*in - f.A2*out
		samples[i] = float32(out)
	}
}

// ── Lock-Free Single-Producer / Single-Consumer AudioRing ─────────────────────

// AudioRing is a wait-free, zero-allocation SPSC float32 sample ring buffer.
type AudioRing struct {
	buf   []float32
	mask  uint64
	read  atomic.Uint64
	write atomic.Uint64
}

// NewAudioRing allocates a power-of-two capacity AudioRing.
func NewAudioRing(minCap int) *AudioRing {
	c := 1
	for c < minCap {
		c <<= 1
	}
	return &AudioRing{
		buf:  make([]float32, c),
		mask: uint64(c - 1),
	}
}

// Available returns samples currently readable.
func (r *AudioRing) Available() int {
	return int(r.write.Load() - r.read.Load())
}

// Write pushes as many samples from src as fit without blocking or allocating.
func (r *AudioRing) Write(src []float32) int {
	w := r.write.Load()
	rd := r.read.Load()
	free := uint64(len(r.buf)) - (w - rd)
	n := uint64(len(src))
	if n > free {
		n = free
	}
	for i := uint64(0); i < n; i++ {
		r.buf[(w+i)&r.mask] = src[i]
	}
	r.write.Store(w + n)
	return int(n)
}

// Read pops up to len(dst) samples without blocking or allocating.
func (r *AudioRing) Read(dst []float32) int {
	rd := r.read.Load()
	w := r.write.Load()
	avail := w - rd
	n := uint64(len(dst))
	if n > avail {
		n = avail
	}
	for i := uint64(0); i < n; i++ {
		dst[i] = r.buf[(rd+i)&r.mask]
	}
	r.read.Store(rd + n)
	return int(n)
}
