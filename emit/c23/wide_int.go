package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func emitC23Binary128(op string, ty, lt, rt ir.Type, l, r string) string {
	toU := func(t ir.Type, expr string) string {
		if t.Kind == ir.TypeU128 {
			return expr
		}
		if t.Kind == ir.TypeI128 {
			return fmt.Sprintf("kd_i128_bits(%s)", expr)
		}
		if t.IsSigned() {
			return fmt.Sprintf("kd_i128_bits(kd_i128_from_i64((int64_t)(%s)))", expr)
		}
		return fmt.Sprintf("kd_u128_from_u64((uint64_t)(%s))", expr)
	}
	toI := func(t ir.Type, expr string) string {
		if t.Kind == ir.TypeI128 {
			return expr
		}
		if t.Kind == ir.TypeU128 {
			return fmt.Sprintf("kd_u128_as_i128(%s)", expr)
		}
		if t.IsSigned() {
			return fmt.Sprintf("kd_i128_from_i64((int64_t)(%s))", expr)
		}
		return fmt.Sprintf("kd_u128_as_i128(kd_u128_from_u64((uint64_t)(%s)))", expr)
	}
	wrap := func(uExpr string) string {
		if ty.Kind == ir.TypeI128 {
			return fmt.Sprintf("kd_u128_as_i128(%s)", uExpr)
		}
		return uExpr
	}
	lu, ru := toU(lt, l), toU(rt, r)
	cmpSigned := lt.IsSigned() || rt.IsSigned()
	if lt.IsUnsigned() || rt.IsUnsigned() {
		cmpSigned = false
	}
	switch op {
	case "+":
		return wrap(fmt.Sprintf("kd_u128_add(%s, %s)", lu, ru))
	case "-":
		return wrap(fmt.Sprintf("kd_u128_sub(%s, %s)", lu, ru))
	case "*":
		return wrap(fmt.Sprintf("kd_u128_mul(%s, %s)", lu, ru))
	case "/":
		if ty.IsSigned() {
			return fmt.Sprintf("kd_i128_div(%s, %s)", toI(lt, l), toI(rt, r))
		}
		return fmt.Sprintf("kd_u128_div(%s, %s)", lu, ru)
	case "%":
		if ty.IsSigned() {
			return fmt.Sprintf("kd_i128_rem(%s, %s)", toI(lt, l), toI(rt, r))
		}
		return fmt.Sprintf("kd_u128_rem(%s, %s)", lu, ru)
	case "&":
		return wrap(fmt.Sprintf("kd_u128_and(%s, %s)", lu, ru))
	case "|":
		return wrap(fmt.Sprintf("kd_u128_or(%s, %s)", lu, ru))
	case "^":
		return wrap(fmt.Sprintf("kd_u128_xor(%s, %s)", lu, ru))
	case "<<":
		return wrap(fmt.Sprintf("kd_u128_shl(%s, (uint32_t)(%s).lo)", lu, ru))
	case ">>":
		if ty.IsSigned() {
			return fmt.Sprintf("kd_i128_shr(%s, (uint32_t)(%s).lo)", toI(lt, l), ru)
		}
		return fmt.Sprintf("kd_u128_shr(%s, (uint32_t)(%s).lo)", lu, ru)
	case "==":
		return fmt.Sprintf("kd_u128_eq(%s, %s)", lu, ru)
	case "!=":
		return fmt.Sprintf("kd_u128_ne(%s, %s)", lu, ru)
	case "<", "<=", ">", ">=":
		if cmpSigned {
			return fmt.Sprintf("(kd_i128_cmp(%s, %s) %s 0)", toI(lt, l), toI(rt, r), op)
		}
		return fmt.Sprintf("(kd_u128_cmp(%s, %s) %s 0)", lu, ru, op)
	}
	return fmt.Sprintf("((%s) %s (%s))", l, op, r)
}

func emitC23Cast128(src, dst ir.Type, expr string) string {
	// 128 <-> 128
	if src.Is128Bit() && dst.Is128Bit() {
		if src.Kind == dst.Kind {
			return expr
		}
		if dst.Kind == ir.TypeI128 {
			return fmt.Sprintf("kd_u128_as_i128(%s)", expr)
		}
		return fmt.Sprintf("kd_i128_bits(%s)", expr)
	}
	// src -> 128
	if dst.Is128Bit() {
		if src.IsFloat() {
			if dst.Kind == ir.TypeI128 {
				return fmt.Sprintf("kd_f64_to_i128((double)(%s))", expr)
			}
			return fmt.Sprintf("kd_f64_to_u128((double)(%s))", expr)
		}
		if src.IsSigned() {
			iExpr := fmt.Sprintf("kd_i128_from_i64((int64_t)(%s))", expr)
			if dst.Kind == ir.TypeU128 {
				return fmt.Sprintf("kd_i128_bits(%s)", iExpr)
			}
			return iExpr
		}
		uExpr := fmt.Sprintf("kd_u128_from_u64((uint64_t)(%s))", expr)
		if dst.Kind == ir.TypeI128 {
			return fmt.Sprintf("kd_u128_as_i128(%s)", uExpr)
		}
		return uExpr
	}
	// 128 -> dst
	if dst.IsFloat() {
		if src.Kind == ir.TypeI128 {
			if dst.Kind == ir.TypeF32 {
				return fmt.Sprintf("kd_i128_to_f32(%s)", expr)
			}
			return fmt.Sprintf("kd_i128_to_f64(%s)", expr)
		}
		if dst.Kind == ir.TypeF32 {
			return fmt.Sprintf("kd_u128_to_f32(%s)", expr)
		}
		return fmt.Sprintf("kd_u128_to_f64(%s)", expr)
	}
	if dst.Kind == ir.TypeBool {
		bits := expr
		if src.Kind == ir.TypeI128 {
			bits = fmt.Sprintf("kd_i128_bits(%s)", expr)
		}
		return fmt.Sprintf("(!kd_u128_is_zero(%s))", bits)
	}
	lo := fmt.Sprintf("(%s).lo", expr)
	switch dst.EffectiveKind() {
	case ir.TypeU8:
		return fmt.Sprintf("((uint8_t)%s)", lo)
	case ir.TypeI8:
		return fmt.Sprintf("((int8_t)%s)", lo)
	case ir.TypeU16:
		return fmt.Sprintf("((uint16_t)%s)", lo)
	case ir.TypeI16:
		return fmt.Sprintf("((int16_t)%s)", lo)
	case ir.TypeU32:
		return fmt.Sprintf("((uint32_t)%s)", lo)
	case ir.TypeI32:
		return fmt.Sprintf("((int32_t)%s)", lo)
	case ir.TypeU64:
		return fmt.Sprintf("((uint64_t)%s)", lo)
	case ir.TypeI64:
		return fmt.Sprintf("((int64_t)%s)", lo)
	case ir.TypeUsize:
		return fmt.Sprintf("((size_t)%s)", lo)
	case ir.TypeIsize:
		return fmt.Sprintf("((ptrdiff_t)%s)", lo)
	default:
		return lo
	}
}

// emitWideIntRuntime emits portable C23 128-bit integer structs and helpers.
// Uses unsigned __int128 internally when supported (never signed __int128, so
// wrapping arithmetic has zero C UB), and pure-C23 64-bit limb helpers on ftlc
// or targets without __int128. Zero recursion, zero allocations.
func emitWideIntRuntime(b *strings.Builder) {
	b.WriteString(`
/* ── Wave 3A: Native 128-bit integers (kd_u128 / kd_i128) ────────────────── */
#ifndef KD_WIDE_INT_DEFINED
#define KD_WIDE_INT_DEFINED
typedef struct kd_u128 { uint64_t lo; uint64_t hi; } kd_u128;
typedef struct kd_i128 { uint64_t lo; uint64_t hi; } kd_i128;
_Static_assert(sizeof(kd_u128) == 16, "kd_u128 size");
_Static_assert(_Alignof(kd_u128) == 8, "kd_u128 align");
_Static_assert(offsetof(kd_u128, lo) == 0, "kd_u128.lo offset");
_Static_assert(offsetof(kd_u128, hi) == 8, "kd_u128.hi offset");
_Static_assert(sizeof(kd_i128) == 16, "kd_i128 size");
_Static_assert(_Alignof(kd_i128) == 8, "kd_i128 align");
_Static_assert(offsetof(kd_i128, lo) == 0, "kd_i128.lo offset");
_Static_assert(offsetof(kd_i128, hi) == 8, "kd_i128.hi offset");

static inline kd_u128 kd_u128_from_u64(uint64_t v) { kd_u128 r = { v, 0u }; return r; }
static inline kd_i128 kd_i128_from_i64(int64_t v) {
    uint64_t uv = (uint64_t)v;
    kd_i128 r = { uv, (uv >> 63) ? UINT64_MAX : 0u };
    return r;
}
static inline kd_u128 kd_i128_bits(kd_i128 x) { kd_u128 r = { x.lo, x.hi }; return r; }
static inline kd_i128 kd_u128_as_i128(kd_u128 x) { kd_i128 r = { x.lo, x.hi }; return r; }
static inline kd_u128 kd_u128_add(kd_u128 a, kd_u128 b) {
    uint64_t lo = a.lo + b.lo;
    uint64_t carry = (lo < a.lo) ? 1u : 0u;
    kd_u128 r = { lo, a.hi + b.hi + carry };
    return r;
}
static inline kd_u128 kd_u128_sub(kd_u128 a, kd_u128 b) {
    uint64_t borrow = (a.lo < b.lo) ? 1u : 0u;
    kd_u128 r = { a.lo - b.lo, a.hi - b.hi - borrow };
    return r;
}
static inline kd_u128 kd_u128_neg(kd_u128 a) {
    kd_u128 z = { 0u, 0u };
    return kd_u128_sub(z, a);
}
static inline kd_u128 kd_u128_and(kd_u128 a, kd_u128 b) { kd_u128 r = { a.lo & b.lo, a.hi & b.hi }; return r; }
static inline kd_u128 kd_u128_or(kd_u128 a, kd_u128 b)  { kd_u128 r = { a.lo | b.lo, a.hi | b.hi }; return r; }
static inline kd_u128 kd_u128_xor(kd_u128 a, kd_u128 b) { kd_u128 r = { a.lo ^ b.lo, a.hi ^ b.hi }; return r; }
static inline kd_u128 kd_u128_not(kd_u128 a)            { kd_u128 r = { ~a.lo, ~a.hi }; return r; }
static inline bool kd_u128_is_zero(kd_u128 a)           { return (a.lo | a.hi) == 0u; }
static inline bool kd_u128_eq(kd_u128 a, kd_u128 b)     { return a.lo == b.lo && a.hi == b.hi; }
static inline bool kd_u128_ne(kd_u128 a, kd_u128 b)     { return a.lo != b.lo || a.hi != b.hi; }
static inline int kd_u128_cmp(kd_u128 a, kd_u128 b) {
    if (a.hi != b.hi) return (a.hi < b.hi) ? -1 : 1;
    if (a.lo != b.lo) return (a.lo < b.lo) ? -1 : 1;
    return 0;
}
static inline int kd_i128_cmp(kd_i128 a, kd_i128 b) {
    bool an = (a.hi >> 63) != 0u;
    bool bn = (b.hi >> 63) != 0u;
    if (an != bn) return an ? -1 : 1;
    return kd_u128_cmp(kd_i128_bits(a), kd_i128_bits(b));
}
static inline kd_u128 kd_u64_mul_wide(uint64_t a, uint64_t b) {
#if defined(__SIZEOF_INT128__) && !defined(__FTLC__)
    unsigned __int128 p = (unsigned __int128)a * (unsigned __int128)b;
    kd_u128 r = { (uint64_t)p, (uint64_t)(p >> 64) };
    return r;
#else
    uint64_t al = a & 0xffffffffULL;
    uint64_t ah = a >> 32;
    uint64_t bl = b & 0xffffffffULL;
    uint64_t bh = b >> 32;
    uint64_t p0 = al * bl;
    uint64_t p1 = al * bh;
    uint64_t p2 = ah * bl;
    uint64_t p3 = ah * bh;
    uint64_t mid = (p0 >> 32) + (p1 & 0xffffffffULL) + (p2 & 0xffffffffULL);
    uint64_t lo = (p0 & 0xffffffffULL) | (mid << 32);
    uint64_t hi = p3 + (p1 >> 32) + (p2 >> 32) + (mid >> 32);
    kd_u128 r = { lo, hi };
    return r;
#endif
}
static inline uint64_t kd_u64_mul_hi(uint64_t a, uint64_t b) {
    return kd_u64_mul_wide(a, b).hi;
}
static inline int64_t kd_i64_mul_hi(int64_t a, int64_t b) {
    uint64_t ua = (uint64_t)a, ub = (uint64_t)b;
    uint64_t hi = kd_u64_mul_wide(ua, ub).hi;
    if (ua >> 63) hi -= ub;
    if (ub >> 63) hi -= ua;
    return (int64_t)hi;
}
static inline kd_u128 kd_u128_mul(kd_u128 a, kd_u128 b) {
    kd_u128 p = kd_u64_mul_wide(a.lo, b.lo);
    p.hi += a.lo * b.hi + a.hi * b.lo;
    return p;
}
static inline kd_u128 kd_u128_mul_hi(kd_u128 a, kd_u128 b) {
    kd_u128 p0 = kd_u64_mul_wide(a.lo, b.lo);
    kd_u128 p1 = kd_u64_mul_wide(a.lo, b.hi);
    kd_u128 p2 = kd_u64_mul_wide(a.hi, b.lo);
    kd_u128 p3 = kd_u64_mul_wide(a.hi, b.hi);
    uint64_t s1 = p0.hi + p1.lo;
    uint64_t c1 = (s1 < p0.hi) ? 1u : 0u;
    uint64_t s1b = s1 + p2.lo;
    uint64_t c2 = (s1b < s1) ? 1u : 0u;
    uint64_t carry1 = c1 + c2;
    uint64_t s2 = p1.hi + p2.hi;
    uint64_t c3 = (s2 < p1.hi) ? 1u : 0u;
    uint64_t s2b = s2 + p3.lo;
    uint64_t c4 = (s2b < s2) ? 1u : 0u;
    uint64_t lo = s2b + carry1;
    uint64_t c5 = (lo < s2b) ? 1u : 0u;
    kd_u128 r = { lo, p3.hi + c3 + c4 + c5 };
    return r;
}
static inline kd_i128 kd_i128_mul_hi(kd_i128 a, kd_i128 b) {
    kd_u128 ua = kd_i128_bits(a), ub = kd_i128_bits(b);
    kd_u128 hi = kd_u128_mul_hi(ua, ub);
    if (ua.hi >> 63) hi = kd_u128_sub(hi, ub);
    if (ub.hi >> 63) hi = kd_u128_sub(hi, ua);
    return kd_u128_as_i128(hi);
}
static inline kd_u128 kd_u128_shl(kd_u128 a, uint32_t n) {
    n &= 127u;
    if (n == 0u) return a;
    if (n >= 64u) { kd_u128 r = { 0u, a.lo << (n - 64u) }; return r; }
    kd_u128 r = { a.lo << n, (a.hi << n) | (a.lo >> (64u - n)) };
    return r;
}
static inline kd_u128 kd_u128_shr(kd_u128 a, uint32_t n) {
    n &= 127u;
    if (n == 0u) return a;
    if (n >= 64u) { kd_u128 r = { a.hi >> (n - 64u), 0u }; return r; }
    kd_u128 r = { (a.lo >> n) | (a.hi << (64u - n)), a.hi >> n };
    return r;
}
static inline kd_i128 kd_i128_shr(kd_i128 a, uint32_t n) {
    n &= 127u;
    if (n == 0u) return a;
    uint64_t sign = (uint64_t)((int64_t)a.hi >> 63);
    if (n >= 64u) { kd_i128 r = { (uint64_t)((int64_t)a.hi >> (n - 64u)), sign }; return r; }
    kd_i128 r = { (a.lo >> n) | (a.hi << (64u - n)), (uint64_t)((int64_t)a.hi >> n) };
    return r;
}
static inline kd_u128 kd_u128_divmod(kd_u128 n, kd_u128 d, kd_u128 *rem_out) {
    if (kd_u128_is_zero(d)) kd_trap(3);
#if defined(__SIZEOF_INT128__) && !defined(__FTLC__)
    unsigned __int128 un = ((unsigned __int128)n.hi << 64) | (unsigned __int128)n.lo;
    unsigned __int128 ud = ((unsigned __int128)d.hi << 64) | (unsigned __int128)d.lo;
    unsigned __int128 uq = un / ud;
    unsigned __int128 ur = un % ud;
    if (rem_out) { rem_out->lo = (uint64_t)ur; rem_out->hi = (uint64_t)(ur >> 64); }
    kd_u128 q = { (uint64_t)uq, (uint64_t)(uq >> 64) };
    return q;
#else
    kd_u128 q = { 0u, 0u };
    kd_u128 r = { 0u, 0u };
    for (int i = 127; i >= 0; i--) {
        uint64_t carry = r.lo >> 63;
        r.lo <<= 1;
        r.hi = (r.hi << 1) | carry;
        uint64_t bit = (i >= 64) ? ((n.hi >> (i - 64)) & 1u) : ((n.lo >> i) & 1u);
        r.lo |= bit;
        if (kd_u128_cmp(r, d) >= 0) {
            r = kd_u128_sub(r, d);
            if (i >= 64) q.hi |= (1ULL << (i - 64));
            else q.lo |= (1ULL << i);
        }
    }
    if (rem_out) *rem_out = r;
    return q;
#endif
}
static inline kd_u128 kd_u128_div(kd_u128 a, kd_u128 b) { return kd_u128_divmod(a, b, NULL); }
static inline kd_u128 kd_u128_rem(kd_u128 a, kd_u128 b) { kd_u128 r; (void)kd_u128_divmod(a, b, &r); return r; }
static inline kd_i128 kd_i128_div(kd_i128 a, kd_i128 b) {
    if (kd_u128_is_zero(kd_i128_bits(b))) kd_trap(3);
    if (a.lo == 0u && a.hi == (1ULL << 63) && b.lo == UINT64_MAX && b.hi == UINT64_MAX) kd_trap(3);
    bool an = (a.hi >> 63) != 0u;
    bool bn = (b.hi >> 63) != 0u;
    kd_u128 ua = an ? kd_u128_neg(kd_i128_bits(a)) : kd_i128_bits(a);
    kd_u128 ub = bn ? kd_u128_neg(kd_i128_bits(b)) : kd_i128_bits(b);
    kd_u128 q = kd_u128_divmod(ua, ub, NULL);
    if (an != bn) q = kd_u128_neg(q);
    return kd_u128_as_i128(q);
}
static inline kd_i128 kd_i128_rem(kd_i128 a, kd_i128 b) {
    if (kd_u128_is_zero(kd_i128_bits(b))) kd_trap(3);
    if (a.lo == 0u && a.hi == (1ULL << 63) && b.lo == UINT64_MAX && b.hi == UINT64_MAX) {
        kd_i128 z = { 0u, 0u }; return z;
    }
    bool an = (a.hi >> 63) != 0u;
    bool bn = (b.hi >> 63) != 0u;
    kd_u128 ua = an ? kd_u128_neg(kd_i128_bits(a)) : kd_i128_bits(a);
    kd_u128 ub = bn ? kd_u128_neg(kd_i128_bits(b)) : kd_i128_bits(b);
    kd_u128 r;
    (void)kd_u128_divmod(ua, ub, &r);
    if (an) r = kd_u128_neg(r);
    return kd_u128_as_i128(r);
}
static inline double kd_u128_to_f64(kd_u128 u) {
    if (u.hi == 0u) return (double)u.lo;
    int n = 64;
    uint64_t tmp = u.hi;
    while (tmp != 0u) { n++; tmp >>= 1; }
    uint32_t shift = (uint32_t)(n - 53);
    uint64_t m = kd_u128_shr(u, shift).lo;
    kd_u128 one = { 1u, 0u };
    kd_u128 half = kd_u128_shl(one, shift - 1u);
    kd_u128 mask = kd_u128_sub(kd_u128_shl(one, shift), one);
    kd_u128 rem = kd_u128_and(u, mask);
    int cmp = kd_u128_cmp(rem, half);
    if (cmp > 0 || (cmp == 0 && (m & 1u) != 0u)) {
        m++;
        if (m == (1ULL << 53)) { m >>= 1; shift++; }
    }
    return ldexp((double)m, (int)shift);
}
static inline float kd_u128_to_f32(kd_u128 u) {
    if (u.hi == 0u) return (float)u.lo;
    int n = 64;
    uint64_t tmp = u.hi;
    while (tmp != 0u) { n++; tmp >>= 1; }
    uint32_t shift = (uint32_t)(n - 24);
    uint64_t m = kd_u128_shr(u, shift).lo;
    kd_u128 one = { 1u, 0u };
    kd_u128 half = kd_u128_shl(one, shift - 1u);
    kd_u128 mask = kd_u128_sub(kd_u128_shl(one, shift), one);
    kd_u128 rem = kd_u128_and(u, mask);
    int cmp = kd_u128_cmp(rem, half);
    if (cmp > 0 || (cmp == 0 && (m & 1u) != 0u)) {
        m++;
        if (m == (1ULL << 24)) { m >>= 1; shift++; }
    }
    return (float)ldexp((double)m, (int)shift);
}
static inline double kd_i128_to_f64(kd_i128 x) {
    if (x.hi >> 63) return -kd_u128_to_f64(kd_u128_neg(kd_i128_bits(x)));
    return kd_u128_to_f64(kd_i128_bits(x));
}
static inline float kd_i128_to_f32(kd_i128 x) {
    if (x.hi >> 63) return -kd_u128_to_f32(kd_u128_neg(kd_i128_bits(x)));
    return kd_u128_to_f32(kd_i128_bits(x));
}
static inline kd_u128 kd_f64_to_u128(double f) {
    if (!(f == f) || isinf(f)) kd_trap(3);
    double t = trunc(f);
    if (t < 0.0) kd_trap(3);
    if (t == 0.0) { kd_u128 z = { 0u, 0u }; return z; }
    int exp = 0;
    double frac = frexp(t, &exp);
    if (exp > 128) kd_trap(3);
    uint64_t mant = (uint64_t)ldexp(frac, 53);
    int shift = exp - 53;
    kd_u128 r = { mant, 0u };
    if (shift >= 0) return kd_u128_shl(r, (uint32_t)shift);
    r.lo >>= (uint32_t)(-shift);
    return r;
}
static inline kd_i128 kd_f64_to_i128(double f) {
    if (!(f == f) || isinf(f)) kd_trap(3);
    double t = trunc(f);
    if (t == 0.0) { kd_i128 z = { 0u, 0u }; return z; }
    bool neg = t < 0.0;
    if (neg) t = -t;
    kd_u128 u = kd_f64_to_u128(t);
    kd_u128 min_abs = { 0u, 1ULL << 63 };
    if (neg) {
        if (kd_u128_cmp(u, min_abs) > 0) kd_trap(3);
        return kd_u128_as_i128(kd_u128_neg(u));
    }
    kd_u128 max_i = { UINT64_MAX, (UINT64_MAX >> 1) };
    if (kd_u128_cmp(u, max_i) > 0) kd_trap(3);
    return kd_u128_as_i128(u);
}
static inline kd_u128 kd_load_u128le(const uint8_t *p) {
    kd_u128 r; r.lo = kd_load_u64le(p); r.hi = kd_load_u64le(p + 8); return r;
}
static inline kd_i128 kd_load_i128le(const uint8_t *p) {
    return kd_u128_as_i128(kd_load_u128le(p));
}
static inline void kd_store_u128le(uint8_t *p, kd_u128 v) {
    kd_store_u64le(p, v.lo); kd_store_u64le(p + 8, v.hi);
}
static inline void kd_store_i128le(uint8_t *p, kd_i128 v) {
    kd_store_u128le(p, kd_i128_bits(v));
}
#endif
`)
}
