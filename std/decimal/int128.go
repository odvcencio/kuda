// Package decimal provides exact 128-bit scaled fixed-point decimal arithmetic
// (Dec128, scale 0..18) and mainframe wire codecs (IBM BCD COMP-3 packed decimal,
// DISPLAY signed zoned decimal, CP037 EBCDIC/ASCII fixed-width records, and
// @wire REDEFINES overlays) with zero floating-point drift.
package decimal

import "math/bits"

// Int128 represents a signed two's-complement 128-bit integer.
type Int128 struct {
	Lo uint64
	Hi int64
}

// Uint128 represents an unsigned 128-bit integer.
type Uint128 struct {
	Lo uint64
	Hi uint64
}

// u256 is an internal unsigned 256-bit integer stored little-endian by 64-bit limb.
type u256 struct {
	w [4]uint64
}

var (
	// MinInt128 is -2^127.
	MinInt128 = Int128{Lo: 0, Hi: -1 << 63}
	// MaxInt128 is 2^127 - 1.
	MaxInt128 = Int128{Lo: ^uint64(0), Hi: (1 << 63) - 1}
	// absMinInt128 is 2^127 as Uint128.
	absMinInt128 = Uint128{Lo: 0, Hi: 1 << 63}
	// maxPosInt128U is 2^127 - 1 as Uint128.
	maxPosInt128U = Uint128{Lo: ^uint64(0), Hi: (1 << 63) - 1}

	// pow10U128 holds exact powers 10^0 .. 10^38 (10^38 < 2^127 - 1).
	pow10U128 [39]Uint128
)

func init() {
	pow10U128[0] = Uint128{Lo: 1, Hi: 0}
	for i := 1; i < len(pow10U128); i++ {
		pow10U128[i], _ = pow10U128[i-1].MulU64(10)
	}
}

// Int128FromInt64 sign-extends v to Int128.
func Int128FromInt64(v int64) Int128 {
	var hi int64
	if v < 0 {
		hi = -1
	}
	return Int128{Lo: uint64(v), Hi: hi}
}

// Int128FromWords reconstructs an Int128 from [2]int64 where words[0] is the
// low 64 bits and words[1] is the signed high 64 bits.
func Int128FromWords(words [2]int64) Int128 {
	return Int128{Lo: uint64(words[0]), Hi: words[1]}
}

// Words returns the raw [2]int64 representation (low word, high word).
func (x Int128) Words() [2]int64 {
	return [2]int64{int64(x.Lo), x.Hi}
}

// IsZero reports whether x == 0.
func (x Int128) IsZero() bool { return x.Lo == 0 && x.Hi == 0 }

// IsNeg reports whether x < 0.
func (x Int128) IsNeg() bool { return x.Hi < 0 }

// Sign returns -1, 0, or +1.
func (x Int128) Sign() int {
	if x.Hi < 0 {
		return -1
	}
	if x.Hi > 0 || x.Lo != 0 {
		return 1
	}
	return 0
}

// ToInt64 converts x to int64 if it fits without overflow.
func (x Int128) ToInt64() (int64, bool) {
	v := int64(x.Lo)
	if v < 0 {
		if x.Hi != -1 {
			return 0, false
		}
	} else {
		if x.Hi != 0 {
			return 0, false
		}
	}
	return v, true
}

// Cmp compares two signed 128-bit integers (-1, 0, +1).
func (x Int128) Cmp(y Int128) int {
	if x.Hi < y.Hi {
		return -1
	}
	if x.Hi > y.Hi {
		return 1
	}
	if x.Lo < y.Lo {
		return -1
	}
	if x.Lo > y.Lo {
		return 1
	}
	return 0
}

// Neg returns -x and ok=false if x == MinInt128.
func (x Int128) Neg() (Int128, bool) {
	if x == MinInt128 {
		return Int128{}, false
	}
	lo := ^x.Lo + 1
	hi := ^x.Hi
	if lo == 0 {
		hi++
	}
	return Int128{Lo: lo, Hi: hi}, true
}

// AbsU returns |x| as Uint128 and whether x was negative.
func (x Int128) AbsU() (Uint128, bool) {
	if x.Hi >= 0 {
		return Uint128{Lo: x.Lo, Hi: uint64(x.Hi)}, false
	}
	lo := ^x.Lo + 1
	hi := ^uint64(x.Hi)
	if lo == 0 {
		hi++
	}
	return Uint128{Lo: lo, Hi: hi}, true
}

// Int128FromAbsSign converts a magnitude and sign to a signed Int128,
// returning ok=false if the value overflows signed 128-bit range.
func Int128FromAbsSign(mag Uint128, neg bool) (Int128, bool) {
	if mag.IsZero() {
		return Int128{}, true
	}
	if !neg {
		if mag.Cmp(maxPosInt128U) > 0 {
			return Int128{}, false
		}
		return Int128{Lo: mag.Lo, Hi: int64(mag.Hi)}, true
	}
	if mag.Cmp(absMinInt128) > 0 {
		return Int128{}, false
	}
	if mag == absMinInt128 {
		return MinInt128, true
	}
	lo := ^mag.Lo + 1
	hi := ^mag.Hi
	if lo == 0 {
		hi++
	}
	return Int128{Lo: lo, Hi: int64(hi)}, true
}

// AddChecked computes x + y with signed 128-bit overflow detection.
func (x Int128) AddChecked(y Int128) (Int128, bool) {
	lo, carry := bits.Add64(x.Lo, y.Lo, 0)
	hiU, _ := bits.Add64(uint64(x.Hi), uint64(y.Hi), carry)
	hi := int64(hiU)
	// Signed overflow occurs iff operands share sign and result differs.
	if ((x.Hi ^ hi) & (y.Hi ^ hi)) < 0 {
		return Int128{}, false
	}
	return Int128{Lo: lo, Hi: hi}, true
}

// SubChecked computes x - y with signed 128-bit overflow detection.
func (x Int128) SubChecked(y Int128) (Int128, bool) {
	lo, borrow := bits.Sub64(x.Lo, y.Lo, 0)
	hiU, _ := bits.Sub64(uint64(x.Hi), uint64(y.Hi), borrow)
	hi := int64(hiU)
	// Signed overflow occurs iff x and y have opposite signs and result disagrees with x.
	if ((x.Hi ^ y.Hi) & (x.Hi ^ hi)) < 0 {
		return Int128{}, false
	}
	return Int128{Lo: lo, Hi: hi}, true
}

// ── Uint128 helpers ───────────────────────────────────────────────────────────

func (u Uint128) IsZero() bool { return u.Lo == 0 && u.Hi == 0 }

func (u Uint128) Cmp(v Uint128) int {
	if u.Hi < v.Hi {
		return -1
	}
	if u.Hi > v.Hi {
		return 1
	}
	if u.Lo < v.Lo {
		return -1
	}
	if u.Lo > v.Lo {
		return 1
	}
	return 0
}

func (u Uint128) Add(v Uint128) (Uint128, bool) {
	lo, c := bits.Add64(u.Lo, v.Lo, 0)
	hi, c2 := bits.Add64(u.Hi, v.Hi, c)
	return Uint128{Lo: lo, Hi: hi}, c2 == 0
}

func (u Uint128) AddU64(v uint64) (Uint128, bool) {
	lo, c := bits.Add64(u.Lo, v, 0)
	hi, c2 := bits.Add64(u.Hi, 0, c)
	return Uint128{Lo: lo, Hi: hi}, c2 == 0
}

func (u Uint128) Sub(v Uint128) (Uint128, bool) {
	lo, b := bits.Sub64(u.Lo, v.Lo, 0)
	hi, b2 := bits.Sub64(u.Hi, v.Hi, b)
	return Uint128{Lo: lo, Hi: hi}, b2 == 0
}

func (u Uint128) MulU64(m uint64) (Uint128, bool) {
	hi1, lo := bits.Mul64(u.Lo, m)
	hi2, mid := bits.Mul64(u.Hi, m)
	hi, c := bits.Add64(hi1, mid, 0)
	return Uint128{Lo: lo, Hi: hi}, hi2 == 0 && c == 0
}

func (u Uint128) DivModU64(d uint64) (Uint128, uint64) {
	qHi, rHi := bits.Div64(0, u.Hi, d)
	qLo, rLo := bits.Div64(rHi, u.Lo, d)
	return Uint128{Lo: qLo, Hi: qHi}, rLo
}

// mulU128ToU256 computes the exact 256-bit unsigned product u * v.
func mulU128ToU256(u, v Uint128) u256 {
	p0Hi, p0Lo := bits.Mul64(u.Lo, v.Lo)
	p1Hi, p1Lo := bits.Mul64(u.Lo, v.Hi)
	p2Hi, p2Lo := bits.Mul64(u.Hi, v.Lo)
	p3Hi, p3Lo := bits.Mul64(u.Hi, v.Hi)

	var r u256
	r.w[0] = p0Lo

	// Column 1: p0Hi + p1Lo + p2Lo
	var c1, c2 uint64
	r.w[1], c1 = bits.Add64(p0Hi, p1Lo, 0)
	r.w[1], c2 = bits.Add64(r.w[1], p2Lo, 0)
	carry1 := c1 + c2

	// Column 2: p1Hi + p2Hi + p3Lo + carry1
	var c3, c4, c5 uint64
	r.w[2], c3 = bits.Add64(p1Hi, p2Hi, 0)
	r.w[2], c4 = bits.Add64(r.w[2], p3Lo, 0)
	r.w[2], c5 = bits.Add64(r.w[2], carry1, 0)
	carry2 := c3 + c4 + c5

	// Column 3: p3Hi + carry2
	r.w[3] = p3Hi + carry2
	return r
}

// ── u256 exact helpers ────────────────────────────────────────────────────────

func u256FromU128(u Uint128) u256 {
	return u256{w: [4]uint64{u.Lo, u.Hi, 0, 0}}
}

func (a u256) isZero() bool {
	return (a.w[0] | a.w[1] | a.w[2] | a.w[3]) == 0
}

func (a u256) fitsU128() bool {
	return a.w[2] == 0 && a.w[3] == 0
}

func (a u256) toU128() Uint128 {
	return Uint128{Lo: a.w[0], Hi: a.w[1]}
}

func (a u256) cmp(b u256) int {
	for i := 3; i >= 0; i-- {
		if a.w[i] < b.w[i] {
			return -1
		}
		if a.w[i] > b.w[i] {
			return 1
		}
	}
	return 0
}

func (a u256) sub(b u256) u256 {
	var out u256
	var borrow uint64
	for i := 0; i < 4; i++ {
		out.w[i], borrow = bits.Sub64(a.w[i], b.w[i], borrow)
	}
	return out
}

func (a u256) bitLen() int {
	for i := 3; i >= 0; i-- {
		if a.w[i] != 0 {
			return i*64 + bits.Len64(a.w[i])
		}
	}
	return 0
}

func (a u256) bit(idx int) uint64 {
	return (a.w[idx>>6] >> uint(idx&63)) & 1
}

func (a *u256) setBit(idx int) {
	a.w[idx>>6] |= uint64(1) << uint(idx&63)
}

func (a *u256) shl1() {
	a.w[3] = (a.w[3] << 1) | (a.w[2] >> 63)
	a.w[2] = (a.w[2] << 1) | (a.w[1] >> 63)
	a.w[1] = (a.w[1] << 1) | (a.w[0] >> 63)
	a.w[0] <<= 1
}

// divModU256 computes exact unsigned 256-bit quotient and remainder (den > 0).
// Zero allocations, exact for all 256-bit dividends and divisors.
func divModU256(num, den u256) (quo, rem u256) {
	if num.cmp(den) < 0 {
		return u256{}, num
	}
	// Fast path when both fit in 64 bits.
	if num.w[1]|num.w[2]|num.w[3] == 0 && den.w[1]|den.w[2]|den.w[3] == 0 {
		q := num.w[0] / den.w[0]
		r := num.w[0] % den.w[0]
		return u256{w: [4]uint64{q}}, u256{w: [4]uint64{r}}
	}
	// Fast path when divisor fits in 64 bits.
	if den.w[1]|den.w[2]|den.w[3] == 0 {
		d := den.w[0]
		var r uint64
		for i := 3; i >= 0; i-- {
			quo.w[i], r = bits.Div64(r, num.w[i], d)
		}
		rem.w[0] = r
		return quo, rem
	}

	nBits := num.bitLen()
	for i := nBits - 1; i >= 0; i-- {
		rem.shl1()
		rem.w[0] |= num.bit(i)
		if rem.cmp(den) >= 0 {
			rem = rem.sub(den)
			quo.setBit(i)
		}
	}
	return quo, rem
}

// mulU256ByU128Checked computes a * b (exact in 256 bits), returning ok=false if overflow > 256 bits.
func mulU256ByU128Checked(a u256, b Uint128) (u256, bool) {
	var r u256
	// a = a0 + a1*2^64 + a2*2^128 + a3*2^192
	// b = b0 + b1*2^64
	bLimbs := [2]uint64{b.Lo, b.Hi}
	for i := 0; i < 4; i++ {
		if a.w[i] == 0 {
			continue
		}
		for j := 0; j < 2; j++ {
			if bLimbs[j] == 0 {
				continue
			}
			hi, lo := bits.Mul64(a.w[i], bLimbs[j])
			k := i + j
			if k >= 4 {
				return u256{}, false
			}
			var c uint64
			r.w[k], c = bits.Add64(r.w[k], lo, 0)
			// Propagate hi + c
			k++
			if k < 4 {
				var c2 uint64
				r.w[k], c2 = bits.Add64(r.w[k], hi, c)
				c = c2
				for m := k + 1; m < 4 && c != 0; m++ {
					r.w[m], c = bits.Add64(r.w[m], 0, c)
				}
				if c != 0 {
					return u256{}, false
				}
			} else if hi != 0 || c != 0 {
				return u256{}, false
			}
		}
	}
	return r, true
}
