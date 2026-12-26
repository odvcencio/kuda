package decimal

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// ── IBM BCD COMP-3 Packed Decimal ─────────────────────────────────────────────

// Comp3ByteLen returns the IBM COMP-3 packed-decimal storage size in bytes for
// a PIC with the given total digit count: floor(digits/2) + 1.
func Comp3ByteLen(digits int) int {
	if digits <= 0 {
		return 1
	}
	return digits/2 + 1
}

// EncodeComp3 encodes d as IBM BCD COMP-3 packed decimal into dst (zero allocations).
//   - Signed positive values receive sign nibble 0xC.
//   - Signed negative values receive sign nibble 0xD.
//   - Unsigned values receive sign nibble 0xF (negative values rejected with ErrSizeError).
//   - Rescales d to scale using RoundTrunc; rejects overflow beyond digits with ErrSizeError.
func EncodeComp3(d Dec128, digits int, scale uint8, signed bool, dst []byte) (int, error) {
	if digits <= 0 || digits > MaxDigits || scale > MaxScale {
		return 0, ErrInvalidScale
	}
	need := Comp3ByteLen(digits)
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	scaled, err := Rescale(d, scale, RoundTrunc)
	if err != nil {
		return 0, err
	}
	mag, neg := scaled.Unscaled().AbsU()
	if mag.Cmp(pow10U128[digits]) >= 0 {
		return 0, ErrSizeError
	}
	if !signed && neg && !mag.IsZero() {
		return 0, ErrSizeError
	}

	// Extract BCD digits least-significant first into fixed stack buffer.
	var bcd [40]byte
	for i := 0; i < digits; i++ {
		var rem uint64
		mag, rem = mag.DivModU64(10)
		bcd[i] = byte(rem)
	}
	// Total nibbles stored = need*2. Last nibble (index 0 from LSB) is sign,
	// preceding need*2 - 1 nibbles are digits (with leading 0 if digits is even).
	var signNibble byte
	switch {
	case !signed:
		signNibble = 0x0F
	case neg && !scaled.IsZero():
		signNibble = 0x0D
	default:
		signNibble = 0x0C
	}

	// Fill dst from last byte backward so nibble alignment is always exact.
	// Byte need-1: high nibble = bcd[0], low nibble = signNibble.
	dst[need-1] = (bcd[0] << 4) | signNibble
	digitIdx := 1
	for bi := need - 2; bi >= 0; bi-- {
		var lo, hi byte
		if digitIdx < digits {
			lo = bcd[digitIdx]
			digitIdx++
		}
		if digitIdx < digits {
			hi = bcd[digitIdx]
			digitIdx++
		}
		dst[bi] = (hi << 4) | lo
	}
	return need, nil
}

// EncodeComp3Alloc allocates a Comp3ByteLen(digits) byte slice and encodes d into it.
func EncodeComp3Alloc(d Dec128, digits int, scale uint8, signed bool) ([]byte, error) {
	buf := make([]byte, Comp3ByteLen(digits))
	if _, err := EncodeComp3(d, digits, scale, signed, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// DecodeComp3 decodes an IBM BCD COMP-3 packed-decimal byte slice at the given scale.
// Accepts all standard IBM sign nibbles: 0xA, 0xC, 0xE, 0xF (positive) and 0xB, 0xD (negative).
// Rejects invalid digit nibbles (>9) or invalid sign nibbles (<0xA) with ErrInvalidBCD.
func DecodeComp3(src []byte, scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	if len(src) == 0 {
		return Dec128{}, ErrInvalidBCD
	}
	last := src[len(src)-1]
	signNib := last & 0x0F
	var neg bool
	switch signNib {
	case 0x0A, 0x0C, 0x0E, 0x0F:
		neg = false
	case 0x0B, 0x0D:
		neg = true
	default:
		return Dec128{}, ErrInvalidBCD
	}

	var mag Uint128
	for i := 0; i < len(src)-1; i++ {
		hi := src[i] >> 4
		lo := src[i] & 0x0F
		if hi > 9 || lo > 9 {
			return Dec128{}, ErrInvalidBCD
		}
		var ok bool
		mag, ok = mag.MulU64(10)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		mag, ok = mag.AddU64(uint64(hi))
		if !ok {
			return Dec128{}, ErrSizeError
		}
		mag, ok = mag.MulU64(10)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		mag, ok = mag.AddU64(uint64(lo))
		if !ok {
			return Dec128{}, ErrSizeError
		}
	}
	lastDigit := last >> 4
	if lastDigit > 9 {
		return Dec128{}, ErrInvalidBCD
	}
	var ok bool
	mag, ok = mag.MulU64(10)
	if !ok {
		return Dec128{}, ErrSizeError
	}
	mag, ok = mag.AddU64(uint64(lastDigit))
	if !ok {
		return Dec128{}, ErrSizeError
	}

	val, ok := Int128FromAbsSign(mag, neg)
	if !ok {
		return Dec128{}, ErrSizeError
	}
	return Dec128{Lo: val.Lo, Hi: val.Hi, Scale: scale}, nil
}

// ── DISPLAY Signed Zoned Decimal ──────────────────────────────────────────────

// ZonedFormat selects the DISPLAY numeric sign encoding.
type ZonedFormat uint8

const (
	// ZonedEBCDIC uses IBM EBCDIC zoned decimal (zone 0xF0..0xF9, trailing overpunch
	// 0xC0..0xC9 positive, 0xD0..0xD9 negative, 0xF0..0xF9 unsigned).
	ZonedEBCDIC ZonedFormat = iota
	// ZonedASCIIOverpunch uses ASCII digits '0'..'9' with IBM/COBOL trailing
	// overpunch sign ('{' / 'A'..'I' for +0..+9, '}' / 'J'..'R' for -0..-9).
	ZonedASCIIOverpunch
	// ZonedASCIISeparateTrailing uses ASCII digits followed by explicit '+' or '-'.
	ZonedASCIISeparateTrailing
	// ZonedASCIISeparateLeading uses explicit '+' or '-' followed by ASCII digits.
	ZonedASCIISeparateLeading
)

// ZonedByteLen returns the wire byte length for a DISPLAY zoned-decimal field.
func ZonedByteLen(digits int, signed bool, format ZonedFormat) int {
	if digits <= 0 {
		return 0
	}
	if signed && (format == ZonedASCIISeparateTrailing || format == ZonedASCIISeparateLeading) {
		return digits + 1
	}
	return digits
}

// EncodeZoned encodes d into DISPLAY zoned-decimal bytes in dst (zero allocations).
func EncodeZoned(d Dec128, digits int, scale uint8, signed bool, format ZonedFormat, dst []byte) (int, error) {
	if digits <= 0 || digits > MaxDigits || scale > MaxScale {
		return 0, ErrInvalidScale
	}
	need := ZonedByteLen(digits, signed, format)
	if len(dst) < need {
		return 0, ErrBufferTooSmall
	}
	scaled, err := Rescale(d, scale, RoundTrunc)
	if err != nil {
		return 0, err
	}
	mag, neg := scaled.Unscaled().AbsU()
	if mag.Cmp(pow10U128[digits]) >= 0 {
		return 0, ErrSizeError
	}
	if !signed && neg && !mag.IsZero() {
		return 0, ErrSizeError
	}
	isNeg := neg && !scaled.IsZero()

	var digs [40]byte
	for i := digits - 1; i >= 0; i-- {
		var rem uint64
		mag, rem = mag.DivModU64(10)
		digs[i] = byte(rem)
	}

	switch format {
	case ZonedEBCDIC:
		for i := 0; i < digits-1; i++ {
			dst[i] = 0xF0 | digs[i]
		}
		last := digs[digits-1]
		switch {
		case !signed:
			dst[digits-1] = 0xF0 | last
		case isNeg:
			dst[digits-1] = 0xD0 | last
		default:
			dst[digits-1] = 0xC0 | last
		}
	case ZonedASCIIOverpunch:
		for i := 0; i < digits-1; i++ {
			dst[i] = '0' + digs[i]
		}
		last := digs[digits-1]
		if !signed {
			dst[digits-1] = '0' + last
		} else if isNeg {
			if last == 0 {
				dst[digits-1] = '}'
			} else {
				dst[digits-1] = 'J' + (last - 1)
			}
		} else {
			if last == 0 {
				dst[digits-1] = '{'
			} else {
				dst[digits-1] = 'A' + (last - 1)
			}
		}
	case ZonedASCIISeparateTrailing:
		for i := 0; i < digits; i++ {
			dst[i] = '0' + digs[i]
		}
		if signed {
			if isNeg {
				dst[digits] = '-'
			} else {
				dst[digits] = '+'
			}
		}
	case ZonedASCIISeparateLeading:
		off := 0
		if signed {
			if isNeg {
				dst[0] = '-'
			} else {
				dst[0] = '+'
			}
			off = 1
		}
		for i := 0; i < digits; i++ {
			dst[off+i] = '0' + digs[i]
		}
	default:
		return 0, ErrInvalidZoned
	}
	return need, nil
}

// DecodeZoned decodes DISPLAY zoned-decimal bytes at the given scale.
func DecodeZoned(src []byte, scale uint8, format ZonedFormat) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	if len(src) == 0 {
		return Dec128{}, ErrInvalidZoned
	}

	var mag Uint128
	neg := false

	pushDigit := func(dig byte) error {
		if dig > 9 {
			return ErrInvalidZoned
		}
		var ok bool
		mag, ok = mag.MulU64(10)
		if !ok {
			return ErrSizeError
		}
		mag, ok = mag.AddU64(uint64(dig))
		if !ok {
			return ErrSizeError
		}
		return nil
	}

	switch format {
	case ZonedEBCDIC:
		for i := 0; i < len(src)-1; i++ {
			b := src[i]
			if (b & 0xF0) != 0xF0 {
				return Dec128{}, ErrInvalidZoned
			}
			if err := pushDigit(b & 0x0F); err != nil {
				return Dec128{}, err
			}
		}
		last := src[len(src)-1]
		zone := last & 0xF0
		switch zone {
		case 0xA0, 0xC0, 0xE0, 0xF0:
			neg = false
		case 0xB0, 0xD0:
			neg = true
		default:
			return Dec128{}, ErrInvalidZoned
		}
		if err := pushDigit(last & 0x0F); err != nil {
			return Dec128{}, err
		}

	case ZonedASCIIOverpunch:
		for i := 0; i < len(src)-1; i++ {
			b := src[i]
			if b < '0' || b > '9' {
				return Dec128{}, ErrInvalidZoned
			}
			if err := pushDigit(b - '0'); err != nil {
				return Dec128{}, err
			}
		}
		last := src[len(src)-1]
		var dig byte
		switch {
		case last >= '0' && last <= '9':
			dig = last - '0'
		case last == '{':
			dig = 0
		case last >= 'A' && last <= 'I':
			dig = last - 'A' + 1
		case last == '}':
			dig = 0
			neg = true
		case last >= 'J' && last <= 'R':
			dig = last - 'J' + 1
			neg = true
		default:
			return Dec128{}, ErrInvalidZoned
		}
		if err := pushDigit(dig); err != nil {
			return Dec128{}, err
		}

	case ZonedASCIISeparateTrailing:
		end := len(src)
		if src[end-1] == '+' || src[end-1] == '-' {
			neg = src[end-1] == '-'
			end--
		}
		if end == 0 {
			return Dec128{}, ErrInvalidZoned
		}
		for i := 0; i < end; i++ {
			if src[i] < '0' || src[i] > '9' {
				return Dec128{}, ErrInvalidZoned
			}
			if err := pushDigit(src[i] - '0'); err != nil {
				return Dec128{}, err
			}
		}

	case ZonedASCIISeparateLeading:
		start := 0
		if src[0] == '+' || src[0] == '-' {
			neg = src[0] == '-'
			start = 1
		}
		if start >= len(src) {
			return Dec128{}, ErrInvalidZoned
		}
		for i := start; i < len(src); i++ {
			if src[i] < '0' || src[i] > '9' {
				return Dec128{}, ErrInvalidZoned
			}
			if err := pushDigit(src[i] - '0'); err != nil {
				return Dec128{}, err
			}
		}

	default:
		return Dec128{}, ErrInvalidZoned
	}

	val, ok := Int128FromAbsSign(mag, neg)
	if !ok {
		return Dec128{}, ErrSizeError
	}
	return Dec128{Lo: val.Lo, Hi: val.Hi, Scale: scale}, nil
}

// ── IBM CP037 EBCDIC <-> ASCII & Fixed-Width Space-Padded Codecs ──────────────

// cp037ToASCII maps every IBM CP037 EBCDIC byte (0x00..0xFF) to ISO-8859-1/ASCII.
var cp037ToASCII = [256]byte{
	0x00, 0x01, 0x02, 0x03, 0x9C, 0x09, 0x86, 0x7F, 0x97, 0x8D, 0x8E, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F,
	0x10, 0x11, 0x12, 0x13, 0x9D, 0x85, 0x08, 0x87, 0x18, 0x19, 0x92, 0x8F, 0x1C, 0x1D, 0x1E, 0x1F,
	0x80, 0x81, 0x82, 0x83, 0x84, 0x0A, 0x17, 0x1B, 0x88, 0x89, 0x8A, 0x8B, 0x8C, 0x05, 0x06, 0x07,
	0x90, 0x91, 0x16, 0x93, 0x94, 0x95, 0x96, 0x04, 0x98, 0x99, 0x9A, 0x9B, 0x14, 0x15, 0x9E, 0x1A,
	0x20, 0xA0, 0xE2, 0xE4, 0xE0, 0xE1, 0xE3, 0xE5, 0xE7, 0xF1, 0xA2, 0x2E, 0x3C, 0x28, 0x2B, 0x7C,
	0x26, 0xE9, 0xEA, 0xEB, 0xE8, 0xED, 0xEE, 0xEF, 0xEC, 0xDF, 0x21, 0x24, 0x2A, 0x29, 0x3B, 0xAC,
	0x2D, 0x2F, 0xC2, 0xC4, 0xC0, 0xC1, 0xC3, 0xC5, 0xC7, 0xD1, 0xA6, 0x2C, 0x25, 0x5F, 0x3E, 0x3F,
	0xF8, 0xC9, 0xCA, 0xCB, 0xC8, 0xCD, 0xCE, 0xCF, 0xCC, 0x60, 0x3A, 0x23, 0x40, 0x27, 0x3D, 0x22,
	0xD8, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0xAB, 0xBB, 0xF0, 0xFD, 0xFE, 0xB1,
	0xB0, 0x6A, 0x6B, 0x6C, 0x6D, 0x6E, 0x6F, 0x70, 0x71, 0x72, 0xAA, 0xBA, 0xE6, 0xB8, 0xC6, 0xA4,
	0xB5, 0x7E, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7A, 0xA1, 0xBF, 0xD0, 0xDD, 0xDE, 0xAE,
	0x5E, 0xA3, 0xA5, 0xB7, 0xA9, 0xA7, 0xB6, 0xBC, 0xBD, 0xBE, 0x5B, 0x5D, 0xAF, 0xA8, 0xB4, 0xD7,
	0x7B, 0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0xAD, 0xF4, 0xF6, 0xF2, 0xF3, 0xF5,
	0x7D, 0x4A, 0x4B, 0x4C, 0x4D, 0x4E, 0x4F, 0x50, 0x51, 0x52, 0xB9, 0xFB, 0xFC, 0xF9, 0xFA, 0xFF,
	0x5C, 0xF7, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5A, 0xB2, 0xD4, 0xD6, 0xD2, 0xD3, 0xD5,
	0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0xB3, 0xDB, 0xDC, 0xD9, 0xDA, 0x9F,
}

var asciiToCP037 [256]byte

func init() {
	for e, a := range cp037ToASCII {
		asciiToCP037[a] = byte(e)
	}
}

// EBCDICToASCII converts a single IBM CP037 EBCDIC byte to ASCII/Latin-1.
func EBCDICToASCII(b byte) byte { return cp037ToASCII[b] }

// ASCIIToEBCDIC converts a single ASCII/Latin-1 byte to IBM CP037 EBCDIC.
func ASCIIToEBCDIC(b byte) byte { return asciiToCP037[b] }

// EncodeFixedASCII writes s into fixed-width dst, truncating or right-padding with ASCII 0x20.
func EncodeFixedASCII(s string, dst []byte) {
	n := len(s)
	if n > len(dst) {
		n = len(dst)
	}
	copy(dst[:n], s[:n])
	for i := n; i < len(dst); i++ {
		dst[i] = ' '
	}
}

// DecodeFixedASCII decodes a fixed-width space-padded ASCII field (trimming trailing 0x20).
func DecodeFixedASCII(src []byte) string {
	end := len(src)
	for end > 0 && src[end-1] == ' ' {
		end--
	}
	return string(src[:end])
}

// EncodeFixedEBCDIC encodes ASCII string s into fixed-width CP037 EBCDIC dst,
// right-padding with EBCDIC space (0x40).
func EncodeFixedEBCDIC(s string, dst []byte) {
	n := len(s)
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		dst[i] = asciiToCP037[s[i]]
	}
	for i := n; i < len(dst); i++ {
		dst[i] = 0x40 // EBCDIC SPACE
	}
}

// DecodeFixedEBCDIC decodes a fixed-width CP037 EBCDIC field to ASCII, trimming trailing EBCDIC spaces (0x40).
func DecodeFixedEBCDIC(src []byte) string {
	end := len(src)
	for end > 0 && src[end-1] == 0x40 {
		end--
	}
	out := make([]byte, end)
	for i := 0; i < end; i++ {
		out[i] = cp037ToASCII[src[i]]
	}
	return string(out)
}

// ── @wire(size=N) + REDEFINES Overlay Codec ───────────────────────────────────

// RecordEncoding selects the character set of a fixed-width legacy wire record.
type RecordEncoding uint8

const (
	EncodingASCII  RecordEncoding = iota // Space = 0x20, DISPLAY = ZonedASCIIOverpunch
	EncodingEBCDIC                       // Space = 0x40, DISPLAY = ZonedEBCDIC
)

// FieldKind identifies the wire storage encoding of a field inside a RecordLayout.
type FieldKind uint8

const (
	FieldAlpha    FieldKind = iota // PIC X(n) / A(n) fixed-width space-padded text
	FieldComp3                     // PIC [S]9(n)[V9(m)] COMP-3 packed decimal
	FieldZoned                     // PIC [S]9(n)[V9(m)] DISPLAY zoned decimal
	FieldBinaryBE                  // PIC [S]9(n) COMP big-endian binary (2/4/8 bytes)
	FieldBinaryLE                  // COMP-5 little-endian binary (2/4/8 bytes)
	FieldRaw                       // Raw opaque bytes
)

// RecordField describes one field or REDEFINES overlay inside a fixed-size @wire record.
type RecordField struct {
	Name      string
	Offset    int       // Byte offset from start of record (computed or explicit for REDEFINES)
	Length    int       // Byte width on wire
	Kind      FieldKind
	Digits    int       // For numeric kinds
	Scale     uint8     // Fractional scale 0..18
	Signed    bool      // Signed PIC
	Redefines string    // Optional target field name that this field overlays at the same offset
}

// RecordLayout is the verified @wire(size=N) schema for a COBOL record with optional REDEFINES overlays.
type RecordLayout struct {
	Name     string
	Size     int
	Encoding RecordEncoding
	Fields   []RecordField
	byName   map[string]int
}

// NewRecordLayout validates field widths, computes/verifies offsets (including REDEFINES
// aliases sharing the exact offset of their target), and enforces declaredSize if > 0.
func NewRecordLayout(name string, declaredSize int, enc RecordEncoding, fields []RecordField) (*RecordLayout, error) {
	rl := &RecordLayout{
		Name:     name,
		Encoding: enc,
		Fields:   make([]RecordField, len(fields)),
		byName:   make(map[string]int, len(fields)),
	}
	maxEnd := 0
	cursor := 0
	for i, f := range fields {
		if f.Name == "" {
			return nil, fmt.Errorf("decimal: record %s field %d has empty name", name, i)
		}
		if _, dup := rl.byName[f.Name]; dup {
			return nil, fmt.Errorf("decimal: record %s duplicate field %q", name, f.Name)
		}
		if f.Length <= 0 {
			switch f.Kind {
			case FieldComp3:
				f.Length = Comp3ByteLen(f.Digits)
			case FieldZoned:
				f.Length = f.Digits
			}
		}
		if f.Length <= 0 {
			return nil, fmt.Errorf("decimal: record %s.%s has non-positive byte length", name, f.Name)
		}
		if f.Redefines != "" {
			targetIdx, ok := rl.byName[f.Redefines]
			if !ok {
				return nil, fmt.Errorf("decimal: record %s.%s REDEFINES unknown field %q", name, f.Name, f.Redefines)
			}
			f.Offset = rl.Fields[targetIdx].Offset
		} else if f.Offset == 0 && i > 0 && cursor > 0 {
			// Sequential field packing when Offset not manually pinned.
			f.Offset = cursor
		}
		end := f.Offset + f.Length
		if f.Redefines == "" && end > cursor {
			cursor = end
		}
		if end > maxEnd {
			maxEnd = end
		}
		rl.Fields[i] = f
		rl.byName[f.Name] = i
	}
	if declaredSize > 0 {
		if maxEnd > declaredSize {
			return nil, fmt.Errorf("decimal: record %s fields require %d bytes, exceeds @wire(size=%d)", name, maxEnd, declaredSize)
		}
		rl.Size = declaredSize
	} else {
		rl.Size = maxEnd
	}
	return rl, nil
}

// Field looks up a field layout by name.
func (rl *RecordLayout) Field(name string) (RecordField, bool) {
	idx, ok := rl.byName[name]
	if !ok {
		return RecordField{}, false
	}
	return rl.Fields[idx], true
}

// WireRecord is a zero-copy typed view over a fixed-width @wire(size=N) buffer
// supporting COBOL REDEFINES overlays directly over shared backing bytes.
type WireRecord struct {
	Layout *RecordLayout
	Buf    []byte
}

// NewWireRecord wraps buf (or allocates a zeroed/space-initialized buffer if buf is nil).
func NewWireRecord(layout *RecordLayout, buf []byte) (*WireRecord, error) {
	if buf == nil {
		buf = make([]byte, layout.Size)
		wr := &WireRecord{Layout: layout, Buf: buf}
		wr.InitDefaults()
		return wr, nil
	}
	if len(buf) < layout.Size {
		return nil, ErrBufferTooSmall
	}
	return &WireRecord{Layout: layout, Buf: buf[:layout.Size]}, nil
}

// InitDefaults fills non-REDEFINES fields with COBOL defaults (spaces for alpha, 0 for numeric).
func (w *WireRecord) InitDefaults() {
	pad := byte(' ')
	if w.Layout.Encoding == EncodingEBCDIC {
		pad = 0x40
	}
	for i := range w.Buf {
		w.Buf[i] = pad
	}
	for _, f := range w.Layout.Fields {
		if f.Redefines != "" {
			continue
		}
		switch f.Kind {
		case FieldComp3:
			_, _ = EncodeComp3(Dec128{Scale: f.Scale}, f.Digits, f.Scale, f.Signed, w.Buf[f.Offset:f.Offset+f.Length])
		case FieldZoned:
			_, _ = EncodeZoned(Dec128{Scale: f.Scale}, f.Digits, f.Scale, f.Signed, w.zonedFormat(), w.Buf[f.Offset:f.Offset+f.Length])
		case FieldBinaryBE, FieldBinaryLE, FieldRaw:
			for i := f.Offset; i < f.Offset+f.Length; i++ {
				w.Buf[i] = 0
			}
		}
	}
}

func (w *WireRecord) zonedFormat() ZonedFormat {
	if w.Layout.Encoding == EncodingEBCDIC {
		return ZonedEBCDIC
	}
	return ZonedASCIIOverpunch
}

// RawSlice returns the live backing slice for field name (shared across REDEFINES overlays).
func (w *WireRecord) RawSlice(name string) ([]byte, error) {
	f, ok := w.Layout.Field(name)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	return w.Buf[f.Offset : f.Offset+f.Length], nil
}

// GetString reads a fixed-width ASCII/EBCDIC field from the record.
func (w *WireRecord) GetString(name string) (string, error) {
	f, ok := w.Layout.Field(name)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	sl := w.Buf[f.Offset : f.Offset+f.Length]
	if w.Layout.Encoding == EncodingEBCDIC {
		return DecodeFixedEBCDIC(sl), nil
	}
	return DecodeFixedASCII(sl), nil
}

// SetString writes a fixed-width space-padded ASCII/EBCDIC string into the record.
func (w *WireRecord) SetString(name, s string) error {
	f, ok := w.Layout.Field(name)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	sl := w.Buf[f.Offset : f.Offset+f.Length]
	if w.Layout.Encoding == EncodingEBCDIC {
		EncodeFixedEBCDIC(s, sl)
	} else {
		EncodeFixedASCII(s, sl)
	}
	return nil
}

// GetDec128 decodes a numeric wire field (COMP-3, DISPLAY zoned, or binary) into Dec128.
func (w *WireRecord) GetDec128(name string) (Dec128, error) {
	f, ok := w.Layout.Field(name)
	if !ok {
		return Dec128{}, fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	sl := w.Buf[f.Offset : f.Offset+f.Length]
	switch f.Kind {
	case FieldComp3:
		return DecodeComp3(sl, f.Scale)
	case FieldZoned:
		return DecodeZoned(sl, f.Scale, w.zonedFormat())
	case FieldBinaryBE:
		return decodeBinaryInt(sl, f.Scale, f.Signed, true)
	case FieldBinaryLE:
		return decodeBinaryInt(sl, f.Scale, f.Signed, false)
	case FieldAlpha:
		s := strings.TrimSpace(DecodeFixedASCII(sl))
		if w.Layout.Encoding == EncodingEBCDIC {
			s = strings.TrimSpace(DecodeFixedEBCDIC(sl))
		}
		return Parse(s)
	default:
		return Dec128{}, ErrInvalidDecimal
	}
}

// SetDec128 rescales and encodes a numeric value into a wire field with checked overflow.
func (w *WireRecord) SetDec128(name string, v Dec128, mode RoundMode) error {
	f, ok := w.Layout.Field(name)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	scaled, err := Rescale(v, f.Scale, mode)
	if err != nil {
		return err
	}
	sl := w.Buf[f.Offset : f.Offset+f.Length]
	switch f.Kind {
	case FieldComp3:
		_, err = EncodeComp3(scaled, f.Digits, f.Scale, f.Signed, sl)
		return err
	case FieldZoned:
		_, err = EncodeZoned(scaled, f.Digits, f.Scale, f.Signed, w.zonedFormat(), sl)
		return err
	case FieldBinaryBE:
		return encodeBinaryInt(scaled, f.Signed, true, sl)
	case FieldBinaryLE:
		return encodeBinaryInt(scaled, f.Signed, false, sl)
	default:
		return ErrInvalidDecimal
	}
}

func decodeBinaryInt(sl []byte, scale uint8, signed bool, bigEndian bool) (Dec128, error) {
	var raw int64
	switch len(sl) {
	case 2:
		var u uint16
		if bigEndian {
			u = binary.BigEndian.Uint16(sl)
		} else {
			u = binary.LittleEndian.Uint16(sl)
		}
		if signed {
			raw = int64(int16(u))
		} else {
			raw = int64(u)
		}
	case 4:
		var u uint32
		if bigEndian {
			u = binary.BigEndian.Uint32(sl)
		} else {
			u = binary.LittleEndian.Uint32(sl)
		}
		if signed {
			raw = int64(int32(u))
		} else {
			raw = int64(u)
		}
	case 8:
		var u uint64
		if bigEndian {
			u = binary.BigEndian.Uint64(sl)
		} else {
			u = binary.LittleEndian.Uint64(sl)
		}
		if signed {
			raw = int64(u)
		} else {
			if u > (1<<63 - 1) {
				return Dec128{Lo: u, Hi: 0, Scale: scale}, nil
			}
			raw = int64(u)
		}
	default:
		return Dec128{}, ErrInvalidDecimal
	}
	return FromUnscaledInt64(raw, scale)
}

func encodeBinaryInt(d Dec128, signed bool, bigEndian bool, dst []byte) error {
	if !signed && d.IsNeg() {
		return ErrSizeError
	}
	v, ok := d.Unscaled().ToInt64()
	if !ok {
		return ErrSizeError
	}
	switch len(dst) {
	case 2:
		if signed {
			if v < -32768 || v > 32767 {
				return ErrSizeError
			}
		} else if v < 0 || v > 65535 {
			return ErrSizeError
		}
		if bigEndian {
			binary.BigEndian.PutUint16(dst, uint16(v))
		} else {
			binary.LittleEndian.PutUint16(dst, uint16(v))
		}
	case 4:
		if signed {
			if v < -(1<<31) || v > (1<<31-1) {
				return ErrSizeError
			}
		} else if v < 0 || v > (1<<32-1) {
			return ErrSizeError
		}
		if bigEndian {
			binary.BigEndian.PutUint32(dst, uint32(v))
		} else {
			binary.LittleEndian.PutUint32(dst, uint32(v))
		}
	case 8:
		if bigEndian {
			binary.BigEndian.PutUint64(dst, uint64(v))
		} else {
			binary.LittleEndian.PutUint64(dst, uint64(v))
		}
	default:
		return ErrBufferTooSmall
	}
	return nil
}
