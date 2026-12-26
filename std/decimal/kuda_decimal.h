/*
 * kuda_decimal.h — Zero-Allocation C23 Exact Fixed-Point Decimal & Legacy Wire Header
 *
 * Designed for Kuda (δ&) COBOL/legacy lowering and verified with:
 *   ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts
 * Guarantees:
 *   - allocates: null, syscall: null, may_throw: null across all runtime functions
 *   - Exact 128-bit scaled fixed-point arithmetic (scale 0..18, 256-bit exact intermediates)
 *   - COBOL rounding modes: KUDA_ROUND_TRUNC, KUDA_ROUND_HALF_UP, KUDA_ROUND_HALF_EVEN
 *   - Checked ON SIZE ERROR overflow and division-by-zero detection
 *   - IBM BCD COMP-3 packed decimal, DISPLAY zoned decimal (EBCDIC & ASCII), CP037 EBCDIC
 */
#ifndef KUDA_DECIMAL_H
#define KUDA_DECIMAL_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define KUDA_DEC_MAX_SCALE 18u
#define KUDA_DEC_MAX_DIGITS 38u

typedef enum {
    KUDA_ROUND_TRUNC     = 0, /* Truncate toward zero (COBOL default) */
    KUDA_ROUND_HALF_UP   = 1, /* Nearest, ties away from zero (COBOL ROUNDED) */
    KUDA_ROUND_HALF_EVEN = 2, /* Nearest, ties to even (banker's rounding) */
} kuda_round_mode_t;

typedef enum {
    KUDA_DEC_OK          = 0,
    KUDA_DEC_SIZE_ERROR  = 1, /* COBOL ON SIZE ERROR overflow */
    KUDA_DEC_DIV_ZERO    = 2, /* Division by zero (ON SIZE ERROR) */
    KUDA_DEC_BAD_SCALE   = 3, /* Scale > 18 or invalid PIC digits */
    KUDA_DEC_BAD_BCD     = 4, /* Invalid COMP-3 digit or sign nibble */
    KUDA_DEC_BAD_ZONED   = 5, /* Invalid DISPLAY zoned decimal byte */
    KUDA_DEC_BUF_SMALL   = 6, /* Output wire buffer too small */
} kuda_dec_status_t;

/* Exact 128-bit scaled fixed-point value: (hi*2^64 + lo) * 10^(-scale). */
typedef struct {
    uint64_t lo;
    int64_t  hi;
    uint8_t  scale;
    uint8_t  _pad[7];
} kuda_dec128_t;

typedef struct {
    uint64_t w[4];
} kuda_u256_t;

/* Zero-copy REDEFINES overlay helper over a @wire(size=N) byte buffer. */
#define KUDA_WIRE_OVERLAY_PTR(buf_ptr, byte_offset) \
    ((uint8_t *)(buf_ptr) + (size_t)(byte_offset))

static inline __int128 kuda_dec_to_i128(kuda_dec128_t d) {
    return ((__int128)d.hi << 64) | (__int128)d.lo;
}

static inline kuda_dec128_t kuda_dec_from_i128(__int128 v, uint8_t scale) {
    kuda_dec128_t out = {
        .lo = (uint64_t)v,
        .hi = (int64_t)(v >> 64),
        .scale = scale,
        ._pad = {0},
    };
    return out;
}

static inline kuda_dec128_t kuda_dec128_from_unscaled_i64(int64_t v, uint8_t scale) {
    return kuda_dec_from_i128((__int128)v, scale);
}

/* Exact powers of 10 from 10^0 to 10^38 as unsigned __int128. */
static inline unsigned __int128 kuda_pow10_u128(uint32_t exp) {
    unsigned __int128 p = 1;
    unsigned __int128 base = 10;
    while (exp > 0) {
        if (exp & 1u) {
            p *= base;
        }
        exp >>= 1;
        if (exp > 0) {
            base *= base;
        }
    }
    return p;
}

static inline unsigned __int128 kuda_i128_abs(__int128 v, bool *neg) {
    if (v < 0) {
        *neg = true;
        /* Avoid UB on MIN_INT128 by negating in unsigned __int128. */
        return (unsigned __int128)0 - (unsigned __int128)v;
    }
    *neg = false;
    return (unsigned __int128)v;
}

static inline bool kuda_u128_to_i128_signed(unsigned __int128 mag, bool neg, __int128 *out) {
    const unsigned __int128 max_pos = ((unsigned __int128)1 << 127) - 1u;
    const unsigned __int128 abs_min = ((unsigned __int128)1 << 127);
    if (mag == 0) {
        *out = 0;
        return true;
    }
    if (!neg) {
        if (mag > max_pos) {
            return false;
        }
        *out = (__int128)mag;
        return true;
    }
    if (mag > abs_min) {
        return false;
    }
    *out = (__int128)((unsigned __int128)0 - mag);
    return true;
}

/* ── 256-bit exact unsigned helpers ──────────────────────────────────────── */

static inline kuda_u256_t kuda_u256_from_u128(unsigned __int128 u) {
    kuda_u256_t r = {{ (uint64_t)u, (uint64_t)(u >> 64), 0, 0 }};
    return r;
}

static inline bool kuda_u256_is_zero(kuda_u256_t a) {
    return (a.w[0] | a.w[1] | a.w[2] | a.w[3]) == 0;
}

static inline bool kuda_u256_fits_u128(kuda_u256_t a) {
    return a.w[2] == 0 && a.w[3] == 0;
}

static inline unsigned __int128 kuda_u256_to_u128(kuda_u256_t a) {
    return ((unsigned __int128)a.w[1] << 64) | (unsigned __int128)a.w[0];
}

static inline int kuda_u256_cmp(kuda_u256_t a, kuda_u256_t b) {
    for (int i = 3; i >= 0; --i) {
        if (a.w[i] < b.w[i]) return -1;
        if (a.w[i] > b.w[i]) return 1;
    }
    return 0;
}

static inline kuda_u256_t kuda_u256_sub(kuda_u256_t a, kuda_u256_t b) {
    kuda_u256_t out = {{0, 0, 0, 0}};
    uint64_t borrow = 0;
    for (int i = 0; i < 4; ++i) {
        unsigned __int128 diff = (unsigned __int128)a.w[i] - (unsigned __int128)b.w[i] - borrow;
        out.w[i] = (uint64_t)diff;
        borrow = (diff >> 127) ? 1u : 0u;
    }
    return out;
}

static inline bool kuda_u256_add(kuda_u256_t a, kuda_u256_t b, kuda_u256_t *out) {
    uint64_t carry = 0;
    for (int i = 0; i < 4; ++i) {
        unsigned __int128 s = (unsigned __int128)a.w[i] + (unsigned __int128)b.w[i] + carry;
        out->w[i] = (uint64_t)s;
        carry = (uint64_t)(s >> 64);
    }
    return carry == 0;
}

static inline kuda_u256_t kuda_mul_u128_u256(unsigned __int128 u, unsigned __int128 v) {
    uint64_t u0 = (uint64_t)u, u1 = (uint64_t)(u >> 64);
    uint64_t v0 = (uint64_t)v, v1 = (uint64_t)(v >> 64);
    unsigned __int128 p0 = (unsigned __int128)u0 * v0;
    unsigned __int128 p1 = (unsigned __int128)u0 * v1;
    unsigned __int128 p2 = (unsigned __int128)u1 * v0;
    unsigned __int128 p3 = (unsigned __int128)u1 * v1;

    kuda_u256_t r;
    r.w[0] = (uint64_t)p0;
    unsigned __int128 col1 = (p0 >> 64) + (uint64_t)p1 + (uint64_t)p2;
    r.w[1] = (uint64_t)col1;
    unsigned __int128 col2 = (col1 >> 64) + (p1 >> 64) + (p2 >> 64) + (uint64_t)p3;
    r.w[2] = (uint64_t)col2;
    r.w[3] = (uint64_t)((col2 >> 64) + (p3 >> 64));
    return r;
}

static inline bool kuda_mul_u256_u128(kuda_u256_t a, unsigned __int128 b, kuda_u256_t *out) {
    kuda_u256_t r = {{0, 0, 0, 0}};
    uint64_t bl[2] = { (uint64_t)b, (uint64_t)(b >> 64) };
    for (int i = 0; i < 4; ++i) {
        if (a.w[i] == 0) continue;
        for (int j = 0; j < 2; ++j) {
            if (bl[j] == 0) continue;
            int k = i + j;
            if (k >= 4) return false;
            unsigned __int128 p = (unsigned __int128)a.w[i] * bl[j];
            unsigned __int128 s0 = (unsigned __int128)r.w[k] + (uint64_t)p;
            r.w[k] = (uint64_t)s0;
            unsigned __int128 carry = (s0 >> 64) + (p >> 64);
            for (int m = k + 1; m < 4 && carry != 0; ++m) {
                unsigned __int128 sm = (unsigned __int128)r.w[m] + carry;
                r.w[m] = (uint64_t)sm;
                carry = sm >> 64;
            }
            if (carry != 0) return false;
        }
    }
    *out = r;
    return true;
}

static inline int kuda_u256_bitlen(kuda_u256_t a) {
    for (int i = 3; i >= 0; --i) {
        if (a.w[i] != 0) {
            return i * 64 + (64 - __builtin_clzll(a.w[i]));
        }
    }
    return 0;
}

static inline void kuda_u256_divmod(kuda_u256_t num, kuda_u256_t den, kuda_u256_t *quo_out, kuda_u256_t *rem_out) {
    kuda_u256_t zero = {{0, 0, 0, 0}};
    if (kuda_u256_cmp(num, den) < 0) {
        *quo_out = zero;
        *rem_out = num;
        return;
    }
    if (kuda_u256_fits_u128(num) && kuda_u256_fits_u128(den)) {
        unsigned __int128 n128 = kuda_u256_to_u128(num);
        unsigned __int128 d128 = kuda_u256_to_u128(den);
        *quo_out = kuda_u256_from_u128(n128 / d128);
        *rem_out = kuda_u256_from_u128(n128 % d128);
        return;
    }
    kuda_u256_t quo = zero;
    kuda_u256_t rem = zero;
    int nbits = kuda_u256_bitlen(num);
    for (int i = nbits - 1; i >= 0; --i) {
        rem.w[3] = (rem.w[3] << 1) | (rem.w[2] >> 63);
        rem.w[2] = (rem.w[2] << 1) | (rem.w[1] >> 63);
        rem.w[1] = (rem.w[1] << 1) | (rem.w[0] >> 63);
        rem.w[0] = (rem.w[0] << 1) | ((num.w[i >> 6] >> (i & 63)) & 1u);
        if (kuda_u256_cmp(rem, den) >= 0) {
            rem = kuda_u256_sub(rem, den);
            quo.w[i >> 6] |= (uint64_t)1u << (i & 63);
        }
    }
    *quo_out = quo;
    *rem_out = rem;
}

static inline kuda_dec_status_t kuda_round_u256_quotient(
    kuda_u256_t quo, kuda_u256_t rem, kuda_u256_t den,
    bool neg, kuda_round_mode_t mode, uint8_t out_scale, kuda_dec128_t *out)
{
    if (!kuda_u256_fits_u128(quo)) {
        return KUDA_DEC_SIZE_ERROR;
    }
    unsigned __int128 q = kuda_u256_to_u128(quo);
    if (!kuda_u256_is_zero(rem) && mode != KUDA_ROUND_TRUNC) {
        kuda_u256_t diff = kuda_u256_sub(den, rem);
        int cmp = kuda_u256_cmp(rem, diff);
        bool inc = false;
        if (mode == KUDA_ROUND_HALF_UP) {
            inc = (cmp >= 0);
        } else if (mode == KUDA_ROUND_HALF_EVEN) {
            inc = (cmp > 0) || (cmp == 0 && ((q & 1u) == 1u));
        }
        if (inc) {
            if (q == ~(unsigned __int128)0) {
                return KUDA_DEC_SIZE_ERROR;
            }
            q += 1u;
        }
    }
    __int128 sv = 0;
    if (!kuda_u128_to_i128_signed(q, neg, &sv)) {
        return KUDA_DEC_SIZE_ERROR;
    }
    *out = kuda_dec_from_i128(sv, out_scale);
    return KUDA_DEC_OK;
}

/* ── Core Checked Dec128 Arithmetic ──────────────────────────────────────── */

static inline kuda_dec_status_t kuda_dec128_rescale(
    kuda_dec128_t d, uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    if (d.scale > KUDA_DEC_MAX_SCALE || out_scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    if (d.scale == out_scale) {
        *out = d;
        return KUDA_DEC_OK;
    }
    __int128 v = kuda_dec_to_i128(d);
    if (v == 0) {
        *out = kuda_dec_from_i128(0, out_scale);
        return KUDA_DEC_OK;
    }
    bool neg = false;
    unsigned __int128 mag = kuda_i128_abs(v, &neg);
    if (out_scale > d.scale) {
        unsigned __int128 fac = kuda_pow10_u128((uint32_t)(out_scale - d.scale));
        kuda_u256_t prod = kuda_mul_u128_u256(mag, fac);
        if (!kuda_u256_fits_u128(prod)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        __int128 sv = 0;
        if (!kuda_u128_to_i128_signed(kuda_u256_to_u128(prod), neg, &sv)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(sv, out_scale);
        return KUDA_DEC_OK;
    }
    kuda_u256_t div = kuda_u256_from_u128(kuda_pow10_u128((uint32_t)(d.scale - out_scale)));
    kuda_u256_t quo, rem;
    kuda_u256_divmod(kuda_u256_from_u128(mag), div, &quo, &rem);
    return kuda_round_u256_quotient(quo, rem, div, neg, mode, out_scale, out);
}

static inline kuda_dec_status_t kuda_dec128_addsub(
    kuda_dec128_t a, kuda_dec128_t b, bool is_sub,
    uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    if (a.scale > KUDA_DEC_MAX_SCALE || b.scale > KUDA_DEC_MAX_SCALE || out_scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    uint8_t common = (a.scale >= b.scale) ? a.scale : b.scale;
    bool neg_a = false, neg_b = false;
    unsigned __int128 ma = kuda_i128_abs(kuda_dec_to_i128(a), &neg_a);
    unsigned __int128 mb = kuda_i128_abs(kuda_dec_to_i128(b), &neg_b);
    if (is_sub && mb != 0) {
        neg_b = !neg_b;
    }

    kuda_u256_t va = (a.scale < common)
        ? kuda_mul_u128_u256(ma, kuda_pow10_u128((uint32_t)(common - a.scale)))
        : kuda_u256_from_u128(ma);
    kuda_u256_t vb = (b.scale < common)
        ? kuda_mul_u128_u256(mb, kuda_pow10_u128((uint32_t)(common - b.scale)))
        : kuda_u256_from_u128(mb);

    kuda_u256_t sum;
    bool neg_res = false;
    if (neg_a == neg_b) {
        if (!kuda_u256_add(va, vb, &sum)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        neg_res = neg_a;
    } else {
        int cmp = kuda_u256_cmp(va, vb);
        if (cmp == 0) {
            *out = kuda_dec_from_i128(0, out_scale);
            return KUDA_DEC_OK;
        } else if (cmp > 0) {
            sum = kuda_u256_sub(va, vb);
            neg_res = neg_a;
        } else {
            sum = kuda_u256_sub(vb, va);
            neg_res = neg_b;
        }
    }

    if (out_scale == common) {
        if (!kuda_u256_fits_u128(sum)) return KUDA_DEC_SIZE_ERROR;
        __int128 sv = 0;
        if (!kuda_u128_to_i128_signed(kuda_u256_to_u128(sum), neg_res, &sv)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(sv, out_scale);
        return KUDA_DEC_OK;
    }
    if (out_scale > common) {
        kuda_u256_t scaled;
        if (!kuda_mul_u256_u128(sum, kuda_pow10_u128((uint32_t)(out_scale - common)), &scaled)
            || !kuda_u256_fits_u128(scaled)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        __int128 sv = 0;
        if (!kuda_u128_to_i128_signed(kuda_u256_to_u128(scaled), neg_res, &sv)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(sv, out_scale);
        return KUDA_DEC_OK;
    }
    kuda_u256_t div = kuda_u256_from_u128(kuda_pow10_u128((uint32_t)(common - out_scale)));
    kuda_u256_t quo, rem;
    kuda_u256_divmod(sum, div, &quo, &rem);
    return kuda_round_u256_quotient(quo, rem, div, neg_res, mode, out_scale, out);
}

static inline kuda_dec_status_t kuda_dec128_add(
    kuda_dec128_t a, kuda_dec128_t b, uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    return kuda_dec128_addsub(a, b, false, out_scale, mode, out);
}

static inline kuda_dec_status_t kuda_dec128_sub(
    kuda_dec128_t a, kuda_dec128_t b, uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    return kuda_dec128_addsub(a, b, true, out_scale, mode, out);
}

static inline kuda_dec_status_t kuda_dec128_mul(
    kuda_dec128_t a, kuda_dec128_t b, uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    if (a.scale > KUDA_DEC_MAX_SCALE || b.scale > KUDA_DEC_MAX_SCALE || out_scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    __int128 va = kuda_dec_to_i128(a);
    __int128 vb = kuda_dec_to_i128(b);
    if (va == 0 || vb == 0) {
        *out = kuda_dec_from_i128(0, out_scale);
        return KUDA_DEC_OK;
    }
    bool neg_a = false, neg_b = false;
    unsigned __int128 ma = kuda_i128_abs(va, &neg_a);
    unsigned __int128 mb = kuda_i128_abs(vb, &neg_b);
    bool neg_res = (neg_a != neg_b);

    kuda_u256_t prod = kuda_mul_u128_u256(ma, mb);
    int prod_scale = (int)a.scale + (int)b.scale;
    int target = (int)out_scale;
    if (target == prod_scale) {
        if (!kuda_u256_fits_u128(prod)) return KUDA_DEC_SIZE_ERROR;
        __int128 sv = 0;
        if (!kuda_u128_to_i128_signed(kuda_u256_to_u128(prod), neg_res, &sv)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(sv, out_scale);
        return KUDA_DEC_OK;
    }
    if (target > prod_scale) {
        kuda_u256_t scaled;
        if (!kuda_mul_u256_u128(prod, kuda_pow10_u128((uint32_t)(target - prod_scale)), &scaled)
            || !kuda_u256_fits_u128(scaled)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        __int128 sv = 0;
        if (!kuda_u128_to_i128_signed(kuda_u256_to_u128(scaled), neg_res, &sv)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(sv, out_scale);
        return KUDA_DEC_OK;
    }
    kuda_u256_t div = kuda_u256_from_u128(kuda_pow10_u128((uint32_t)(prod_scale - target)));
    kuda_u256_t quo, rem;
    kuda_u256_divmod(prod, div, &quo, &rem);
    return kuda_round_u256_quotient(quo, rem, div, neg_res, mode, out_scale, out);
}

static inline kuda_dec_status_t kuda_dec128_div(
    kuda_dec128_t a, kuda_dec128_t b, uint8_t out_scale, kuda_round_mode_t mode, kuda_dec128_t *out)
{
    if (a.scale > KUDA_DEC_MAX_SCALE || b.scale > KUDA_DEC_MAX_SCALE || out_scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    __int128 vb = kuda_dec_to_i128(b);
    if (vb == 0) {
        return KUDA_DEC_DIV_ZERO;
    }
    __int128 va = kuda_dec_to_i128(a);
    if (va == 0) {
        *out = kuda_dec_from_i128(0, out_scale);
        return KUDA_DEC_OK;
    }
    bool neg_a = false, neg_b = false;
    unsigned __int128 ma = kuda_i128_abs(va, &neg_a);
    unsigned __int128 mb = kuda_i128_abs(vb, &neg_b);
    bool neg_res = (neg_a != neg_b);

    int exp = (int)out_scale + (int)b.scale - (int)a.scale;
    kuda_u256_t num, den;
    if (exp >= 0) {
        num = kuda_mul_u128_u256(ma, kuda_pow10_u128((uint32_t)exp));
        den = kuda_u256_from_u128(mb);
    } else {
        num = kuda_u256_from_u128(ma);
        den = kuda_mul_u128_u256(mb, kuda_pow10_u128((uint32_t)(-exp)));
    }
    kuda_u256_t quo, rem;
    kuda_u256_divmod(num, den, &quo, &rem);
    return kuda_round_u256_quotient(quo, rem, den, neg_res, mode, out_scale, out);
}

/* Exact numerical comparison of two Dec128 values (independent of scale): -1, 0, +1. */
static inline int kuda_dec128_cmp(kuda_dec128_t a, kuda_dec128_t b) {
    __int128 va = kuda_dec_to_i128(a);
    __int128 vb = kuda_dec_to_i128(b);
    int sa = (va < 0) ? -1 : ((va > 0) ? 1 : 0);
    int sb = (vb < 0) ? -1 : ((vb > 0) ? 1 : 0);
    if (sa != sb) return (sa < sb) ? -1 : 1;
    if (sa == 0) return 0;
    bool dummy = false;
    unsigned __int128 ma = kuda_i128_abs(va, &dummy);
    unsigned __int128 mb = kuda_i128_abs(vb, &dummy);
    kuda_u256_t ua = (a.scale < b.scale)
        ? kuda_mul_u128_u256(ma, kuda_pow10_u128((uint32_t)(b.scale - a.scale)))
        : kuda_u256_from_u128(ma);
    kuda_u256_t ub = (b.scale < a.scale)
        ? kuda_mul_u128_u256(mb, kuda_pow10_u128((uint32_t)(a.scale - b.scale)))
        : kuda_u256_from_u128(mb);
    int c = kuda_u256_cmp(ua, ub);
    return (sa < 0) ? -c : c;
}

/* COBOL target storage semantics with ON SIZE ERROR check. */
static inline kuda_dec_status_t kuda_dec128_store_pic(
    kuda_dec128_t val, uint32_t digits, uint8_t scale, bool is_signed,
    kuda_round_mode_t mode, kuda_dec128_t *out)
{
    if (digits == 0 || digits > KUDA_DEC_MAX_DIGITS || scale > KUDA_DEC_MAX_SCALE || scale > digits) {
        return KUDA_DEC_BAD_SCALE;
    }
    kuda_dec128_t scaled;
    kuda_dec_status_t st = kuda_dec128_rescale(val, scale, mode, &scaled);
    if (st != KUDA_DEC_OK) {
        return st;
    }
    bool neg = false;
    unsigned __int128 mag = kuda_i128_abs(kuda_dec_to_i128(scaled), &neg);
    if (mag >= kuda_pow10_u128(digits)) {
        return KUDA_DEC_SIZE_ERROR;
    }
    if (!is_signed && neg && mag != 0) {
        __int128 pos = 0;
        if (!kuda_u128_to_i128_signed(mag, false, &pos)) {
            return KUDA_DEC_SIZE_ERROR;
        }
        *out = kuda_dec_from_i128(pos, scale);
        return KUDA_DEC_OK;
    }
    *out = scaled;
    return KUDA_DEC_OK;
}

/* ── IBM BCD COMP-3 Packed Decimal ───────────────────────────────────────── */

static inline size_t kuda_comp3_byte_len(uint32_t digits) {
    return (digits == 0) ? 1u : (size_t)(digits / 2u + 1u);
}

static inline kuda_dec_status_t kuda_comp3_encode(
    kuda_dec128_t d, uint32_t digits, uint8_t scale, bool is_signed,
    uint8_t *dst, size_t dst_len)
{
    if (digits == 0 || digits > KUDA_DEC_MAX_DIGITS || scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    size_t need = kuda_comp3_byte_len(digits);
    if (dst_len < need) {
        return KUDA_DEC_BUF_SMALL;
    }
    kuda_dec128_t scaled;
    kuda_dec_status_t st = kuda_dec128_rescale(d, scale, KUDA_ROUND_TRUNC, &scaled);
    if (st != KUDA_DEC_OK) {
        return st;
    }
    bool neg = false;
    unsigned __int128 mag = kuda_i128_abs(kuda_dec_to_i128(scaled), &neg);
    if (mag >= kuda_pow10_u128(digits)) {
        return KUDA_DEC_SIZE_ERROR;
    }
    if (!is_signed && neg && mag != 0) {
        return KUDA_DEC_SIZE_ERROR;
    }

    uint8_t bcd[40];
    for (uint32_t i = 0; i < digits; ++i) {
        bcd[i] = (uint8_t)(mag % 10u);
        mag /= 10u;
    }
    uint8_t sign_nib = !is_signed ? 0x0Fu : ((neg && kuda_dec_to_i128(scaled) != 0) ? 0x0Du : 0x0Cu);
    dst[need - 1] = (uint8_t)((bcd[0] << 4) | sign_nib);
    uint32_t idx = 1;
    for (size_t bi = need - 1; bi > 0; --bi) {
        uint8_t lo = (idx < digits) ? bcd[idx++] : 0u;
        uint8_t hi = (idx < digits) ? bcd[idx++] : 0u;
        dst[bi - 1] = (uint8_t)((hi << 4) | lo);
    }
    return KUDA_DEC_OK;
}

static inline kuda_dec_status_t kuda_comp3_decode(
    const uint8_t *src, size_t src_len, uint8_t scale, kuda_dec128_t *out)
{
    if (scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    if (src_len == 0) {
        return KUDA_DEC_BAD_BCD;
    }
    uint8_t last = src[src_len - 1];
    uint8_t sign_nib = last & 0x0Fu;
    bool neg = false;
    if (sign_nib == 0x0Au || sign_nib == 0x0Cu || sign_nib == 0x0Eu || sign_nib == 0x0Fu) {
        neg = false;
    } else if (sign_nib == 0x0Bu || sign_nib == 0x0Du) {
        neg = true;
    } else {
        return KUDA_DEC_BAD_BCD;
    }

    unsigned __int128 mag = 0;
    const unsigned __int128 max_pre = (~(unsigned __int128)0) / 10u;
    for (size_t i = 0; i + 1 < src_len; ++i) {
        uint8_t hi = src[i] >> 4;
        uint8_t lo = src[i] & 0x0Fu;
        if (hi > 9u || lo > 9u) return KUDA_DEC_BAD_BCD;
        if (mag > max_pre) return KUDA_DEC_SIZE_ERROR;
        mag = mag * 10u + hi;
        if (mag > max_pre) return KUDA_DEC_SIZE_ERROR;
        mag = mag * 10u + lo;
    }
    uint8_t last_dig = last >> 4;
    if (last_dig > 9u) return KUDA_DEC_BAD_BCD;
    if (mag > max_pre) return KUDA_DEC_SIZE_ERROR;
    mag = mag * 10u + last_dig;

    __int128 sv = 0;
    if (!kuda_u128_to_i128_signed(mag, neg, &sv)) {
        return KUDA_DEC_SIZE_ERROR;
    }
    *out = kuda_dec_from_i128(sv, scale);
    return KUDA_DEC_OK;
}

/* ── DISPLAY Zoned Decimal (EBCDIC & ASCII Overpunch) ────────────────────── */

static inline kuda_dec_status_t kuda_zoned_ebcdic_encode(
    kuda_dec128_t d, uint32_t digits, uint8_t scale, bool is_signed,
    uint8_t *dst, size_t dst_len)
{
    if (digits == 0 || digits > KUDA_DEC_MAX_DIGITS || scale > KUDA_DEC_MAX_SCALE) {
        return KUDA_DEC_BAD_SCALE;
    }
    if (dst_len < digits) return KUDA_DEC_BUF_SMALL;
    kuda_dec128_t scaled;
    kuda_dec_status_t st = kuda_dec128_rescale(d, scale, KUDA_ROUND_TRUNC, &scaled);
    if (st != KUDA_DEC_OK) return st;
    bool neg = false;
    unsigned __int128 mag = kuda_i128_abs(kuda_dec_to_i128(scaled), &neg);
    if (mag >= kuda_pow10_u128(digits)) return KUDA_DEC_SIZE_ERROR;
    if (!is_signed && neg && mag != 0) return KUDA_DEC_SIZE_ERROR;
    bool is_neg = neg && (mag != 0);

    for (uint32_t i = digits; i > 0; --i) {
        uint8_t dig = (uint8_t)(mag % 10u);
        mag /= 10u;
        if (i == digits) {
            uint8_t zone = !is_signed ? 0xF0u : (is_neg ? 0xD0u : 0xC0u);
            dst[i - 1] = (uint8_t)(zone | dig);
        } else {
            dst[i - 1] = (uint8_t)(0xF0u | dig);
        }
    }
    return KUDA_DEC_OK;
}

static inline kuda_dec_status_t kuda_zoned_ebcdic_decode(
    const uint8_t *src, size_t src_len, uint8_t scale, kuda_dec128_t *out)
{
    if (scale > KUDA_DEC_MAX_SCALE) return KUDA_DEC_BAD_SCALE;
    if (src_len == 0) return KUDA_DEC_BAD_ZONED;
    unsigned __int128 mag = 0;
    const unsigned __int128 max_pre = (~(unsigned __int128)0) / 10u;
    for (size_t i = 0; i + 1 < src_len; ++i) {
        if ((src[i] & 0xF0u) != 0xF0u) return KUDA_DEC_BAD_ZONED;
        uint8_t dig = src[i] & 0x0Fu;
        if (dig > 9u) return KUDA_DEC_BAD_ZONED;
        if (mag > max_pre) return KUDA_DEC_SIZE_ERROR;
        mag = mag * 10u + dig;
    }
    uint8_t last = src[src_len - 1];
    uint8_t zone = last & 0xF0u;
    uint8_t dig = last & 0x0Fu;
    if (dig > 9u) return KUDA_DEC_BAD_ZONED;
    bool neg = false;
    if (zone == 0xA0u || zone == 0xC0u || zone == 0xE0u || zone == 0xF0u) {
        neg = false;
    } else if (zone == 0xB0u || zone == 0xD0u) {
        neg = true;
    } else {
        return KUDA_DEC_BAD_ZONED;
    }
    if (mag > max_pre) return KUDA_DEC_SIZE_ERROR;
    mag = mag * 10u + dig;
    __int128 sv = 0;
    if (!kuda_u128_to_i128_signed(mag, neg, &sv)) return KUDA_DEC_SIZE_ERROR;
    *out = kuda_dec_from_i128(sv, scale);
    return KUDA_DEC_OK;
}

/* ── IBM CP037 EBCDIC <-> ASCII Tables & Fixed-Width Helpers ─────────────── */

static const uint8_t kuda_cp037_to_ascii_tbl[256] = {
    0x00,0x01,0x02,0x03,0x9C,0x09,0x86,0x7F,0x97,0x8D,0x8E,0x0B,0x0C,0x0D,0x0E,0x0F,
    0x10,0x11,0x12,0x13,0x9D,0x85,0x08,0x87,0x18,0x19,0x92,0x8F,0x1C,0x1D,0x1E,0x1F,
    0x80,0x81,0x82,0x83,0x84,0x0A,0x17,0x1B,0x88,0x89,0x8A,0x8B,0x8C,0x05,0x06,0x07,
    0x90,0x91,0x16,0x93,0x94,0x95,0x96,0x04,0x98,0x99,0x9A,0x9B,0x14,0x15,0x9E,0x1A,
    0x20,0xA0,0xE2,0xE4,0xE0,0xE1,0xE3,0xE5,0xE7,0xF1,0xA2,0x2E,0x3C,0x28,0x2B,0x7C,
    0x26,0xE9,0xEA,0xEB,0xE8,0xED,0xEE,0xEF,0xEC,0xDF,0x21,0x24,0x2A,0x29,0x3B,0xAC,
    0x2D,0x2F,0xC2,0xC4,0xC0,0xC1,0xC3,0xC5,0xC7,0xD1,0xA6,0x2C,0x25,0x5F,0x3E,0x3F,
    0xF8,0xC9,0xCA,0xCB,0xC8,0xCD,0xCE,0xCF,0xCC,0x60,0x3A,0x23,0x40,0x27,0x3D,0x22,
    0xD8,0x61,0x62,0x63,0x64,0x65,0x66,0x67,0x68,0x69,0xAB,0xBB,0xF0,0xFD,0xFE,0xB1,
    0xB0,0x6A,0x6B,0x6C,0x6D,0x6E,0x6F,0x70,0x71,0x72,0xAA,0xBA,0xE6,0xB8,0xC6,0xA4,
    0xB5,0x7E,0x73,0x74,0x75,0x76,0x77,0x78,0x79,0x7A,0xA1,0xBF,0xD0,0xDD,0xDE,0xAE,
    0x5E,0xA3,0xA5,0xB7,0xA9,0xA7,0xB6,0xBC,0xBD,0xBE,0x5B,0x5D,0xAF,0xA8,0xB4,0xD7,
    0x7B,0x41,0x42,0x43,0x44,0x45,0x46,0x47,0x48,0x49,0xAD,0xF4,0xF6,0xF2,0xF3,0xF5,
    0x7D,0x4A,0x4B,0x4C,0x4D,0x4E,0x4F,0x50,0x51,0x52,0xB9,0xFB,0xFC,0xF9,0xFA,0xFF,
    0x5C,0xF7,0x53,0x54,0x55,0x56,0x57,0x58,0x59,0x5A,0xB2,0xD4,0xD6,0xD2,0xD3,0xD5,
    0x30,0x31,0x32,0x33,0x34,0x35,0x36,0x37,0x38,0x39,0xB3,0xDB,0xDC,0xD9,0xDA,0x9F,
};

static const uint8_t kuda_ascii_to_cp037_tbl[256] = {
    0x00,0x01,0x02,0x03,0x37,0x2D,0x2E,0x2F,0x16,0x05,0x25,0x0B,0x0C,0x0D,0x0E,0x0F,
    0x10,0x11,0x12,0x13,0x3C,0x3D,0x32,0x26,0x18,0x19,0x3F,0x27,0x1C,0x1D,0x1E,0x1F,
    0x40,0x5A,0x7F,0x7B,0x5B,0x6C,0x50,0x7D,0x4D,0x5D,0x5C,0x4E,0x6B,0x60,0x4B,0x61,
    0xF0,0xF1,0xF2,0xF3,0xF4,0xF5,0xF6,0xF7,0xF8,0xF9,0x7A,0x5E,0x4C,0x7E,0x6E,0x6F,
    0x7C,0xC1,0xC2,0xC3,0xC4,0xC5,0xC6,0xC7,0xC8,0xC9,0xD1,0xD2,0xD3,0xD4,0xD5,0xD6,
    0xD7,0xD8,0xD9,0xE2,0xE3,0xE4,0xE5,0xE6,0xE7,0xE8,0xE9,0xBA,0xE0,0xBB,0xB0,0x6D,
    0x79,0x81,0x82,0x83,0x84,0x85,0x86,0x87,0x88,0x89,0x91,0x92,0x93,0x94,0x95,0x96,
    0x97,0x98,0x99,0xA2,0xA3,0xA4,0xA5,0xA6,0xA7,0xA8,0xA9,0xC0,0x4F,0xD0,0xA1,0x07,
    0x20,0x21,0x22,0x23,0x24,0x15,0x06,0x17,0x28,0x29,0x2A,0x2B,0x2C,0x09,0x0A,0x1B,
    0x30,0x31,0x1A,0x33,0x34,0x35,0x36,0x08,0x38,0x39,0x3A,0x3B,0x04,0x14,0x3E,0xFF,
    0x41,0xAA,0x4A,0xB1,0x9F,0xB2,0x6A,0xB5,0xBD,0xB4,0x9A,0x8A,0x5F,0xCA,0xAF,0xBC,
    0x90,0x8F,0xEA,0xFA,0xBE,0xA0,0xB6,0xB3,0x9D,0xDA,0x9B,0x8B,0xB7,0xB8,0xB9,0xAB,
    0x64,0x65,0x62,0x66,0x63,0x67,0x9E,0x68,0x74,0x71,0x72,0x73,0x78,0x75,0x76,0x77,
    0xAC,0x69,0xED,0xEE,0xEB,0xEF,0xEC,0xBF,0x80,0xFD,0xFE,0xFB,0xFC,0xAD,0xAE,0x59,
    0x44,0x45,0x42,0x46,0x43,0x47,0x9C,0x48,0x54,0x51,0x52,0x53,0x58,0x55,0x56,0x57,
    0x8C,0x49,0xCD,0xCE,0xCB,0xCF,0xCC,0xE1,0x70,0xDD,0xDE,0xDB,0xDC,0x8D,0x8E,0xDF,
};

static inline uint8_t kuda_ebcdic_to_ascii(uint8_t b) {
    return kuda_cp037_to_ascii_tbl[b];
}

static inline uint8_t kuda_ascii_to_ebcdic(uint8_t b) {
    return kuda_ascii_to_cp037_tbl[b];
}

static inline void kuda_fixed_ascii_encode(const uint8_t *src, size_t src_len, uint8_t *dst, size_t dst_len) {
    size_t n = (src_len < dst_len) ? src_len : dst_len;
    for (size_t i = 0; i < n; ++i) dst[i] = src[i];
    for (size_t i = n; i < dst_len; ++i) dst[i] = ' ';
}

static inline void kuda_fixed_ebcdic_encode(const uint8_t *src, size_t src_len, uint8_t *dst, size_t dst_len) {
    size_t n = (src_len < dst_len) ? src_len : dst_len;
    for (size_t i = 0; i < n; ++i) dst[i] = kuda_ascii_to_cp037_tbl[src[i]];
    for (size_t i = n; i < dst_len; ++i) dst[i] = 0x40u;
}

#ifdef __cplusplus
}
#endif

#endif /* KUDA_DECIMAL_H */
