package ir

import (
	"math"
	"math/bits"
	"strconv"
)

// Uint128 is the canonical two-word little-endian representation of 128-bit
// integers (Lo at byte offset 0, Hi at byte offset 8).
type Uint128 struct {
	Lo uint64 `json:"lo,omitempty"`
	Hi uint64 `json:"hi,omitempty"`
}

func (u Uint128) IsZero() bool { return u.Lo == 0 && u.Hi == 0 }

func (u Uint128) IsNeg() bool { return (u.Hi >> 63) != 0 }

func (u Uint128) Eq(o Uint128) bool { return u.Lo == o.Lo && u.Hi == o.Hi }

func (u Uint128) Not() Uint128 { return Uint128{Lo: ^u.Lo, Hi: ^u.Hi} }

func (u Uint128) Neg() Uint128 {
	lo, borrow := bits.Sub64(0, u.Lo, 0)
	hi, _ := bits.Sub64(0, u.Hi, borrow)
	return Uint128{Lo: lo, Hi: hi}
}

func (u Uint128) And(o Uint128) Uint128 { return Uint128{Lo: u.Lo & o.Lo, Hi: u.Hi & o.Hi} }
func (u Uint128) Or(o Uint128) Uint128  { return Uint128{Lo: u.Lo | o.Lo, Hi: u.Hi | o.Hi} }
func (u Uint128) Xor(o Uint128) Uint128 { return Uint128{Lo: u.Lo ^ o.Lo, Hi: u.Hi ^ o.Hi} }

func (u Uint128) Add(o Uint128) Uint128 {
	lo, carry := bits.Add64(u.Lo, o.Lo, 0)
	hi, _ := bits.Add64(u.Hi, o.Hi, carry)
	return Uint128{Lo: lo, Hi: hi}
}

func (u Uint128) Sub(o Uint128) Uint128 {
	lo, borrow := bits.Sub64(u.Lo, o.Lo, 0)
	hi, _ := bits.Sub64(u.Hi, o.Hi, borrow)
	return Uint128{Lo: lo, Hi: hi}
}

func (u Uint128) Mul(o Uint128) Uint128 {
	hi, lo := bits.Mul64(u.Lo, o.Lo)
	hi += u.Lo*o.Hi + u.Hi*o.Lo
	return Uint128{Lo: lo, Hi: hi}
}

// MulHighU returns the upper 128 bits of the exact 256-bit unsigned product u * o.
func (u Uint128) MulHighU(o Uint128) Uint128 {
	// Split into four 64-bit limbs: (u.Hi*2^64 + u.Lo) * (o.Hi*2^64 + o.Lo)
	p0h, _ := bits.Mul64(u.Lo, o.Lo)
	p1h, p1l := bits.Mul64(u.Lo, o.Hi)
	p2h, p2l := bits.Mul64(u.Hi, o.Lo)
	p3h, p3l := bits.Mul64(u.Hi, o.Hi)

	// Column 1 (2^64): p0h + p1l + p2l -> carry into column 2.
	s1, c1 := bits.Add64(p0h, p1l, 0)
	_, c2 := bits.Add64(s1, p2l, 0)
	carry1 := c1 + c2

	// Column 2 (2^128): p1h + p2h + p3l + carry1 -> carry into column 3.
	s2, c3 := bits.Add64(p1h, p2h, 0)
	s2, c4 := bits.Add64(s2, p3l, 0)
	lo, c5 := bits.Add64(s2, carry1, 0)
	carry2 := c3 + c4 + c5

	hi := p3h + carry2
	return Uint128{Lo: lo, Hi: hi}
}

// MulHighS returns the upper 128 bits of the exact 256-bit signed product u * o.
func (u Uint128) MulHighS(o Uint128) Uint128 {
	hi := u.MulHighU(o)
	if u.IsNeg() {
		hi = hi.Sub(o)
	}
	if o.IsNeg() {
		hi = hi.Sub(u)
	}
	return hi
}

func (u Uint128) CmpU(o Uint128) int {
	if u.Hi < o.Hi {
		return -1
	}
	if u.Hi > o.Hi {
		return 1
	}
	if u.Lo < o.Lo {
		return -1
	}
	if u.Lo > o.Lo {
		return 1
	}
	return 0
}

func (u Uint128) CmpS(o Uint128) int {
	un, on := u.IsNeg(), o.IsNeg()
	if un != on {
		if un {
			return -1
		}
		return 1
	}
	return u.CmpU(o)
}

func (u Uint128) Shl(n uint) Uint128 {
	n &= 127
	if n == 0 {
		return u
	}
	if n >= 64 {
		return Uint128{Lo: 0, Hi: u.Lo << (n - 64)}
	}
	return Uint128{Lo: u.Lo << n, Hi: (u.Hi << n) | (u.Lo >> (64 - n))}
}

func (u Uint128) ShrU(n uint) Uint128 {
	n &= 127
	if n == 0 {
		return u
	}
	if n >= 64 {
		return Uint128{Lo: u.Hi >> (n - 64), Hi: 0}
	}
	return Uint128{Lo: (u.Lo >> n) | (u.Hi << (64 - n)), Hi: u.Hi >> n}
}

func (u Uint128) ShrS(n uint) Uint128 {
	n &= 127
	if n == 0 {
		return u
	}
	sign := uint64(int64(u.Hi) >> 63)
	if n >= 64 {
		return Uint128{Lo: uint64(int64(u.Hi) >> (n - 64)), Hi: sign}
	}
	return Uint128{Lo: (u.Lo >> n) | (u.Hi << (64 - n)), Hi: uint64(int64(u.Hi) >> n)}
}

// DivModU divides u by d using a bounded 128-iteration binary long division.
// Returns ok=false when d is zero.
func (u Uint128) DivModU(d Uint128) (q, r Uint128, ok bool) {
	if d.IsZero() {
		return Uint128{}, Uint128{}, false
	}
	for i := 127; i >= 0; i-- {
		// r = (r << 1) | bit(u, i)
		carry := r.Lo >> 63
		r.Lo <<= 1
		r.Hi = (r.Hi << 1) | carry
		var bit uint64
		if i >= 64 {
			bit = (u.Hi >> uint(i-64)) & 1
		} else {
			bit = (u.Lo >> uint(i)) & 1
		}
		r.Lo |= bit
		if r.CmpU(d) >= 0 {
			r = r.Sub(d)
			if i >= 64 {
				q.Hi |= uint64(1) << uint(i-64)
			} else {
				q.Lo |= uint64(1) << uint(i)
			}
		}
	}
	return q, r, true
}

// MinInt128 is -2^127 in two's complement.
var MinInt128 = Uint128{Lo: 0, Hi: 1 << 63}

// MaxInt128 is 2^127 - 1 in two's complement.
var MaxInt128 = Uint128{Lo: ^uint64(0), Hi: (^uint64(0)) >> 1}

// MaxUint128 is 2^128 - 1.
var MaxUint128 = Uint128{Lo: ^uint64(0), Hi: ^uint64(0)}

// NegOne128 is -1 in two's complement.
var NegOne128 = MaxUint128

// DivModS performs truncating signed division and remainder.
// Returns ok=false on division by zero or MIN / -1 (caller handles MIN % -1 == 0).
func (u Uint128) DivModS(d Uint128) (q, r Uint128, divByZero, overflow bool) {
	if d.IsZero() {
		return Uint128{}, Uint128{}, true, false
	}
	if u.Eq(MinInt128) && d.Eq(NegOne128) {
		return Uint128{}, Uint128{}, false, true
	}
	un, dn := u.IsNeg(), d.IsNeg()
	ua, da := u, d
	if un {
		ua = u.Neg()
	}
	if dn {
		da = d.Neg()
	}
	q, r, _ = ua.DivModU(da)
	if un != dn {
		q = q.Neg()
	}
	if un {
		r = r.Neg()
	}
	return q, r, false, false
}

// Uint128FromBits constructs a Uint128 from lo and hi limbs.
func Uint128FromBits(lo, hi uint64) Uint128 { return Uint128{Lo: lo, Hi: hi} }

// Uint128FromInt64 sign-extends v to 128 bits.
func Uint128FromInt64(v int64) Uint128 {
	hi := uint64(0)
	if v < 0 {
		hi = ^uint64(0)
	}
	return Uint128{Lo: uint64(v), Hi: hi}
}

// Int128ToFloat rounds a signed 128-bit integer once to IEEE-754 f32 or f64.
func (u Uint128) Int128ToFloat(dst Type) float64 {
	if u.IsNeg() {
		return -u.Neg().Uint128ToFloat(dst)
	}
	return u.Uint128ToFloat(dst)
}

// Uint128ToFloat rounds an unsigned 128-bit integer once to IEEE-754 f32 or f64.
// Uses sticky-bit rounding when truncating past the destination mantissa width so
// there is no double rounding.
func (u Uint128) Uint128ToFloat(dst Type) float64 {
	if u.IsZero() {
		return 0
	}
	if u.Hi == 0 {
		return FloatFromInt(u.Lo, false, dst)
	}
	// Bit length in [65, 128].
	n := 64 + bits.Len64(u.Hi)
	if dst.Kind == TypeF32 {
		// Round once to 24 significand bits (round-to-nearest-even).
		const sig = 24
		shift := uint(n - sig)
		m := u.ShrU(shift).Lo
		half := Uint128{Lo: 1}.Shl(shift - 1)
		mask := Uint128{Lo: 1}.Shl(shift).Sub(Uint128{Lo: 1})
		rem := u.And(mask)
		cmp := rem.CmpU(half)
		if cmp > 0 || (cmp == 0 && (m&1) != 0) {
			m++
			if m == (1 << sig) {
				m >>= 1
				shift++
			}
		}
		return float64(float32(math.Ldexp(float64(m), int(shift))))
	}
	// Round once to 53 significand bits (round-to-nearest-even).
	const sig = 53
	shift := uint(n - sig)
	m := u.ShrU(shift).Lo
	half := Uint128{Lo: 1}.Shl(shift - 1)
	mask := Uint128{Lo: 1}.Shl(shift).Sub(Uint128{Lo: 1})
	rem := u.And(mask)
	cmp := rem.CmpU(half)
	if cmp > 0 || (cmp == 0 && (m&1) != 0) {
		m++
		if m == (1 << sig) {
			m >>= 1
			shift++
		}
	}
	return math.Ldexp(float64(m), int(shift))
}

// FloatToUint128 truncates a finite float toward zero to u128.
// Returns ok=false on NaN, Inf, negative (<= -1.0), or >= 2^128.
func FloatToUint128(f float64) (Uint128, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Uint128{}, false
	}
	t := math.Trunc(f)
	if t < 0 {
		return Uint128{}, false
	}
	if t == 0 {
		return Uint128{}, true
	}
	frac, exp := math.Frexp(t)
	// t = frac * 2^exp, with 0.5 <= frac < 1.0, so 1 <= exp.
	if exp > 128 {
		return Uint128{}, false
	}
	// Extract exact 53-bit integer significand.
	mant := uint64(math.Ldexp(frac, 53))
	shift := exp - 53
	if shift >= 0 {
		return Uint128{Lo: mant}.Shl(uint(shift)), true
	}
	return Uint128{Lo: mant >> uint(-shift)}, true
}

// FloatToInt128 truncates a finite float toward zero to i128.
// Returns ok=false on NaN, Inf, < -2^127, or >= 2^127.
func FloatToInt128(f float64) (Uint128, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Uint128{}, false
	}
	t := math.Trunc(f)
	if t == 0 {
		return Uint128{}, true
	}
	neg := t < 0
	if neg {
		t = -t
	}
	u, ok := FloatToUint128(t)
	if !ok {
		return Uint128{}, false
	}
	if neg {
		if u.CmpU(MinInt128) > 0 {
			return Uint128{}, false
		}
		return u.Neg(), true
	}
	if u.CmpU(MaxInt128) > 0 {
		return Uint128{}, false
	}
	return u, true
}

// FormatUint128 renders u in base 10.
func (u Uint128) FormatUint128() string {
	if u.Hi == 0 {
		return strconv.FormatUint(u.Lo, 10)
	}
	var buf [40]byte
	i := len(buf)
	cur := u
	ten := Uint128{Lo: 10}
	for !cur.IsZero() {
		q, r, _ := cur.DivModU(ten)
		i--
		buf[i] = byte('0' + r.Lo)
		cur = q
	}
	return string(buf[i:])
}

// FormatInt128 renders u as a signed two's-complement decimal integer.
func (u Uint128) FormatInt128() string {
	if !u.IsNeg() {
		return u.FormatUint128()
	}
	return "-" + u.Neg().FormatUint128()
}
