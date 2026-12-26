package decimal

import (
	"errors"
	"fmt"
	"strings"
)

// MaxScale is the maximum number of fractional decimal digits supported by Dec128.
const MaxScale uint8 = 18

// MaxDigits is the maximum total decimal digits guaranteed representable in Int128 (10^38 - 1 < 2^127 - 1).
const MaxDigits = 38

// Sentinel errors returned by checked decimal and wire operations.
var (
	ErrSizeError      = errors.New("decimal: ON SIZE ERROR overflow")
	ErrDivByZero      = errors.New("decimal: division by zero (ON SIZE ERROR)")
	ErrInvalidScale   = errors.New("decimal: scale out of range [0..18]")
	ErrInvalidDecimal = errors.New("decimal: invalid decimal literal")
	ErrInvalidBCD     = errors.New("decimal: invalid COMP-3 packed BCD encoding")
	ErrInvalidZoned   = errors.New("decimal: invalid DISPLAY zoned decimal encoding")
	ErrBufferTooSmall = errors.New("decimal: destination buffer too small")
	ErrUnknownField   = errors.New("decimal: unknown wire record field")
)

// RoundMode selects COBOL/IEEE fixed-point rounding behavior.
type RoundMode uint8

const (
	// RoundTrunc truncates toward zero (COBOL default without ROUNDED).
	RoundTrunc RoundMode = iota
	// RoundHalfUp rounds to nearest, with exact half ties away from zero
	// (COBOL standard ROUNDED / AWAY-FROM-ZERO).
	RoundHalfUp
	// RoundHalfEven rounds to nearest, with exact half ties to the nearest
	// even digit (banker's rounding / COBOL ROUNDED MODE IS NEAREST-EVEN).
	RoundHalfEven
)

func (m RoundMode) String() string {
	switch m {
	case RoundTrunc:
		return "RoundTrunc"
	case RoundHalfUp:
		return "RoundHalfUp"
	case RoundHalfEven:
		return "RoundHalfEven"
	default:
		return fmt.Sprintf("RoundMode(%d)", m)
	}
}

// UsageKind describes COBOL storage representation for a PIC field.
type UsageKind uint8

const (
	UsageDisplay UsageKind = iota // DISPLAY zoned decimal (1 byte/digit)
	UsageComp3                    // COMP-3 / PACKED-DECIMAL IBM BCD (digits/2 + 1 bytes)
	UsageComp                     // COMP / BINARY big-endian integer (2/4/8 bytes)
	UsageComp5                    // COMP-5 native binary integer
)

func (u UsageKind) String() string {
	switch u {
	case UsageDisplay:
		return "DISPLAY"
	case UsageComp3:
		return "COMP-3"
	case UsageComp:
		return "COMP"
	case UsageComp5:
		return "COMP-5"
	default:
		return "DISPLAY"
	}
}

// PicSpec captures a COBOL numeric PICTURE specification (e.g. PIC S9(7)V99 COMP-3).
type PicSpec struct {
	Digits int       // Total decimal digits (integer + fractional), 1..38
	Scale  uint8     // Fractional digits after implied decimal V, 0..18
	Signed bool      // Leading S present in PIC
	Usage  UsageKind // Storage usage (DISPLAY, COMP-3, COMP, COMP-5)
}

// IntDigits returns the number of integer digits allowed before the decimal point.
func (p PicSpec) IntDigits() int {
	if p.Digits <= int(p.Scale) {
		return 0
	}
	return p.Digits - int(p.Scale)
}

// ByteSize returns the storage size in bytes for this PIC and USAGE.
func (p PicSpec) ByteSize() int {
	switch p.Usage {
	case UsageComp3:
		return Comp3ByteLen(p.Digits)
	case UsageComp, UsageComp5:
		switch {
		case p.Digits <= 4:
			return 2
		case p.Digits <= 9:
			return 4
		case p.Digits <= 18:
			return 8
		default:
			return 16
		}
	default:
		return p.Digits
	}
}

// Dec128 is an exact scaled 128-bit fixed-point decimal number:
// value = (Hi*2^64 + Lo) * 10^(-Scale), with Scale in 0..18.
// It performs zero float64 operations and zero heap allocations in arithmetic.
type Dec128 struct {
	Lo    uint64
	Hi    int64
	Scale uint8
}

// New constructs a Dec128 from raw two's-complement high/low 64-bit limbs and scale.
func New(hi int64, lo uint64, scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	return Dec128{Lo: lo, Hi: hi, Scale: scale}, nil
}

// FromWords constructs a Dec128 from [2]int64 words (low, high) and scale 0..18.
func FromWords(words [2]int64, scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	return Dec128{Lo: uint64(words[0]), Hi: words[1], Scale: scale}, nil
}

// Words returns the raw [2]int64 mantissa words (low, high).
func (d Dec128) Words() [2]int64 {
	return [2]int64{int64(d.Lo), d.Hi}
}

// Unscaled returns the signed 128-bit unscaled mantissa.
func (d Dec128) Unscaled() Int128 {
	return Int128{Lo: d.Lo, Hi: d.Hi}
}

// Zero returns 0 at the requested scale.
func Zero(scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	return Dec128{Scale: scale}, nil
}

// FromUnscaledInt64 builds a Dec128 whose unscaled mantissa is raw (value = raw * 10^-scale).
func FromUnscaledInt64(raw int64, scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	v := Int128FromInt64(raw)
	return Dec128{Lo: v.Lo, Hi: v.Hi, Scale: scale}, nil
}

// FromInt64 builds a Dec128 equal to whole integer v formatted at scale (value = v, mantissa = v * 10^scale).
func FromInt64(v int64, scale uint8) (Dec128, error) {
	if scale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	base := Dec128{Lo: Int128FromInt64(v).Lo, Hi: Int128FromInt64(v).Hi, Scale: 0}
	return Rescale(base, scale, RoundTrunc)
}

// Parse parses a decimal string like "-12345.67" or "+0.005" preserving its exact scale (0..18).
func Parse(s string) (Dec128, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Dec128{}, ErrInvalidDecimal
	}
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	if s == "" {
		return Dec128{}, ErrInvalidDecimal
	}

	var mag Uint128
	seenDot := false
	seenDigit := false
	var scale uint8
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			continue
		}
		if c == '.' {
			if seenDot {
				return Dec128{}, ErrInvalidDecimal
			}
			seenDot = true
			continue
		}
		if c < '0' || c > '9' {
			return Dec128{}, ErrInvalidDecimal
		}
		seenDigit = true
		if seenDot {
			if scale == MaxScale {
				return Dec128{}, ErrInvalidScale
			}
			scale++
		}
		var ok bool
		mag, ok = mag.MulU64(10)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		mag, ok = mag.AddU64(uint64(c - '0'))
		if !ok {
			return Dec128{}, ErrSizeError
		}
	}
	if !seenDigit {
		return Dec128{}, ErrInvalidDecimal
	}
	signed, ok := Int128FromAbsSign(mag, neg)
	if !ok {
		return Dec128{}, ErrSizeError
	}
	return Dec128{Lo: signed.Lo, Hi: signed.Hi, Scale: scale}, nil
}

// ParseWithScale parses s and rescales it to outScale using mode.
func ParseWithScale(s string, outScale uint8, mode RoundMode) (Dec128, error) {
	if outScale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	d, err := Parse(s)
	if err != nil {
		return Dec128{}, err
	}
	return Rescale(d, outScale, mode)
}

// MustParse parses s or panics (intended for tests and constants).
func MustParse(s string) Dec128 {
	d, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return d
}

// IsZero reports whether d == 0.
func (d Dec128) IsZero() bool { return d.Lo == 0 && d.Hi == 0 }

// IsNeg reports whether d < 0.
func (d Dec128) IsNeg() bool { return d.Hi < 0 }

// Sign returns -1, 0, or +1.
func (d Dec128) Sign() int { return d.Unscaled().Sign() }

// Neg returns -d, returning ErrSizeError on MinInt128.
func (d Dec128) Neg() (Dec128, error) {
	v, ok := d.Unscaled().Neg()
	if !ok {
		return Dec128{}, ErrSizeError
	}
	return Dec128{Lo: v.Lo, Hi: v.Hi, Scale: d.Scale}, nil
}

// Abs returns |d|, returning ErrSizeError on MinInt128.
func (d Dec128) Abs() (Dec128, error) {
	if !d.IsNeg() {
		return d, nil
	}
	return d.Neg()
}

// String renders d as an exact fixed-point decimal string with d.Scale fractional digits.
func (d Dec128) String() string {
	var buf [64]byte
	return string(d.AppendText(buf[:0]))
}

// AppendText appends the exact decimal representation of d into dst.
func (d Dec128) AppendText(dst []byte) []byte {
	mag, neg := d.Unscaled().AbsU()
	var digits [40]byte
	n := 0
	if mag.IsZero() {
		digits[0] = '0'
		n = 1
	} else {
		for !mag.IsZero() {
			var rem uint64
			mag, rem = mag.DivModU64(10)
			digits[n] = byte('0' + rem)
			n++
		}
	}
	if neg && !(d.Lo == 0 && d.Hi == 0) {
		dst = append(dst, '-')
	}
	scale := int(d.Scale)
	if scale == 0 {
		for i := n - 1; i >= 0; i-- {
			dst = append(dst, digits[i])
		}
		return dst
	}
	if n <= scale {
		dst = append(dst, '0', '.')
		for i := 0; i < scale-n; i++ {
			dst = append(dst, '0')
		}
		for i := n - 1; i >= 0; i-- {
			dst = append(dst, digits[i])
		}
		return dst
	}
	intLen := n - scale
	for i := n - 1; i >= n-intLen; i-- {
		dst = append(dst, digits[i])
	}
	dst = append(dst, '.')
	for i := scale - 1; i >= 0; i-- {
		dst = append(dst, digits[i])
	}
	return dst
}

// Cmp compares two Dec128 values numerically (independent of scale).
func (d Dec128) Cmp(o Dec128) int {
	sd := d.Sign()
	so := o.Sign()
	if sd != so {
		if sd < so {
			return -1
		}
		return 1
	}
	if sd == 0 {
		return 0
	}
	md, _ := d.Unscaled().AbsU()
	mo, _ := o.Unscaled().AbsU()
	var ad, ao u256
	switch {
	case d.Scale == o.Scale:
		ad = u256FromU128(md)
		ao = u256FromU128(mo)
	case d.Scale < o.Scale:
		ad = mulU128ToU256(md, pow10U128[o.Scale-d.Scale])
		ao = u256FromU128(mo)
	default:
		ad = u256FromU128(md)
		ao = mulU128ToU256(mo, pow10U128[d.Scale-o.Scale])
	}
	c := ad.cmp(ao)
	if sd < 0 {
		return -c
	}
	return c
}

// Equal reports whether d and o represent the exact same mathematical value.
func (d Dec128) Equal(o Dec128) bool {
	return d.Cmp(o) == 0
}

// roundU256Quotient applies COBOL/banker's rounding to (quo, rem) from division by den.
// Returns the rounded 128-bit signed result or ErrSizeError on overflow.
func roundU256Quotient(quo, rem, den u256, neg bool, mode RoundMode) (Int128, error) {
	if !quo.fitsU128() {
		return Int128{}, ErrSizeError
	}
	q := quo.toU128()
	if !rem.isZero() && mode != RoundTrunc {
		// Compare 2*rem against den without overflow: rem vs (den - rem).
		diff := den.sub(rem)
		cmp := rem.cmp(diff)
		inc := false
		switch mode {
		case RoundHalfUp:
			// Nearest, exact ties away from zero.
			inc = cmp >= 0
		case RoundHalfEven:
			// Nearest, exact ties to even.
			if cmp > 0 {
				inc = true
			} else if cmp == 0 {
				inc = (q.Lo & 1) == 1
			}
		}
		if inc {
			var ok bool
			q, ok = q.AddU64(1)
			if !ok {
				return Int128{}, ErrSizeError
			}
		}
	}
	res, ok := Int128FromAbsSign(q, neg)
	if !ok {
		return Int128{}, ErrSizeError
	}
	return res, nil
}

// Rescale converts d to outScale (0..18) using mode, returning ErrSizeError on overflow.
func Rescale(d Dec128, outScale uint8, mode RoundMode) (Dec128, error) {
	if d.Scale > MaxScale || outScale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	if d.Scale == outScale {
		return d, nil
	}
	if d.IsZero() {
		return Dec128{Scale: outScale}, nil
	}
	mag, neg := d.Unscaled().AbsU()
	if outScale > d.Scale {
		factor := pow10U128[outScale-d.Scale]
		prod := mulU128ToU256(mag, factor)
		if !prod.fitsU128() {
			return Dec128{}, ErrSizeError
		}
		res, ok := Int128FromAbsSign(prod.toU128(), neg)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
	}
	// Downscale: divide by 10^(d.Scale - outScale) with exact rounding.
	div := u256FromU128(pow10U128[d.Scale-outScale])
	quo, rem := divModU256(u256FromU128(mag), div)
	res, err := roundU256Quotient(quo, rem, div, neg, mode)
	if err != nil {
		return Dec128{}, err
	}
	return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
}

// addSubInternal computes a + b (if !sub) or a - b (if sub) at full exact precision
// before rescaling to outScale with mode, eliminating spurious intermediate overflow.
func addSubInternal(a, b Dec128, sub bool, outScale uint8, mode RoundMode) (Dec128, error) {
	if a.Scale > MaxScale || b.Scale > MaxScale || outScale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	commonScale := a.Scale
	if b.Scale > commonScale {
		commonScale = b.Scale
	}

	// Fast path when both operands share scale and match outScale.
	if a.Scale == b.Scale && commonScale == outScale {
		var r Int128
		var ok bool
		if sub {
			r, ok = a.Unscaled().SubChecked(b.Unscaled())
		} else {
			r, ok = a.Unscaled().AddChecked(b.Unscaled())
		}
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: r.Lo, Hi: r.Hi, Scale: outScale}, nil
	}

	// General exact path in 256-bit magnitude + sign at commonScale.
	ma, negA := a.Unscaled().AbsU()
	mb, negB := b.Unscaled().AbsU()
	if sub && !mb.IsZero() {
		negB = !negB
	}
	var va, vb u256
	if a.Scale < commonScale {
		va = mulU128ToU256(ma, pow10U128[commonScale-a.Scale])
	} else {
		va = u256FromU128(ma)
	}
	if b.Scale < commonScale {
		vb = mulU128ToU256(mb, pow10U128[commonScale-b.Scale])
	} else {
		vb = u256FromU128(mb)
	}

	var sum u256
	var negRes bool
	if negA == negB {
		// Same sign: exact 256-bit add.
		var c uint64
		for i := 0; i < 4; i++ {
			sum.w[i], c = add64Carry(va.w[i], vb.w[i], c)
		}
		if c != 0 {
			return Dec128{}, ErrSizeError
		}
		negRes = negA
	} else {
		// Opposite signs: subtract smaller from larger.
		cmp := va.cmp(vb)
		if cmp == 0 {
			return Dec128{Scale: outScale}, nil
		}
		if cmp > 0 {
			sum = va.sub(vb)
			negRes = negA
		} else {
			sum = vb.sub(va)
			negRes = negB
		}
	}

	if outScale == commonScale {
		if !sum.fitsU128() {
			return Dec128{}, ErrSizeError
		}
		res, ok := Int128FromAbsSign(sum.toU128(), negRes)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
	}
	if outScale > commonScale {
		scaled, ok := mulU256ByU128Checked(sum, pow10U128[outScale-commonScale])
		if !ok || !scaled.fitsU128() {
			return Dec128{}, ErrSizeError
		}
		res, ok := Int128FromAbsSign(scaled.toU128(), negRes)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
	}
	// outScale < commonScale: divide by 10^(commonScale - outScale) with exact rounding.
	div := u256FromU128(pow10U128[commonScale-outScale])
	quo, rem := divModU256(sum, div)
	res, err := roundU256Quotient(quo, rem, div, negRes, mode)
	if err != nil {
		return Dec128{}, err
	}
	return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
}

func add64Carry(a, b, carry uint64) (uint64, uint64) {
	s1 := a + b
	var c1 uint64
	if s1 < a {
		c1 = 1
	}
	s2 := s1 + carry
	var c2 uint64
	if s2 < s1 {
		c2 = 1
	}
	return s2, c1 + c2
}

// Add computes a + b rescaled to outScale with mode.
func Add(a, b Dec128, outScale uint8, mode RoundMode) (Dec128, error) {
	return addSubInternal(a, b, false, outScale, mode)
}

// Sub computes a - b rescaled to outScale with mode.
func Sub(a, b Dec128, outScale uint8, mode RoundMode) (Dec128, error) {
	return addSubInternal(a, b, true, outScale, mode)
}

// Mul computes a * b using an exact 256-bit intermediate product, then rescales
// to outScale using mode.
func Mul(a, b Dec128, outScale uint8, mode RoundMode) (Dec128, error) {
	if a.Scale > MaxScale || b.Scale > MaxScale || outScale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	if a.IsZero() || b.IsZero() {
		return Dec128{Scale: outScale}, nil
	}
	ma, negA := a.Unscaled().AbsU()
	mb, negB := b.Unscaled().AbsU()
	negRes := negA != negB
	prod := mulU128ToU256(ma, mb)
	prodScale := int(a.Scale) + int(b.Scale)
	target := int(outScale)

	if target == prodScale {
		if !prod.fitsU128() {
			return Dec128{}, ErrSizeError
		}
		res, ok := Int128FromAbsSign(prod.toU128(), negRes)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
	}
	if target > prodScale {
		scaled, ok := mulU256ByU128Checked(prod, pow10U128[target-prodScale])
		if !ok || !scaled.fitsU128() {
			return Dec128{}, ErrSizeError
		}
		res, ok := Int128FromAbsSign(scaled.toU128(), negRes)
		if !ok {
			return Dec128{}, ErrSizeError
		}
		return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
	}
	// target < prodScale: exact 256-bit division by 10^(prodScale - target) (<= 10^36).
	div := u256FromU128(pow10U128[prodScale-target])
	quo, rem := divModU256(prod, div)
	res, err := roundU256Quotient(quo, rem, div, negRes, mode)
	if err != nil {
		return Dec128{}, err
	}
	return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
}

// Div computes a / b at outScale using exact 256-bit scaling and mode.
// Returns ErrDivByZero if b == 0.
func Div(a, b Dec128, outScale uint8, mode RoundMode) (Dec128, error) {
	if a.Scale > MaxScale || b.Scale > MaxScale || outScale > MaxScale {
		return Dec128{}, ErrInvalidScale
	}
	if b.IsZero() {
		return Dec128{}, ErrDivByZero
	}
	if a.IsZero() {
		return Dec128{Scale: outScale}, nil
	}
	ma, negA := a.Unscaled().AbsU()
	mb, negB := b.Unscaled().AbsU()
	negRes := negA != negB

	// Exact result mantissa = (ma / mb) * 10^(outScale + b.Scale - a.Scale).
	exp := int(outScale) + int(b.Scale) - int(a.Scale)
	var num, den u256
	if exp >= 0 {
		// exp <= 36 => pow10U128[exp] fits in Uint128; ma * 10^exp fits in u256.
		num = mulU128ToU256(ma, pow10U128[exp])
		den = u256FromU128(mb)
	} else {
		// -exp <= 18 => mb * 10^(-exp) fits in u256.
		num = u256FromU128(ma)
		den = mulU128ToU256(mb, pow10U128[-exp])
	}
	quo, rem := divModU256(num, den)
	res, err := roundU256Quotient(quo, rem, den, negRes, mode)
	if err != nil {
		return Dec128{}, err
	}
	return Dec128{Lo: res.Lo, Hi: res.Hi, Scale: outScale}, nil
}

// DivRem implements COBOL `DIVIDE a BY b GIVING q REMAINDER r`:
// q = Div(a, b, qScale, RoundTrunc) and r = a - q * b at max(a.Scale, qScale+b.Scale).
func DivRem(a, b Dec128, qScale uint8, rScale uint8) (Dec128, Dec128, error) {
	q, err := Div(a, b, qScale, RoundTrunc)
	if err != nil {
		return Dec128{}, Dec128{}, err
	}
	prodScale := qScale + b.Scale
	if prodScale > MaxScale {
		prodScale = MaxScale
	}
	qb, err := Mul(q, b, prodScale, RoundTrunc)
	if err != nil {
		return Dec128{}, Dec128{}, err
	}
	r, err := Sub(a, qb, rScale, RoundTrunc)
	if err != nil {
		return Dec128{}, Dec128{}, err
	}
	return q, r, nil
}

// CheckPic rescales d to spec.Scale using mode and strictly enforces that d fits
// within spec.Digits total digits and spec.Signed. Returns ErrSizeError otherwise.
func CheckPic(d Dec128, spec PicSpec, mode RoundMode) (Dec128, error) {
	if spec.Digits <= 0 || spec.Digits > MaxDigits || spec.Scale > MaxScale || int(spec.Scale) > spec.Digits {
		return Dec128{}, ErrInvalidScale
	}
	res, err := Rescale(d, spec.Scale, mode)
	if err != nil {
		return Dec128{}, err
	}
	if !spec.Signed && res.IsNeg() {
		return Dec128{}, ErrSizeError
	}
	mag, _ := res.Unscaled().AbsU()
	if mag.Cmp(pow10U128[spec.Digits]) >= 0 {
		return Dec128{}, ErrSizeError
	}
	return res, nil
}

// StorePic implements exact COBOL storage semantics for COMPUTE / MOVE into a PIC target:
//   - Rescales d to spec.Scale with mode (RoundTrunc default, RoundHalfUp/RoundHalfEven for ROUNDED).
//   - Checks integer-digit capacity against 10^spec.Digits; if exceeded, sets sizeErr=true
//     (matching COBOL `ON SIZE ERROR`, leaving target unchanged).
//   - If !spec.Signed and the rescaled value is negative, COBOL strips the sign and stores
//     the magnitude (setting signStripped=true so callers/audits can flag the hazard).
func StorePic(d Dec128, spec PicSpec, mode RoundMode) (res Dec128, sizeErr bool, signStripped bool) {
	if spec.Digits <= 0 || spec.Digits > MaxDigits || spec.Scale > MaxScale || int(spec.Scale) > spec.Digits {
		return Dec128{}, true, false
	}
	scaled, err := Rescale(d, spec.Scale, mode)
	if err != nil {
		return Dec128{}, true, false
	}
	mag, neg := scaled.Unscaled().AbsU()
	if mag.Cmp(pow10U128[spec.Digits]) >= 0 {
		return Dec128{}, true, false
	}
	if !spec.Signed && neg && !mag.IsZero() {
		pos, ok := Int128FromAbsSign(mag, false)
		if !ok {
			return Dec128{}, true, false
		}
		return Dec128{Lo: pos.Lo, Hi: pos.Hi, Scale: spec.Scale}, false, true
	}
	return scaled, false, false
}
