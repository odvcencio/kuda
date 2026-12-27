// Package media provides zero-allocation audio/video bitstream, framing, DSP,
// lossless codec primitives, and coarse Plan 9 `/media/{video,audio}` capability
// boundary descriptors. Pure DSP/bitstream paths do zero I/O and zero memfs usage.
package media

import (
	"errors"
	"math/bits"
)

var (
	// ErrTruncated indicates an input bitstream or header ended prematurely.
	ErrTruncated = errors.New("media: truncated bitstream")
	// ErrBufferTooSmall indicates a caller-owned output buffer cannot hold the encoded data.
	ErrBufferTooSmall = errors.New("media: output buffer too small")
	// ErrInvalidFormat indicates a malformed header, parameter, or coding symbol.
	ErrInvalidFormat = errors.New("media: invalid format")
)

// BitReader is a bounds-safe, zero-allocation MSB-first bitstream reader.
type BitReader struct {
	data   []byte
	bitPos int
	bitLen int
}

// NewBitReader creates a BitReader over data.
func NewBitReader(data []byte) BitReader {
	return BitReader{data: data, bitLen: len(data) * 8}
}

// BitsRemaining returns unread bits left in the stream.
func (r *BitReader) BitsRemaining() int { return r.bitLen - r.bitPos }

// BitPos returns the current bit offset from the start of data.
func (r *BitReader) BitPos() int { return r.bitPos }

// ReadBit reads a single MSB-first bit (0 or 1).
func (r *BitReader) ReadBit() (uint8, error) {
	if r.bitPos >= r.bitLen {
		return 0, ErrTruncated
	}
	b := (r.data[r.bitPos>>3] >> uint(7-(r.bitPos&7))) & 1
	r.bitPos++
	return b, nil
}

// ReadBits reads n MSB-first bits (1 <= n <= 32) into a uint32.
func (r *BitReader) ReadBits(n int) (uint32, error) {
	if n == 0 {
		return 0, nil
	}
	if n < 0 || n > 32 {
		return 0, ErrInvalidFormat
	}
	if r.bitPos+n > r.bitLen {
		return 0, ErrTruncated
	}
	var out uint32
	rem := n
	for rem > 0 {
		byteIdx := r.bitPos >> 3
		bitOff := r.bitPos & 7
		avail := 8 - bitOff
		take := rem
		if take > avail {
			take = avail
		}
		mask := byte((1 << uint(take)) - 1)
		chunk := (r.data[byteIdx] >> uint(avail-take)) & mask
		out = (out << uint(take)) | uint32(chunk)
		r.bitPos += take
		rem -= take
	}
	return out, nil
}

// ReadUE reads an unsigned Exp-Golomb coded integer (H.264/HEVC ue(v)).
func (r *BitReader) ReadUE() (uint32, error) {
	zeros := 0
	for {
		b, err := r.ReadBit()
		if err != nil {
			return 0, err
		}
		if b == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, ErrInvalidFormat
		}
	}
	if zeros == 0 {
		return 0, nil
	}
	suffix, err := r.ReadBits(zeros)
	if err != nil {
		return 0, err
	}
	return ((uint32(1) << uint(zeros)) - 1) + suffix, nil
}

// ReadSE reads a signed Exp-Golomb coded integer (H.264/HEVC se(v)).
func (r *BitReader) ReadSE() (int32, error) {
	u, err := r.ReadUE()
	if err != nil {
		return 0, err
	}
	if u&1 == 1 {
		return int32((u + 1) >> 1), nil
	}
	return -int32(u >> 1), nil
}

// ReadRice reads an unsigned Golomb-Rice value with parameter k (0 <= k <= 30)
// encoded as q zero bits, a stop bit 1, and k MSB-first remainder bits.
func (r *BitReader) ReadRice(k int) (uint32, error) {
	if k < 0 || k > 30 {
		return 0, ErrInvalidFormat
	}
	var q uint32
	for {
		b, err := r.ReadBit()
		if err != nil {
			return 0, err
		}
		if b == 1 {
			break
		}
		q++
		if q > (1 << 20) {
			return 0, ErrInvalidFormat
		}
	}
	rem, err := r.ReadBits(k)
	if err != nil {
		return 0, err
	}
	return (q << uint(k)) | rem, nil
}

// BitWriter is a bounds-safe, zero-allocation MSB-first bitstream writer.
type BitWriter struct {
	data   []byte
	bitPos int
	bitLen int
}

// NewBitWriter wraps a caller-owned byte slice dst.
func NewBitWriter(dst []byte) BitWriter {
	return BitWriter{data: dst, bitLen: len(dst) * 8}
}

// BitsWritten returns the total number of bits written.
func (w *BitWriter) BitsWritten() int { return w.bitPos }

// BytesWritten returns ceil(BitsWritten()/8).
func (w *BitWriter) BytesWritten() int { return (w.bitPos + 7) >> 3 }

// WriteBit appends one bit (0 or 1).
func (w *BitWriter) WriteBit(b uint8) error {
	if w.bitPos >= w.bitLen {
		return ErrBufferTooSmall
	}
	byteIdx := w.bitPos >> 3
	shift := uint(7 - (w.bitPos & 7))
	if b&1 != 0 {
		w.data[byteIdx] |= 1 << shift
	} else {
		w.data[byteIdx] &^= 1 << shift
	}
	w.bitPos++
	return nil
}

// WriteBits appends the low n bits of val MSB-first (0 <= n <= 32).
func (w *BitWriter) WriteBits(val uint32, n int) error {
	if n == 0 {
		return nil
	}
	if n < 0 || n > 32 {
		return ErrInvalidFormat
	}
	if w.bitPos+n > w.bitLen {
		return ErrBufferTooSmall
	}
	for i := n - 1; i >= 0; i-- {
		if err := w.WriteBit(uint8((val >> uint(i)) & 1)); err != nil {
			return err
		}
	}
	return nil
}

// WriteUE encodes an unsigned Exp-Golomb value.
func (w *BitWriter) WriteUE(val uint32) error {
	if val == ^uint32(0) {
		return ErrInvalidFormat
	}
	code := val + 1
	nb := bits.Len32(code)
	zeros := nb - 1
	for i := 0; i < zeros; i++ {
		if err := w.WriteBit(0); err != nil {
			return err
		}
	}
	return w.WriteBits(code, nb)
}

// WriteSE encodes a signed Exp-Golomb value.
func (w *BitWriter) WriteSE(val int32) error {
	var mapped uint32
	if val > 0 {
		mapped = uint32(val)*2 - 1
	} else {
		mapped = uint32(-val) * 2
	}
	return w.WriteUE(mapped)
}

// WriteRice encodes an unsigned Golomb-Rice value with parameter k (0 <= k <= 30).
func (w *BitWriter) WriteRice(val uint32, k int) error {
	if k < 0 || k > 30 {
		return ErrInvalidFormat
	}
	q := val >> uint(k)
	for i := uint32(0); i < q; i++ {
		if err := w.WriteBit(0); err != nil {
			return err
		}
	}
	if err := w.WriteBit(1); err != nil {
		return err
	}
	rem := val & ((uint32(1) << uint(k)) - 1)
	return w.WriteBits(rem, k)
}

// ByteAlign pads with zero bits until BitPos is a multiple of 8.
func (w *BitWriter) ByteAlign() error {
	for w.bitPos&7 != 0 {
		if err := w.WriteBit(0); err != nil {
			return err
		}
	}
	return nil
}

// ── 15-bit Precision Carryless Range Coder (Opus / AV1 family) ────────────────

const (
	rcTop = uint32(1 << 24)
	rcBot = uint32(1 << 16)
)

// RangeEncoder encodes symbols over cumulative frequency intervals with total <= 1<<15.
type RangeEncoder struct {
	dst []byte
	pos int
	low uint32
	rng uint32
}

// NewRangeEncoder initializes a RangeEncoder writing into caller-owned dst.
func NewRangeEncoder(dst []byte) RangeEncoder {
	return RangeEncoder{dst: dst, rng: 0xffffffff}
}

// Encode writes the interval [cumLow, cumHigh) out of total (1 <= total <= 32768).
func (e *RangeEncoder) Encode(cumLow, cumHigh, total uint32) error {
	if total == 0 || total > (1<<15) || cumLow >= cumHigh || cumHigh > total {
		return ErrInvalidFormat
	}
	r := e.rng / total
	e.low += cumLow * r
	e.rng = (cumHigh - cumLow) * r
	for (e.low^(e.low+e.rng)) < rcTop || (e.rng < rcBot) {
		if e.rng < rcBot {
			e.rng = (uint32(0) - e.low) & (rcBot - 1)
		}
		if e.pos >= len(e.dst) {
			return ErrBufferTooSmall
		}
		e.dst[e.pos] = byte(e.low >> 24)
		e.pos++
		e.low <<= 8
		e.rng <<= 8
	}
	return nil
}

// Finish flushes the remaining 4 coder bytes and returns total bytes written.
func (e *RangeEncoder) Finish() (int, error) {
	if e.pos+4 > len(e.dst) {
		return 0, ErrBufferTooSmall
	}
	for i := 0; i < 4; i++ {
		e.dst[e.pos] = byte(e.low >> 24)
		e.pos++
		e.low <<= 8
	}
	return e.pos, nil
}

// RangeDecoder decodes symbols produced by RangeEncoder.
type RangeDecoder struct {
	src  []byte
	pos  int
	low  uint32
	rng  uint32
	code uint32
}

// NewRangeDecoder initializes a RangeDecoder reading from src.
func NewRangeDecoder(src []byte) (RangeDecoder, error) {
	if len(src) < 4 {
		return RangeDecoder{}, ErrTruncated
	}
	d := RangeDecoder{src: src, rng: 0xffffffff}
	for i := 0; i < 4; i++ {
		d.code = (d.code << 8) | uint32(src[d.pos])
		d.pos++
	}
	return d, nil
}

// Freq returns the current cumulative frequency slot in [0, total).
func (d *RangeDecoder) Freq(total uint32) (uint32, error) {
	if total == 0 || total > (1<<15) {
		return 0, ErrInvalidFormat
	}
	r := d.rng / total
	if r == 0 {
		return 0, ErrInvalidFormat
	}
	f := (d.code - d.low) / r
	if f >= total {
		return 0, ErrInvalidFormat
	}
	return f, nil
}

// Consume updates the coder state after resolving symbol interval [cumLow, cumHigh).
func (d *RangeDecoder) Consume(cumLow, cumHigh, total uint32) error {
	if total == 0 || total > (1<<15) || cumLow >= cumHigh || cumHigh > total {
		return ErrInvalidFormat
	}
	r := d.rng / total
	d.low += cumLow * r
	d.rng = (cumHigh - cumLow) * r
	for (d.low^(d.low+d.rng)) < rcTop || (d.rng < rcBot) {
		if d.rng < rcBot {
			d.rng = (uint32(0) - d.low) & (rcBot - 1)
		}
		var b uint32
		if d.pos < len(d.src) {
			b = uint32(d.src[d.pos])
			d.pos++
		}
		d.code = (d.code << 8) | b
		d.low <<= 8
		d.rng <<= 8
	}
	return nil
}

// ── Annex-B Start Codes & RBSP Emulation-Prevention Bytes ─────────────────────

// InsertEmulationPrevention inserts 0x03 bytes per H.264/HEVC Annex-B rules.
func InsertEmulationPrevention(dst, rbsp []byte) (int, error) {
	zeros := 0
	out := 0
	for _, b := range rbsp {
		if zeros >= 2 && b <= 0x03 {
			if out >= len(dst) {
				return 0, ErrBufferTooSmall
			}
			dst[out] = 0x03
			out++
			zeros = 0
		}
		if out >= len(dst) {
			return 0, ErrBufferTooSmall
		}
		dst[out] = b
		out++
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out, nil
}

// StripEmulationPrevention removes H.264/HEVC 0x00 0x00 0x03 emulation-prevention bytes.
func StripEmulationPrevention(dst, ebsp []byte) (int, error) {
	zeros := 0
	out := 0
	for i := 0; i < len(ebsp); i++ {
		b := ebsp[i]
		if zeros >= 2 && b == 0x03 {
			if i+1 < len(ebsp) && ebsp[i+1] > 0x03 {
				return 0, ErrInvalidFormat
			}
			zeros = 0
			continue
		}
		if out >= len(dst) {
			return 0, ErrBufferTooSmall
		}
		dst[out] = b
		out++
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out, nil
}

// IterAnnexBNALUs invokes fn for every NALU slice delimited by 0x000001 or
// 0x00000001 start codes with zero heap allocations.
func IterAnnexBNALUs(stream []byte, fn func(nal []byte) bool) {
	findStart := func(from int) (pos int, scLen int) {
		for i := from; i+2 < len(stream); i++ {
			if stream[i] == 0 && stream[i+1] == 0 {
				if stream[i+2] == 1 {
					return i, 3
				}
				if i+3 < len(stream) && stream[i+2] == 0 && stream[i+3] == 1 {
					return i, 4
				}
			}
		}
		return -1, 0
	}

	pos, scLen := findStart(0)
	for pos >= 0 {
		nalStart := pos + scLen
		nextPos, nextScLen := findStart(nalStart)
		nalEnd := len(stream)
		if nextPos >= 0 {
			nalEnd = nextPos
		}
		if nalEnd > nalStart {
			if !fn(stream[nalStart:nalEnd]) {
				return
			}
		}
		pos, scLen = nextPos, nextScLen
	}
}
