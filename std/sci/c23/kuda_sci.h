/*
 * kuda_sci.h — Kuda (δ&) Zero-GC Scientific & ML Standard Library (C23 Freestanding).
 *
 * Single-source C23 header targeting BOTH:
 *   1. Native x86-64 AVX2/FMA via `ftlc -std=gnu23 -O3 -march=native --facts`
 *      (verified `allocates: null`, `syscall: null`, non-aliasing `restrict` loops)
 *   2. Freestanding `wasm32 + simd128` via `zig cc --target=wasm32-freestanding -nostdlib -msimd128 -O3`
 *      (zero libc, zero WASI, zero host imports)
 *   3. `CGO_ENABLED=0` Go Plan 9 `.s` microkernel extraction (`std/sci/kernels_amd64.s`)
 *
 * Components:
 *   - Deterministic aligned Arena (`kuda_arena_t`) & Strided ViewND (`kuda_view_nd_t`)
 *     supporting Row-Major (C/ML) & Column-Major (Fortran/BLAS) with 0-based & 1-based IndexBase
 *   - Cache-Blocked SGEMM / DGEMM with Fortran `restrict` non-aliasing & AVX2+FMA / simd128 kernels
 *   - Quantized Q8_0 Block-32 MatVec / GEMV (4-row register-tiled LLM inference kernel)
 *   - In-Place Zero-Alloc Radix-2 Iterative Complex64 / Complex128 FFT
 *   - Cholesky LL^T Positive-Definite Factorization & Solver (DPOTRF / DPOTRS, Row & Col Major)
 *   - Splittable Deterministic PRNG: Philox4x32-10 (counter-based, 8-wide AVX2) & PCG64 (128-bit)
 *   - Forward-Mode Dual<f64> & Zero-GC Arena Reverse-Mode Autodiff (Tape + 2-Layer MLP)
 */

#ifndef KUDA_SCI_H
#define KUDA_SCI_H

#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>

#if defined(__AVX2__) && defined(__FMA__)
#define KUDA_HAS_AVX2_FMA 1
#include <immintrin.h>
#else
#define KUDA_HAS_AVX2_FMA 0
#endif

#if defined(__wasm_simd128__)
#define KUDA_HAS_WASM_SIMD 1
#include <wasm_simd128.h>
#else
#define KUDA_HAS_WASM_SIMD 0
#endif

typedef float  kuda_f32x4 __attribute__((vector_size(16), aligned(4)));
typedef double kuda_f64x2 __attribute__((vector_size(16), aligned(8)));

#ifdef __cplusplus
extern "C" {
#endif

/* =========================================================================
 * 0. Freestanding IEEE-754 Math Helpers (Zero libm / Zero libc calls)
 * ========================================================================= */

static inline double kuda_fabs(double x) {
    union { double d; uint64_t u; } v = { .d = x };
    v.u &= 0x7fffffffffffffffULL;
    return v.d;
}

static inline float kuda_fabsf(float x) {
    union { float f; uint32_t u; } v = { .f = x };
    v.u &= 0x7fffffffu;
    return v.f;
}

static inline double kuda_sqrt(double x) {
    return __builtin_sqrt(x);
}

static inline float kuda_sqrtf(float x) {
    return __builtin_sqrtf(x);
}

/* Machine-precision double sin/cos via Cody-Waite reduction to [-pi/4, pi/4]. */
static inline void kuda_sincos(double x, double * restrict out_s, double * restrict out_c) {
    const double INV_HALF_PI = 0.63661977236758134308;
    const double HALF_PI_HI  = 1.57079632673412561417;
    const double HALF_PI_LO  = 6.07710050650619224932e-11;

    double kf = (x >= 0.0) ? (double)(int64_t)(x * INV_HALF_PI + 0.5)
                           : (double)(int64_t)(x * INV_HALF_PI - 0.5);
    int64_t q = (int64_t)kf;
    double r  = (x - kf * HALF_PI_HI) - kf * HALF_PI_LO;
    double r2 = r * r;

    /* Minimax/Taylor on [-pi/4, pi/4]: |err| < 2e-16 */
    double s = r * (1.0 + r2 * (-1.66666666666666657e-1
             + r2 * ( 8.33333333333333322e-3
             + r2 * (-1.98412698412698413e-4
             + r2 * ( 2.75573192239858925e-6
             + r2 * (-2.50521083854417202e-8
             + r2 * ( 1.60590438368216133e-10
             - r2 *   7.64716373181981641e-13)))))));

    double c = 1.0 + r2 * (-0.5
             + r2 * ( 4.16666666666666644e-2
             + r2 * (-1.38888888888888894e-3
             + r2 * ( 2.48015873015873016e-5
             + r2 * (-2.75573192239858925e-7
             + r2 * ( 2.08767569878681002e-9
             + r2 * (-1.14707455977297245e-11
             + r2 *   4.77947733238738525e-14)))))));

    switch ((uint64_t)q & 3ULL) {
        case 0: *out_s =  s; *out_c =  c; break;
        case 1: *out_s =  c; *out_c = -s; break;
        case 2: *out_s = -s; *out_c = -c; break;
        default:*out_s = -c; *out_c =  s; break;
    }
}

static inline double kuda_sin(double x) {
    double s, c;
    kuda_sincos(x, &s, &c);
    return s;
}

static inline double kuda_cos(double x) {
    double s, c;
    kuda_sincos(x, &s, &c);
    return c;
}

/* Machine-precision double exp(x): x = k*ln(2) + r, |r| <= ln(2)/2. */
static inline double kuda_exp(double x) {
    if (x > 709.78) return 1.7976931348623157e+308;
    if (x < -708.39) return 0.0;
    const double INV_LN2 = 1.44269504088896340736;
    const double LN2_HI  = 0.69314718036912381649;
    const double LN2_LO  = 1.90821492927058770002e-10;
    int64_t k = (x >= 0.0) ? (int64_t)(x * INV_LN2 + 0.5)
                           : (int64_t)(x * INV_LN2 - 0.5);
    double r = (x - (double)k * LN2_HI) - (double)k * LN2_LO;
    double p = 1.0 + r * (1.0 + r * (0.5
             + r * (1.66666666666666657e-1
             + r * (4.16666666666666644e-2
             + r * (8.33333333333333322e-3
             + r * (1.38888888888888894e-3
             + r * (1.98412698412698413e-4
             + r * (2.48015873015873016e-5
             + r * (2.75573192239858925e-6
             + r * (2.75573192239858925e-7
             + r *  2.50521083854417202e-8))))))))));
    union { double d; uint64_t u; } scale;
    scale.u = (uint64_t)(k + 1023) << 52;
    return p * scale.d;
}

/* Machine-precision double log(x) for x > 0. */
static inline double kuda_log(double x) {
    if (x <= 0.0) return -1e300;
    union { double d; uint64_t u; } v = { .d = x };
    int64_t e = (int64_t)((v.u >> 52) & 0x7ffULL) - 1023;
    v.u = (v.u & 0x000fffffffffffffULL) | (1023ULL << 52);
    double m = v.d;
    if (m > 1.4142135623730950488) {
        m *= 0.5;
        e += 1;
    }
    double t  = (m - 1.0) / (m + 1.0);
    double t2 = t * t;
    double poly = 1.0 + t2 * (1.0 / 3.0
                + t2 * (1.0 / 5.0
                + t2 * (1.0 / 7.0
                + t2 * (1.0 / 9.0
                + t2 * (1.0 / 11.0
                + t2 * (1.0 / 13.0
                + t2 * (1.0 / 15.0
                + t2 * (1.0 / 17.0))))))));
    return 2.0 * t * poly + (double)e * 0.69314718055994530942;
}

static inline double kuda_tanh(double x) {
    if (x > 20.0)  return  1.0;
    if (x < -20.0) return -1.0;
    if (x >= 0.0) {
        double e = kuda_exp(-2.0 * x);
        return (1.0 - e) / (1.0 + e);
    } else {
        double e = kuda_exp(2.0 * x);
        return (e - 1.0) / (e + 1.0);
    }
}

static inline double kuda_sigmoid(double x) {
    if (x >= 0.0) {
        double e = kuda_exp(-x);
        return 1.0 / (1.0 + e);
    } else {
        double e = kuda_exp(x);
        return e / (1.0 + e);
    }
}

/* =========================================================================
 * 1. Deterministic Aligned Scratch Arena & Strided ViewND (Zero Heap Churn)
 * ========================================================================= */

typedef struct {
    uint8_t *base;
    size_t   cap;
    size_t   used;
} kuda_arena_t;

static inline void kuda_arena_init(kuda_arena_t *a, void *buf, size_t cap) {
    a->base = (uint8_t *)buf;
    a->cap  = cap;
    a->used = 0;
}

static inline void kuda_arena_reset(kuda_arena_t *a) {
    a->used = 0;
}

static inline size_t kuda_arena_mark(const kuda_arena_t *a) {
    return a->used;
}

static inline void kuda_arena_restore(kuda_arena_t *a, size_t mark) {
    if (mark <= a->cap) a->used = mark;
}

static inline void *kuda_arena_alloc(kuda_arena_t *a, size_t bytes, size_t align) {
    if (align == 0) align = 8;
    uintptr_t cur = (uintptr_t)(a->base + a->used);
    uintptr_t aligned = (cur + (align - 1u)) & ~(uintptr_t)(align - 1u);
    size_t pad = (size_t)(aligned - cur);
    if (a->used + pad + bytes > a->cap) return NULL;
    a->used += pad + bytes;
    return (void *)aligned;
}

#define KUDA_MAX_RANK 8

typedef enum {
    KUDA_LAYOUT_ROW_MAJOR = 0, /* C / ML */
    KUDA_LAYOUT_COL_MAJOR = 1  /* Fortran / BLAS */
} kuda_layout_t;

typedef enum {
    KUDA_BASE_0 = 0, /* 0-based (C / ML / Go) */
    KUDA_BASE_1 = 1  /* 1-based (Fortran / Julia) */
} kuda_index_base_t;

typedef struct {
    int32_t           rank;
    int32_t           layout;
    int32_t           base;
    int32_t           _pad;
    int64_t           offset;
    int64_t           shape[KUDA_MAX_RANK];
    int64_t           strides[KUDA_MAX_RANK];
} kuda_view_nd_t;

static inline int kuda_view_init(kuda_view_nd_t *v, kuda_layout_t layout,
                                 kuda_index_base_t base, int32_t rank,
                                 const int64_t *shape) {
    if (rank < 0 || rank > KUDA_MAX_RANK) return -1;
    v->rank   = rank;
    v->layout = (int32_t)layout;
    v->base   = (int32_t)base;
    v->_pad   = 0;
    v->offset = 0;
    for (int32_t i = 0; i < KUDA_MAX_RANK; i++) {
        v->shape[i]   = 0;
        v->strides[i] = 0;
    }
    for (int32_t i = 0; i < rank; i++) {
        if (shape[i] < 0) return -2;
        v->shape[i] = shape[i];
    }
    if (rank == 0) return 0;
    int64_t stride = 1;
    if (layout == KUDA_LAYOUT_ROW_MAJOR) {
        for (int32_t i = rank - 1; i >= 0; i--) {
            v->strides[i] = stride;
            stride *= (v->shape[i] > 0 ? v->shape[i] : 1);
        }
    } else {
        for (int32_t i = 0; i < rank; i++) {
            v->strides[i] = stride;
            stride *= (v->shape[i] > 0 ? v->shape[i] : 1);
        }
    }
    return 0;
}

static inline int64_t kuda_view_numel(const kuda_view_nd_t *v) {
    if (v->rank == 0) return 1;
    int64_t n = 1;
    for (int32_t i = 0; i < v->rank; i++) n *= v->shape[i];
    return n;
}

static inline int64_t kuda_view_flat_index(const kuda_view_nd_t *v, const int64_t *coords) {
    int64_t off = v->offset;
    for (int32_t i = 0; i < v->rank; i++) {
        int64_t c = coords[i] - (int64_t)v->base;
        off += c * v->strides[i];
    }
    return off;
}

static inline int kuda_view_transpose2d(const kuda_view_nd_t *in, kuda_view_nd_t *out) {
    if (in->rank != 2) return -1;
    *out = *in;
    int64_t s0 = out->shape[0];   out->shape[0]   = out->shape[1];   out->shape[1]   = s0;
    int64_t st0 = out->strides[0]; out->strides[0] = out->strides[1]; out->strides[1] = st0;
    out->layout = (in->layout == KUDA_LAYOUT_ROW_MAJOR) ? KUDA_LAYOUT_COL_MAJOR : KUDA_LAYOUT_ROW_MAJOR;
    return 0;
}

static inline int kuda_view_slice(const kuda_view_nd_t *in, int32_t axis,
                                  int64_t start, int64_t stop, int64_t step,
                                  kuda_view_nd_t *out) {
    if (axis < 0 || axis >= in->rank || step <= 0) return -1;
    int64_t s = start - (int64_t)in->base;
    int64_t e = stop  - (int64_t)in->base;
    if (s < 0 || e < s || e > in->shape[axis]) return -2;
    *out = *in;
    out->offset += s * in->strides[axis];
    out->shape[axis]   = (e - s + step - 1) / step;
    out->strides[axis] = in->strides[axis] * step;
    return 0;
}

static inline bool kuda_view_is_contiguous(const kuda_view_nd_t *v, kuda_layout_t *out_layout) {
    if (v->rank <= 1) {
        if (v->rank == 0 || v->shape[0] <= 1 || v->strides[0] == 1) {
            if (out_layout) *out_layout = (kuda_layout_t)v->layout;
            return true;
        }
        return false;
    }
    /* Check Row-Major contiguity */
    bool rm = true;
    int64_t expect = 1;
    for (int32_t i = v->rank - 1; i >= 0; i--) {
        if (v->shape[i] > 1 && v->strides[i] != expect) { rm = false; break; }
        expect *= v->shape[i];
    }
    if (rm) {
        if (out_layout) *out_layout = KUDA_LAYOUT_ROW_MAJOR;
        return true;
    }
    /* Check Col-Major contiguity */
    bool cm = true;
    expect = 1;
    for (int32_t i = 0; i < v->rank; i++) {
        if (v->shape[i] > 1 && v->strides[i] != expect) { cm = false; break; }
        expect *= v->shape[i];
    }
    if (cm) {
        if (out_layout) *out_layout = KUDA_LAYOUT_COL_MAJOR;
        return true;
    }
    return false;
}

static inline int kuda_view_reshape(const kuda_view_nd_t *in, int32_t new_rank,
                                    const int64_t *new_shape, kuda_view_nd_t *out) {
    if (new_rank < 0 || new_rank > KUDA_MAX_RANK) return -1;
    kuda_layout_t cl = KUDA_LAYOUT_ROW_MAJOR;
    if (!kuda_view_is_contiguous(in, &cl)) return -2;
    int64_t want = kuda_view_numel(in);
    int64_t prod = 1;
    for (int32_t i = 0; i < new_rank; i++) {
        if (new_shape[i] < 0) return -3;
        prod *= new_shape[i];
    }
    if (prod != want) return -4;
    if (kuda_view_init(out, cl, (kuda_index_base_t)in->base, new_rank, new_shape) != 0) return -5;
    out->offset = in->offset;
    return 0;
}

static inline int kuda_view_broadcast(const kuda_view_nd_t *in, int32_t target_rank,
                                      const int64_t *target_shape, kuda_view_nd_t *out) {
    if (target_rank < in->rank || target_rank > KUDA_MAX_RANK) return -1;
    *out = *in;
    out->rank = target_rank;
    for (int32_t i = 0; i < KUDA_MAX_RANK; i++) {
        out->shape[i] = 0;
        out->strides[i] = 0;
    }
    int32_t pad = target_rank - in->rank;
    for (int32_t i = 0; i < target_rank; i++) {
        int64_t td = target_shape[i];
        if (td < 0) return -2;
        out->shape[i] = td;
        if (i < pad) {
            out->strides[i] = 0;
        } else {
            int64_t sd = in->shape[i - pad];
            if (sd == td) {
                out->strides[i] = in->strides[i - pad];
            } else if (sd == 1) {
                out->strides[i] = 0;
            } else {
                return -3;
            }
        }
    }
    return 0;
}

/* =========================================================================
 * 2. Fortran-Style `restrict` Non-Aliasing Vector Primitives
 *    (Explicitly auto-vectorized by `ftlc -O3 --facts`)
 * ========================================================================= */

static inline void kuda_axpy_f32_restrict(size_t n, float alpha,
                                          const float * restrict x,
                                          float * restrict y) {
    for (size_t i = 0; i < n; i++) {
        y[i] += alpha * x[i];
    }
}

static inline void kuda_axpy_f64_restrict(size_t n, double alpha,
                                          const double * restrict x,
                                          double * restrict y) {
    for (size_t i = 0; i < n; i++) {
        y[i] += alpha * x[i];
    }
}

static inline void kuda_scale_f32_restrict(size_t n, float alpha, float * restrict x) {
    for (size_t i = 0; i < n; i++) {
        x[i] *= alpha;
    }
}

static inline void kuda_relu_f32_restrict(size_t n, const float * restrict x, float * restrict y) {
    for (size_t i = 0; i < n; i++) {
        float v = x[i];
        y[i] = v > 0.0f ? v : 0.0f;
    }
}

static inline double kuda_dot_f64_simd(size_t n, const double * restrict a, const double * restrict b) {
#if KUDA_HAS_AVX2_FMA
    __m256d s0 = _mm256_setzero_pd();
    __m256d s1 = _mm256_setzero_pd();
    __m256d s2 = _mm256_setzero_pd();
    __m256d s3 = _mm256_setzero_pd();
    size_t i = 0;
    for (; i + 16 <= n; i += 16) {
        s0 = _mm256_fmadd_pd(_mm256_loadu_pd(a + i +  0), _mm256_loadu_pd(b + i +  0), s0);
        s1 = _mm256_fmadd_pd(_mm256_loadu_pd(a + i +  4), _mm256_loadu_pd(b + i +  4), s1);
        s2 = _mm256_fmadd_pd(_mm256_loadu_pd(a + i +  8), _mm256_loadu_pd(b + i +  8), s2);
        s3 = _mm256_fmadd_pd(_mm256_loadu_pd(a + i + 12), _mm256_loadu_pd(b + i + 12), s3);
    }
    s0 = _mm256_add_pd(_mm256_add_pd(s0, s1), _mm256_add_pd(s2, s3));
    for (; i + 4 <= n; i += 4) {
        s0 = _mm256_fmadd_pd(_mm256_loadu_pd(a + i), _mm256_loadu_pd(b + i), s0);
    }
    __m128d lo = _mm256_castpd256_pd128(s0);
    __m128d hi = _mm256_extractf128_pd(s0, 1);
    __m128d sum2 = _mm_add_pd(lo, hi);
    double sum = _mm_cvtsd_f64(sum2) + _mm_cvtsd_f64(_mm_unpackhi_pd(sum2, sum2));
    for (; i < n; i++) sum += a[i] * b[i];
    return sum;
#elif KUDA_HAS_WASM_SIMD
    v128_t s0 = wasm_f64x2_splat(0.0);
    v128_t s1 = wasm_f64x2_splat(0.0);
    size_t i = 0;
    for (; i + 4 <= n; i += 4) {
        s0 = wasm_f64x2_add(s0, wasm_f64x2_mul(wasm_v128_load(a + i + 0), wasm_v128_load(b + i + 0)));
        s1 = wasm_f64x2_add(s1, wasm_f64x2_mul(wasm_v128_load(a + i + 2), wasm_v128_load(b + i + 2)));
    }
    s0 = wasm_f64x2_add(s0, s1);
    double sum = wasm_f64x2_extract_lane(s0, 0) + wasm_f64x2_extract_lane(s0, 1);
    for (; i < n; i++) sum += a[i] * b[i];
    return sum;
#else
    double sum = 0.0;
    for (size_t i = 0; i < n; i++) sum += a[i] * b[i];
    return sum;
#endif
}

/* =========================================================================
 * 3. Cache-Blocked SGEMM (f32) & DGEMM (f64) with Packed Microkernels
 *    (Fortran `restrict` non-aliasing, AVX2+FMA / wasm32+simd128)
 * ========================================================================= */

#define KUDA_SGEMM_MR 6
#define KUDA_SGEMM_NR 16
#define KUDA_SGEMM_KC 256
#define KUDA_SGEMM_MC 96
#define KUDA_SGEMM_NC 256

/* Packed 6x16 f32 microkernel: A packed as [K][6], B packed as [K][16], C is [6][ldc]. */
static inline void kuda_sgemm_uk_6x16(size_t K,
                                      const float * restrict Ap,
                                      const float * restrict Bp,
                                      float * restrict C, size_t ldc) {
#if KUDA_HAS_AVX2_FMA
    __m256 c00 = _mm256_loadu_ps(C + 0 * ldc + 0), c01 = _mm256_loadu_ps(C + 0 * ldc + 8);
    __m256 c10 = _mm256_loadu_ps(C + 1 * ldc + 0), c11 = _mm256_loadu_ps(C + 1 * ldc + 8);
    __m256 c20 = _mm256_loadu_ps(C + 2 * ldc + 0), c21 = _mm256_loadu_ps(C + 2 * ldc + 8);
    __m256 c30 = _mm256_loadu_ps(C + 3 * ldc + 0), c31 = _mm256_loadu_ps(C + 3 * ldc + 8);
    __m256 c40 = _mm256_loadu_ps(C + 4 * ldc + 0), c41 = _mm256_loadu_ps(C + 4 * ldc + 8);
    __m256 c50 = _mm256_loadu_ps(C + 5 * ldc + 0), c51 = _mm256_loadu_ps(C + 5 * ldc + 8);

    const float *a = Ap;
    const float *b = Bp;
    for (size_t k = 0; k < K; k++, a += 6, b += 16) {
        __m256 b0 = _mm256_loadu_ps(b + 0);
        __m256 b1 = _mm256_loadu_ps(b + 8);
        __m256 av;
        av = _mm256_broadcast_ss(a + 0); c00 = _mm256_fmadd_ps(av, b0, c00); c01 = _mm256_fmadd_ps(av, b1, c01);
        av = _mm256_broadcast_ss(a + 1); c10 = _mm256_fmadd_ps(av, b0, c10); c11 = _mm256_fmadd_ps(av, b1, c11);
        av = _mm256_broadcast_ss(a + 2); c20 = _mm256_fmadd_ps(av, b0, c20); c21 = _mm256_fmadd_ps(av, b1, c21);
        av = _mm256_broadcast_ss(a + 3); c30 = _mm256_fmadd_ps(av, b0, c30); c31 = _mm256_fmadd_ps(av, b1, c31);
        av = _mm256_broadcast_ss(a + 4); c40 = _mm256_fmadd_ps(av, b0, c40); c41 = _mm256_fmadd_ps(av, b1, c41);
        av = _mm256_broadcast_ss(a + 5); c50 = _mm256_fmadd_ps(av, b0, c50); c51 = _mm256_fmadd_ps(av, b1, c51);
    }

    _mm256_storeu_ps(C + 0 * ldc + 0, c00); _mm256_storeu_ps(C + 0 * ldc + 8, c01);
    _mm256_storeu_ps(C + 1 * ldc + 0, c10); _mm256_storeu_ps(C + 1 * ldc + 8, c11);
    _mm256_storeu_ps(C + 2 * ldc + 0, c20); _mm256_storeu_ps(C + 2 * ldc + 8, c21);
    _mm256_storeu_ps(C + 3 * ldc + 0, c30); _mm256_storeu_ps(C + 3 * ldc + 8, c31);
    _mm256_storeu_ps(C + 4 * ldc + 0, c40); _mm256_storeu_ps(C + 4 * ldc + 8, c41);
    _mm256_storeu_ps(C + 5 * ldc + 0, c50); _mm256_storeu_ps(C + 5 * ldc + 8, c51);
#elif KUDA_HAS_WASM_SIMD
    for (size_t i = 0; i < 6; i++) {
        v128_t c0 = wasm_v128_load(C + i * ldc +  0);
        v128_t c1 = wasm_v128_load(C + i * ldc +  4);
        v128_t c2 = wasm_v128_load(C + i * ldc +  8);
        v128_t c3 = wasm_v128_load(C + i * ldc + 12);
        for (size_t k = 0; k < K; k++) {
            v128_t av = wasm_f32x4_splat(Ap[k * 6 + i]);
            const float *b = Bp + k * 16;
            c0 = wasm_f32x4_add(c0, wasm_f32x4_mul(av, wasm_v128_load(b +  0)));
            c1 = wasm_f32x4_add(c1, wasm_f32x4_mul(av, wasm_v128_load(b +  4)));
            c2 = wasm_f32x4_add(c2, wasm_f32x4_mul(av, wasm_v128_load(b +  8)));
            c3 = wasm_f32x4_add(c3, wasm_f32x4_mul(av, wasm_v128_load(b + 12)));
        }
        wasm_v128_store(C + i * ldc +  0, c0);
        wasm_v128_store(C + i * ldc +  4, c1);
        wasm_v128_store(C + i * ldc +  8, c2);
        wasm_v128_store(C + i * ldc + 12, c3);
    }
#else
    for (size_t k = 0; k < K; k++) {
        const float *a = Ap + k * 6;
        const float *b = Bp + k * 16;
        for (size_t i = 0; i < 6; i++) {
            float av = a[i];
            float *ci = C + i * ldc;
            for (size_t j = 0; j < 16; j++) ci[j] += av * b[j];
        }
    }
#endif
}

/* Row-major cache-blocked SGEMM: C = alpha * A * B + beta * C (zero heap alloc via arena). */
static inline int kuda_sgemm_rm(size_t M, size_t N, size_t K,
                                float alpha, const float * restrict A, size_t lda,
                                const float * restrict B, size_t ldb,
                                float beta, float * restrict C, size_t ldc,
                                kuda_arena_t *arena) {
    /* Scale C by beta */
    if (beta == 0.0f) {
        for (size_t i = 0; i < M; i++) {
            float * restrict ci = C + i * ldc;
            for (size_t j = 0; j < N; j++) ci[j] = 0.0f;
        }
    } else if (beta != 1.0f) {
        for (size_t i = 0; i < M; i++) {
            kuda_scale_f32_restrict(N, beta, C + i * ldc);
        }
    }
    if (alpha == 0.0f || M == 0 || N == 0 || K == 0) return 0;

    size_t mark = kuda_arena_mark(arena);
    float *packA = (float *)kuda_arena_alloc(arena, KUDA_SGEMM_MC * KUDA_SGEMM_KC * sizeof(float), 64);
    float *packB = (float *)kuda_arena_alloc(arena, KUDA_SGEMM_KC * KUDA_SGEMM_NC * sizeof(float), 64);
    if (!packA || !packB) {
        kuda_arena_restore(arena, mark);
        return -1;
    }

    float c_edge[KUDA_SGEMM_MR * KUDA_SGEMM_NR];

    for (size_t jc = 0; jc < N; jc += KUDA_SGEMM_NC) {
        size_t nc = (jc + KUDA_SGEMM_NC <= N) ? KUDA_SGEMM_NC : (N - jc);
        for (size_t pc = 0; pc < K; pc += KUDA_SGEMM_KC) {
            size_t kc = (pc + KUDA_SGEMM_KC <= K) ? KUDA_SGEMM_KC : (K - pc);

            /* Pack B[pc:pc+kc, jc:jc+nc] into NR=16 strips */
            for (size_t jr = 0; jr < nc; jr += KUDA_SGEMM_NR) {
                size_t nr = (jr + KUDA_SGEMM_NR <= nc) ? KUDA_SGEMM_NR : (nc - jr);
                float *dst = packB + jr * kc;
                if (nr == KUDA_SGEMM_NR) {
                    for (size_t p = 0; p < kc; p++) {
                        const float *src = B + (pc + p) * ldb + (jc + jr);
                        float *d = dst + p * KUDA_SGEMM_NR;
                        for (size_t j = 0; j < KUDA_SGEMM_NR; j++) d[j] = src[j];
                    }
                } else {
                    for (size_t p = 0; p < kc; p++) {
                        const float *src = B + (pc + p) * ldb + (jc + jr);
                        float *d = dst + p * KUDA_SGEMM_NR;
                        for (size_t j = 0; j < nr; j++) d[j] = src[j];
                        for (size_t j = nr; j < KUDA_SGEMM_NR; j++) d[j] = 0.0f;
                    }
                }
            }

            for (size_t ic = 0; ic < M; ic += KUDA_SGEMM_MC) {
                size_t mc = (ic + KUDA_SGEMM_MC <= M) ? KUDA_SGEMM_MC : (M - ic);

                /* Pack A[ic:ic+mc, pc:pc+kc] into MR=6 strips, folding alpha */
                for (size_t ir = 0; ir < mc; ir += KUDA_SGEMM_MR) {
                    size_t mr = (ir + KUDA_SGEMM_MR <= mc) ? KUDA_SGEMM_MR : (mc - ir);
                    float *dst = packA + ir * kc;
                    for (size_t p = 0; p < kc; p++) {
                        float *d = dst + p * KUDA_SGEMM_MR;
                        for (size_t i = 0; i < mr; i++) {
                            d[i] = alpha * A[(ic + ir + i) * lda + (pc + p)];
                        }
                        for (size_t i = mr; i < KUDA_SGEMM_MR; i++) d[i] = 0.0f;
                    }
                }

                /* Macro-kernel */
                for (size_t jr = 0; jr < nc; jr += KUDA_SGEMM_NR) {
                    size_t nr = (jr + KUDA_SGEMM_NR <= nc) ? KUDA_SGEMM_NR : (nc - jr);
                    const float *bp = packB + jr * kc;
                    for (size_t ir = 0; ir < mc; ir += KUDA_SGEMM_MR) {
                        size_t mr = (ir + KUDA_SGEMM_MR <= mc) ? KUDA_SGEMM_MR : (mc - ir);
                        const float *ap = packA + ir * kc;
                        float *cp = C + (ic + ir) * ldc + (jc + jr);
                        if (mr == KUDA_SGEMM_MR && nr == KUDA_SGEMM_NR) {
                            kuda_sgemm_uk_6x16(kc, ap, bp, cp, ldc);
                        } else {
                            for (size_t i = 0; i < KUDA_SGEMM_MR * KUDA_SGEMM_NR; i++) c_edge[i] = 0.0f;
                            kuda_sgemm_uk_6x16(kc, ap, bp, c_edge, KUDA_SGEMM_NR);
                            for (size_t i = 0; i < mr; i++) {
                                for (size_t j = 0; j < nr; j++) {
                                    cp[i * ldc + j] += c_edge[i * KUDA_SGEMM_NR + j];
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    kuda_arena_restore(arena, mark);
    return 0;
}

#define KUDA_DGEMM_MR 4
#define KUDA_DGEMM_NR 8
#define KUDA_DGEMM_KC 128
#define KUDA_DGEMM_MC 64
#define KUDA_DGEMM_NC 128

/* Packed 4x8 f64 microkernel: A packed [K][4], B packed [K][8], C is [4][ldc]. */
static inline void kuda_dgemm_uk_4x8(size_t K,
                                     const double * restrict Ap,
                                     const double * restrict Bp,
                                     double * restrict C, size_t ldc) {
#if KUDA_HAS_AVX2_FMA
    __m256d c00 = _mm256_loadu_pd(C + 0 * ldc + 0), c01 = _mm256_loadu_pd(C + 0 * ldc + 4);
    __m256d c10 = _mm256_loadu_pd(C + 1 * ldc + 0), c11 = _mm256_loadu_pd(C + 1 * ldc + 4);
    __m256d c20 = _mm256_loadu_pd(C + 2 * ldc + 0), c21 = _mm256_loadu_pd(C + 2 * ldc + 4);
    __m256d c30 = _mm256_loadu_pd(C + 3 * ldc + 0), c31 = _mm256_loadu_pd(C + 3 * ldc + 4);

    const double *a = Ap;
    const double *b = Bp;
    for (size_t k = 0; k < K; k++, a += 4, b += 8) {
        __m256d b0 = _mm256_loadu_pd(b + 0);
        __m256d b1 = _mm256_loadu_pd(b + 4);
        __m256d av;
        av = _mm256_broadcast_sd(a + 0); c00 = _mm256_fmadd_pd(av, b0, c00); c01 = _mm256_fmadd_pd(av, b1, c01);
        av = _mm256_broadcast_sd(a + 1); c10 = _mm256_fmadd_pd(av, b0, c10); c11 = _mm256_fmadd_pd(av, b1, c11);
        av = _mm256_broadcast_sd(a + 2); c20 = _mm256_fmadd_pd(av, b0, c20); c21 = _mm256_fmadd_pd(av, b1, c21);
        av = _mm256_broadcast_sd(a + 3); c30 = _mm256_fmadd_pd(av, b0, c30); c31 = _mm256_fmadd_pd(av, b1, c31);
    }

    _mm256_storeu_pd(C + 0 * ldc + 0, c00); _mm256_storeu_pd(C + 0 * ldc + 4, c01);
    _mm256_storeu_pd(C + 1 * ldc + 0, c10); _mm256_storeu_pd(C + 1 * ldc + 4, c11);
    _mm256_storeu_pd(C + 2 * ldc + 0, c20); _mm256_storeu_pd(C + 2 * ldc + 4, c21);
    _mm256_storeu_pd(C + 3 * ldc + 0, c30); _mm256_storeu_pd(C + 3 * ldc + 4, c31);
#elif KUDA_HAS_WASM_SIMD
    for (size_t i = 0; i < 4; i++) {
        v128_t c0 = wasm_v128_load(C + i * ldc + 0);
        v128_t c1 = wasm_v128_load(C + i * ldc + 2);
        v128_t c2 = wasm_v128_load(C + i * ldc + 4);
        v128_t c3 = wasm_v128_load(C + i * ldc + 6);
        for (size_t k = 0; k < K; k++) {
            v128_t av = wasm_f64x2_splat(Ap[k * 4 + i]);
            const double *b = Bp + k * 8;
            c0 = wasm_f64x2_add(c0, wasm_f64x2_mul(av, wasm_v128_load(b + 0)));
            c1 = wasm_f64x2_add(c1, wasm_f64x2_mul(av, wasm_v128_load(b + 2)));
            c2 = wasm_f64x2_add(c2, wasm_f64x2_mul(av, wasm_v128_load(b + 4)));
            c3 = wasm_f64x2_add(c3, wasm_f64x2_mul(av, wasm_v128_load(b + 6)));
        }
        wasm_v128_store(C + i * ldc + 0, c0);
        wasm_v128_store(C + i * ldc + 2, c1);
        wasm_v128_store(C + i * ldc + 4, c2);
        wasm_v128_store(C + i * ldc + 6, c3);
    }
#else
    for (size_t k = 0; k < K; k++) {
        const double *a = Ap + k * 4;
        const double *b = Bp + k * 8;
        for (size_t i = 0; i < 4; i++) {
            double av = a[i];
            double *ci = C + i * ldc;
            for (size_t j = 0; j < 8; j++) ci[j] += av * b[j];
        }
    }
#endif
}

static inline int kuda_dgemm_rm(size_t M, size_t N, size_t K,
                                double alpha, const double * restrict A, size_t lda,
                                const double * restrict B, size_t ldb,
                                double beta, double * restrict C, size_t ldc,
                                kuda_arena_t *arena) {
    if (beta == 0.0) {
        for (size_t i = 0; i < M; i++) {
            double * restrict ci = C + i * ldc;
            for (size_t j = 0; j < N; j++) ci[j] = 0.0;
        }
    } else if (beta != 1.0) {
        for (size_t i = 0; i < M; i++) {
            double * restrict ci = C + i * ldc;
            for (size_t j = 0; j < N; j++) ci[j] *= beta;
        }
    }
    if (alpha == 0.0 || M == 0 || N == 0 || K == 0) return 0;

    size_t mark = kuda_arena_mark(arena);
    double *packA = (double *)kuda_arena_alloc(arena, KUDA_DGEMM_MC * KUDA_DGEMM_KC * sizeof(double), 64);
    double *packB = (double *)kuda_arena_alloc(arena, KUDA_DGEMM_KC * KUDA_DGEMM_NC * sizeof(double), 64);
    if (!packA || !packB) {
        kuda_arena_restore(arena, mark);
        return -1;
    }

    double c_edge[KUDA_DGEMM_MR * KUDA_DGEMM_NR];

    for (size_t jc = 0; jc < N; jc += KUDA_DGEMM_NC) {
        size_t nc = (jc + KUDA_DGEMM_NC <= N) ? KUDA_DGEMM_NC : (N - jc);
        for (size_t pc = 0; pc < K; pc += KUDA_DGEMM_KC) {
            size_t kc = (pc + KUDA_DGEMM_KC <= K) ? KUDA_DGEMM_KC : (K - pc);

            for (size_t jr = 0; jr < nc; jr += KUDA_DGEMM_NR) {
                size_t nr = (jr + KUDA_DGEMM_NR <= nc) ? KUDA_DGEMM_NR : (nc - jr);
                double *dst = packB + jr * kc;
                for (size_t p = 0; p < kc; p++) {
                    const double *src = B + (pc + p) * ldb + (jc + jr);
                    double *d = dst + p * KUDA_DGEMM_NR;
                    for (size_t j = 0; j < nr; j++) d[j] = src[j];
                    for (size_t j = nr; j < KUDA_DGEMM_NR; j++) d[j] = 0.0;
                }
            }

            for (size_t ic = 0; ic < M; ic += KUDA_DGEMM_MC) {
                size_t mc = (ic + KUDA_DGEMM_MC <= M) ? KUDA_DGEMM_MC : (M - ic);
                for (size_t ir = 0; ir < mc; ir += KUDA_DGEMM_MR) {
                    size_t mr = (ir + KUDA_DGEMM_MR <= mc) ? KUDA_DGEMM_MR : (mc - ir);
                    double *dst = packA + ir * kc;
                    for (size_t p = 0; p < kc; p++) {
                        double *d = dst + p * KUDA_DGEMM_MR;
                        for (size_t i = 0; i < mr; i++) d[i] = alpha * A[(ic + ir + i) * lda + (pc + p)];
                        for (size_t i = mr; i < KUDA_DGEMM_MR; i++) d[i] = 0.0;
                    }
                }

                for (size_t jr = 0; jr < nc; jr += KUDA_DGEMM_NR) {
                    size_t nr = (jr + KUDA_DGEMM_NR <= nc) ? KUDA_DGEMM_NR : (nc - jr);
                    const double *bp = packB + jr * kc;
                    for (size_t ir = 0; ir < mc; ir += KUDA_DGEMM_MR) {
                        size_t mr = (ir + KUDA_DGEMM_MR <= mc) ? KUDA_DGEMM_MR : (mc - ir);
                        const double *ap = packA + ir * kc;
                        double *cp = C + (ic + ir) * ldc + (jc + jr);
                        if (mr == KUDA_DGEMM_MR && nr == KUDA_DGEMM_NR) {
                            kuda_dgemm_uk_4x8(kc, ap, bp, cp, ldc);
                        } else {
                            for (size_t i = 0; i < KUDA_DGEMM_MR * KUDA_DGEMM_NR; i++) c_edge[i] = 0.0;
                            kuda_dgemm_uk_4x8(kc, ap, bp, c_edge, KUDA_DGEMM_NR);
                            for (size_t i = 0; i < mr; i++) {
                                for (size_t j = 0; j < nr; j++) {
                                    cp[i * ldc + j] += c_edge[i * KUDA_DGEMM_NR + j];
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    kuda_arena_restore(arena, mark);
    return 0;
}

/* =========================================================================
 * 4. Quantized Q8_0 Block-32 LLM Inference MatVec / GEMV
 *    Layout (SoA): qs[rows * cols] (int8), scales[rows * (cols/32)] (f32)
 *    4-row register-tiled kernel reuses x[b*32..b*32+31] across 4 weight rows!
 * ========================================================================= */

#define KUDA_Q8_BLOCK_SIZE 32

static inline void kuda_q8_0_quantize(const float * restrict src,
                                      int8_t * restrict qs,
                                      float * restrict scales,
                                      size_t n) {
    size_t nb = n / KUDA_Q8_BLOCK_SIZE;
    for (size_t b = 0; b < nb; b++) {
        const float *s = src + b * KUDA_Q8_BLOCK_SIZE;
        int8_t *q = qs + b * KUDA_Q8_BLOCK_SIZE;
        float amax = 0.0f;
        for (size_t j = 0; j < KUDA_Q8_BLOCK_SIZE; j++) {
            float a = kuda_fabsf(s[j]);
            if (a > amax) amax = a;
        }
        float scale = amax * (1.0f / 127.0f);
        float inv   = (scale > 0.0f) ? (127.0f / amax) : 0.0f;
        scales[b] = scale;
        for (size_t j = 0; j < KUDA_Q8_BLOCK_SIZE; j++) {
            float v = s[j] * inv;
            int32_t qi = (v >= 0.0f) ? (int32_t)(v + 0.5f) : (int32_t)(v - 0.5f);
            if (qi > 127) qi = 127;
            if (qi < -127) qi = -127;
            q[j] = (int8_t)qi;
        }
    }
}

static inline void kuda_q8_0_gemv_4rows(float * restrict y4,
                                        const int8_t * restrict qs4,
                                        const float * restrict sc4,
                                        const float * restrict x,
                                        size_t nblocks) {
    size_t row_q_stride = nblocks * KUDA_Q8_BLOCK_SIZE;
    const int8_t *q0 = qs4 + 0 * row_q_stride;
    const int8_t *q1 = qs4 + 1 * row_q_stride;
    const int8_t *q2 = qs4 + 2 * row_q_stride;
    const int8_t *q3 = qs4 + 3 * row_q_stride;
    const float *s0 = sc4 + 0 * nblocks;
    const float *s1 = sc4 + 1 * nblocks;
    const float *s2 = sc4 + 2 * nblocks;
    const float *s3 = sc4 + 3 * nblocks;

#if KUDA_HAS_AVX2_FMA
    __m256 a0 = _mm256_setzero_ps();
    __m256 a1 = _mm256_setzero_ps();
    __m256 a2 = _mm256_setzero_ps();
    __m256 a3 = _mm256_setzero_ps();

    for (size_t b = 0; b < nblocks; b++) {
        size_t off = b * 32;
        __m256 x0 = _mm256_loadu_ps(x + off +  0);
        __m256 x1 = _mm256_loadu_ps(x + off +  8);
        __m256 x2 = _mm256_loadu_ps(x + off + 16);
        __m256 x3 = _mm256_loadu_ps(x + off + 24);

        /* Row 0 */
        {
            const int8_t *q = q0 + off;
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a0 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s0 + b), a0);
        }
        /* Row 1 */
        {
            const int8_t *q = q1 + off;
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a1 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s1 + b), a1);
        }
        /* Row 2 */
        {
            const int8_t *q = q2 + off;
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a2 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s2 + b), a2);
        }
        /* Row 3 */
        {
            const int8_t *q = q3 + off;
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a3 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s3 + b), a3);
        }
    }

    /* Horizontal reduction of 4 ymm accumulators into y4[0..3] */
    __m128 r0 = _mm_add_ps(_mm256_castps256_ps128(a0), _mm256_extractf128_ps(a0, 1));
    __m128 r1 = _mm_add_ps(_mm256_castps256_ps128(a1), _mm256_extractf128_ps(a1, 1));
    __m128 r2 = _mm_add_ps(_mm256_castps256_ps128(a2), _mm256_extractf128_ps(a2, 1));
    __m128 r3 = _mm_add_ps(_mm256_castps256_ps128(a3), _mm256_extractf128_ps(a3, 1));
    __m128 h01 = _mm_hadd_ps(r0, r1);
    __m128 h23 = _mm_hadd_ps(r2, r3);
    __m128 out = _mm_hadd_ps(h01, h23);
    _mm_storeu_ps(y4, out);
#elif KUDA_HAS_WASM_SIMD
    v128_t a0 = wasm_f32x4_splat(0.0f), a1 = wasm_f32x4_splat(0.0f);
    v128_t a2 = wasm_f32x4_splat(0.0f), a3 = wasm_f32x4_splat(0.0f);
    for (size_t b = 0; b < nblocks; b++) {
        size_t off = b * 32;
        v128_t p0 = wasm_f32x4_splat(0.0f), p1 = wasm_f32x4_splat(0.0f);
        v128_t p2 = wasm_f32x4_splat(0.0f), p3 = wasm_f32x4_splat(0.0f);
        for (size_t j = 0; j < 32; j += 4) {
            v128_t xv = wasm_v128_load(x + off + j);
            v128_t v0 = wasm_f32x4_convert_i32x4(wasm_i32x4_extend_low_i16x8(wasm_i16x8_extend_low_i8x16(wasm_v128_load32_zero(q0 + off + j))));
            v128_t v1 = wasm_f32x4_convert_i32x4(wasm_i32x4_extend_low_i16x8(wasm_i16x8_extend_low_i8x16(wasm_v128_load32_zero(q1 + off + j))));
            v128_t v2 = wasm_f32x4_convert_i32x4(wasm_i32x4_extend_low_i16x8(wasm_i16x8_extend_low_i8x16(wasm_v128_load32_zero(q2 + off + j))));
            v128_t v3 = wasm_f32x4_convert_i32x4(wasm_i32x4_extend_low_i16x8(wasm_i16x8_extend_low_i8x16(wasm_v128_load32_zero(q3 + off + j))));
            p0 = wasm_f32x4_add(p0, wasm_f32x4_mul(v0, xv));
            p1 = wasm_f32x4_add(p1, wasm_f32x4_mul(v1, xv));
            p2 = wasm_f32x4_add(p2, wasm_f32x4_mul(v2, xv));
            p3 = wasm_f32x4_add(p3, wasm_f32x4_mul(v3, xv));
        }
        a0 = wasm_f32x4_add(a0, wasm_f32x4_mul(p0, wasm_f32x4_splat(s0[b])));
        a1 = wasm_f32x4_add(a1, wasm_f32x4_mul(p1, wasm_f32x4_splat(s1[b])));
        a2 = wasm_f32x4_add(a2, wasm_f32x4_mul(p2, wasm_f32x4_splat(s2[b])));
        a3 = wasm_f32x4_add(a3, wasm_f32x4_mul(p3, wasm_f32x4_splat(s3[b])));
    }
    y4[0] = wasm_f32x4_extract_lane(a0, 0) + wasm_f32x4_extract_lane(a0, 1) + wasm_f32x4_extract_lane(a0, 2) + wasm_f32x4_extract_lane(a0, 3);
    y4[1] = wasm_f32x4_extract_lane(a1, 0) + wasm_f32x4_extract_lane(a1, 1) + wasm_f32x4_extract_lane(a1, 2) + wasm_f32x4_extract_lane(a1, 3);
    y4[2] = wasm_f32x4_extract_lane(a2, 0) + wasm_f32x4_extract_lane(a2, 1) + wasm_f32x4_extract_lane(a2, 2) + wasm_f32x4_extract_lane(a2, 3);
    y4[3] = wasm_f32x4_extract_lane(a3, 0) + wasm_f32x4_extract_lane(a3, 1) + wasm_f32x4_extract_lane(a3, 2) + wasm_f32x4_extract_lane(a3, 3);
#else
    float acc0 = 0.0f, acc1 = 0.0f, acc2 = 0.0f, acc3 = 0.0f;
    for (size_t b = 0; b < nblocks; b++) {
        size_t off = b * 32;
        float p0 = 0.0f, p1 = 0.0f, p2 = 0.0f, p3 = 0.0f;
        for (size_t j = 0; j < 32; j++) {
            float xv = x[off + j];
            p0 += (float)q0[off + j] * xv;
            p1 += (float)q1[off + j] * xv;
            p2 += (float)q2[off + j] * xv;
            p3 += (float)q3[off + j] * xv;
        }
        acc0 += p0 * s0[b];
        acc1 += p1 * s1[b];
        acc2 += p2 * s2[b];
        acc3 += p3 * s3[b];
    }
    y4[0] = acc0; y4[1] = acc1; y4[2] = acc2; y4[3] = acc3;
#endif
}

static inline void kuda_q8_0_gemv(float * restrict y,
                                  const int8_t * restrict qs,
                                  const float * restrict scales,
                                  const float * restrict x,
                                  size_t rows, size_t cols) {
    size_t nblocks = cols / KUDA_Q8_BLOCK_SIZE;
    size_t r = 0;
    for (; r + 4 <= rows; r += 4) {
        kuda_q8_0_gemv_4rows(y + r, qs + r * cols, scales + r * nblocks, x, nblocks);
    }
    for (; r < rows; r++) {
        const int8_t *qr = qs + r * cols;
        const float *sr = scales + r * nblocks;
        float acc = 0.0f;
        for (size_t b = 0; b < nblocks; b++) {
            size_t off = b * 32;
            float p = 0.0f;
            for (size_t j = 0; j < 32; j++) p += (float)qr[off + j] * x[off + j];
            acc += p * sr[b];
        }
        y[r] = acc;
    }
}

/* =========================================================================
 * 5. In-Place Zero-Alloc Radix-2 Iterative Complex128 & Complex64 FFT
 * ========================================================================= */

static inline void kuda_fft_stage_f64(double * restrict re, double * restrict im,
                                      const double * restrict tw_re, const double * restrict tw_im,
                                      size_t n, size_t half) {
    size_t step = half << 1;
    size_t tw_stride = (n >> 1) / half;
#if KUDA_HAS_AVX2_FMA
    if (half >= 4 && tw_stride == 1) {
        /* Contiguous final stage (half == n/2): direct vector twiddle loads */
        for (size_t k = 0; k < half; k += 4) {
            __m256d ur = _mm256_loadu_pd(re + k);
            __m256d ui = _mm256_loadu_pd(im + k);
            __m256d vr = _mm256_loadu_pd(re + k + half);
            __m256d vi = _mm256_loadu_pd(im + k + half);
            __m256d wr = _mm256_loadu_pd(tw_re + k);
            __m256d wi = _mm256_loadu_pd(tw_im + k);
            __m256d tr = _mm256_fmsub_pd(vr, wr, _mm256_mul_pd(vi, wi));
            __m256d ti = _mm256_fmadd_pd(vr, wi, _mm256_mul_pd(vi, wr));
            _mm256_storeu_pd(re + k,        _mm256_add_pd(ur, tr));
            _mm256_storeu_pd(im + k,        _mm256_add_pd(ui, ti));
            _mm256_storeu_pd(re + k + half, _mm256_sub_pd(ur, tr));
            _mm256_storeu_pd(im + k + half, _mm256_sub_pd(ui, ti));
        }
        return;
    }
    if (half >= 4) {
        for (size_t j = 0; j < n; j += step) {
            double *r0 = re + j, *i0 = im + j;
            double *r1 = r0 + half, *i1 = i0 + half;
            for (size_t k = 0; k < half; k += 4) {
                size_t t0 = (k + 0) * tw_stride;
                size_t t1 = (k + 1) * tw_stride;
                size_t t2 = (k + 2) * tw_stride;
                size_t t3 = (k + 3) * tw_stride;
                __m256d wr = _mm256_set_pd(tw_re[t3], tw_re[t2], tw_re[t1], tw_re[t0]);
                __m256d wi = _mm256_set_pd(tw_im[t3], tw_im[t2], tw_im[t1], tw_im[t0]);
                __m256d ur = _mm256_loadu_pd(r0 + k);
                __m256d ui = _mm256_loadu_pd(i0 + k);
                __m256d vr = _mm256_loadu_pd(r1 + k);
                __m256d vi = _mm256_loadu_pd(i1 + k);
                __m256d tr = _mm256_fmsub_pd(vr, wr, _mm256_mul_pd(vi, wi));
                __m256d ti = _mm256_fmadd_pd(vr, wi, _mm256_mul_pd(vi, wr));
                _mm256_storeu_pd(r0 + k, _mm256_add_pd(ur, tr));
                _mm256_storeu_pd(i0 + k, _mm256_add_pd(ui, ti));
                _mm256_storeu_pd(r1 + k, _mm256_sub_pd(ur, tr));
                _mm256_storeu_pd(i1 + k, _mm256_sub_pd(ui, ti));
            }
        }
        return;
    }
#endif
    for (size_t j = 0; j < n; j += step) {
        for (size_t k = 0; k < half; k++) {
            size_t ti_idx = k * tw_stride;
            double wr = tw_re[ti_idx];
            double wi = tw_im[ti_idx];
            size_t a = j + k;
            size_t b = a + half;
            double vr = re[b], vi = im[b];
            double tr = vr * wr - vi * wi;
            double ti = vr * wi + vi * wr;
            double ur = re[a], ui = im[a];
            re[a] = ur + tr; im[a] = ui + ti;
            re[b] = ur - tr; im[b] = ui - ti;
        }
    }
}

static inline void kuda_fft_init_twiddles_f64(size_t n, double * restrict tw_re, double * restrict tw_im) {
    const double TWO_PI = 6.283185307179586476925286766559;
    size_t half = n >> 1;
    double step = -TWO_PI / (double)n;
    for (size_t k = 0; k < half; k++) {
        double s, c;
        kuda_sincos(step * (double)k, &s, &c);
        tw_re[k] = c;
        tw_im[k] = s;
    }
}

static inline void kuda_fft_c128_inplace(double * restrict re, double * restrict im,
                                         const double * restrict tw_re, const double * restrict tw_im,
                                         size_t n, bool inverse) {
    if (n <= 1) return;
    /* Bit-reversal permutation */
    for (size_t i = 1, j = 0; i < n; i++) {
        size_t bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) {
            double tr = re[i]; re[i] = re[j]; re[j] = tr;
            double ti = im[i]; im[i] = im[j]; im[j] = ti;
        }
    }
    if (inverse) {
        for (size_t i = 0; i < n; i++) im[i] = -im[i];
    }
    for (size_t half = 1; half < n; half <<= 1) {
        kuda_fft_stage_f64(re, im, tw_re, tw_im, n, half);
    }
    if (inverse) {
        double inv_n = 1.0 / (double)n;
        for (size_t i = 0; i < n; i++) {
            re[i] *= inv_n;
            im[i] *= -inv_n;
        }
    }
}

static inline void kuda_fft_c64_inplace(float * restrict re, float * restrict im,
                                        const float * restrict tw_re, const float * restrict tw_im,
                                        size_t n, bool inverse) {
    if (n <= 1) return;
    for (size_t i = 1, j = 0; i < n; i++) {
        size_t bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) {
            float tr = re[i]; re[i] = re[j]; re[j] = tr;
            float ti = im[i]; im[i] = im[j]; im[j] = ti;
        }
    }
    if (inverse) {
        for (size_t i = 0; i < n; i++) im[i] = -im[i];
    }
    for (size_t half = 1; half < n; half <<= 1) {
        size_t step = half << 1;
        size_t tw_stride = (n >> 1) / half;
        for (size_t j = 0; j < n; j += step) {
            for (size_t k = 0; k < half; k++) {
                size_t idx = k * tw_stride;
                float wr = tw_re[idx], wi = tw_im[idx];
                size_t a = j + k, b = a + half;
                float vr = re[b], vi = im[b];
                float tr = vr * wr - vi * wi;
                float ti = vr * wi + vi * wr;
                float ur = re[a], ui = im[a];
                re[a] = ur + tr; im[a] = ui + ti;
                re[b] = ur - tr; im[b] = ui - ti;
            }
        }
    }
    if (inverse) {
        float inv_n = 1.0f / (float)n;
        for (size_t i = 0; i < n; i++) {
            re[i] *= inv_n;
            im[i] *= -inv_n;
        }
    }
}

/* =========================================================================
 * 6. Cholesky LL^T Positive-Definite Solver (DPOTRF / DPOTRS)
 *    Row-Major lower-triangular L in-place, zero allocations.
 * ========================================================================= */

static inline int kuda_cholesky_dpotrf_rm(double * restrict A, size_t n) {
    for (size_t i = 0; i < n; i++) {
        double *row_i = A + i * n;
        for (size_t j = 0; j < i; j++) {
            const double *row_j = A + j * n;
            double sum = kuda_dot_f64_simd(j, row_i, row_j);
            row_i[j] = (row_i[j] - sum) / row_j[j];
        }
        double diag = row_i[i] - kuda_dot_f64_simd(i, row_i, row_i);
        if (!(diag > 0.0)) return -1;
        row_i[i] = kuda_sqrt(diag);
        for (size_t j = i + 1; j < n; j++) row_i[j] = 0.0;
    }
    return 0;
}

static inline void kuda_cholesky_dpotrs_rm(const double * restrict L, double * restrict b, size_t n) {
    /* Forward substitution: L * y = b */
    for (size_t i = 0; i < n; i++) {
        const double *row_i = L + i * n;
        double sum = kuda_dot_f64_simd(i, row_i, b);
        b[i] = (b[i] - sum) / row_i[i];
    }
    /* Backward substitution: L^T * x = y (column-oriented DAXPY using row L[i, 0..i-1]) */
    for (size_t i = n; i-- > 0;) {
        const double *row_i = L + i * n;
        double xi = b[i] / row_i[i];
        b[i] = xi;
        kuda_axpy_f64_restrict(i, -xi, row_i, b);
    }
}

/* =========================================================================
 * 7. Splittable Deterministic Scientific PRNG: Philox4x32-10 & PCG64
 * ========================================================================= */

typedef struct {
    uint32_t v[4];
} kuda_u32x4_t;

static inline kuda_u32x4_t kuda_philox4x32_10(uint32_t c0, uint32_t c1, uint32_t c2, uint32_t c3,
                                              uint32_t k0, uint32_t k1) {
    const uint32_t M0 = 0xD2511F53u;
    const uint32_t M1 = 0xCD9E8D57u;
    const uint32_t W0 = 0x9E3779B9u;
    const uint32_t W1 = 0xBB67AE85u;

    for (int r = 0; r < 10; r++) {
        uint64_t p0 = (uint64_t)M0 * (uint64_t)c0;
        uint64_t p1 = (uint64_t)M1 * (uint64_t)c2;
        uint32_t hi0 = (uint32_t)(p0 >> 32), lo0 = (uint32_t)p0;
        uint32_t hi1 = (uint32_t)(p1 >> 32), lo1 = (uint32_t)p1;
        uint32_t nc0 = hi1 ^ c1 ^ k0;
        uint32_t nc1 = lo1;
        uint32_t nc2 = hi0 ^ c3 ^ k1;
        uint32_t nc3 = lo0;
        c0 = nc0; c1 = nc1; c2 = nc2; c3 = nc3;
        k0 += W0;
        k1 += W1;
    }
    kuda_u32x4_t out = { .v = { c0, c1, c2, c3 } };
    return out;
}

static inline void kuda_philox4x32_fill_u32(uint32_t * restrict out, size_t nblocks,
                                            uint32_t c0_start, uint32_t c1, uint32_t c2, uint32_t c3,
                                            uint32_t k0, uint32_t k1) {
    size_t i = 0;
#if KUDA_HAS_AVX2_FMA
    if (nblocks >= 4 && c0_start <= 0xFFFFFFFFu - (uint32_t)nblocks) {
        __m256i m0     = _mm256_set1_epi64x(0x00000000D2511F53LL);
        __m256i m1     = _mm256_set1_epi64x(0x00000000CD9E8D57LL);
        __m256i w0     = _mm256_set1_epi64x(0x000000009E3779B9LL);
        __m256i w1     = _mm256_set1_epi64x(0x00000000BB67AE85LL);
        __m256i mask32 = _mm256_set1_epi64x(0x00000000FFFFFFFFLL);
        __m256i inc4   = _mm256_set1_epi64x(4LL);
        __m256i c0_vec = _mm256_set_epi64x((int64_t)(c0_start + 3u), (int64_t)(c0_start + 2u),
                                           (int64_t)(c0_start + 1u), (int64_t)(c0_start + 0u));
        __m256i c1_vec = _mm256_set1_epi64x((int64_t)c1);
        __m256i c2_vec = _mm256_set1_epi64x((int64_t)c2);
        __m256i c3_vec = _mm256_set1_epi64x((int64_t)c3);
        __m256i k0_vec = _mm256_set1_epi64x((int64_t)k0);
        __m256i k1_vec = _mm256_set1_epi64x((int64_t)k1);

        for (; i + 4 <= nblocks; i += 4) {
            __m256i v0 = c0_vec, v1 = c1_vec, v2 = c2_vec, v3 = c3_vec;
            __m256i rk0 = k0_vec, rk1 = k1_vec;
            for (int r = 0; r < 10; r++) {
                __m256i p0 = _mm256_mul_epu32(m0, v0);
                __m256i p1 = _mm256_mul_epu32(m1, v2);
                v0 = _mm256_xor_si256(_mm256_xor_si256(_mm256_srli_epi64(p1, 32), v1), rk0);
                v2 = _mm256_xor_si256(_mm256_xor_si256(_mm256_srli_epi64(p0, 32), v3), rk1);
                v1 = _mm256_and_si256(p1, mask32);
                v3 = _mm256_and_si256(p0, mask32);
                rk0 = _mm256_add_epi32(rk0, w0);
                rk1 = _mm256_add_epi32(rk1, w1);
            }
            __m256i v01 = _mm256_or_si256(v0, _mm256_slli_epi64(v1, 32));
            __m256i v23 = _mm256_or_si256(v2, _mm256_slli_epi64(v3, 32));
            __m256i lo = _mm256_unpacklo_epi64(v01, v23);
            __m256i hi = _mm256_unpackhi_epi64(v01, v23);
            _mm256_storeu_si256((__m256i *)(out + i * 4 + 0), _mm256_permute2x128_si256(lo, hi, 0x20));
            _mm256_storeu_si256((__m256i *)(out + i * 4 + 8), _mm256_permute2x128_si256(lo, hi, 0x31));
            c0_vec = _mm256_add_epi64(c0_vec, inc4);
        }
    }
#endif
    for (; i < nblocks; i++) {
        uint32_t ctr0 = c0_start + (uint32_t)i;
        uint32_t carry = (ctr0 < c0_start) ? 1u : 0u;
        kuda_u32x4_t r = kuda_philox4x32_10(ctr0, c1 + carry, c2, c3, k0, k1);
        out[i * 4 + 0] = r.v[0];
        out[i * 4 + 1] = r.v[1];
        out[i * 4 + 2] = r.v[2];
        out[i * 4 + 3] = r.v[3];
    }
}

typedef struct {
    uint64_t state_hi;
    uint64_t state_lo;
    uint64_t inc_hi;
    uint64_t inc_lo;
} kuda_pcg64_t;

static inline uint64_t kuda_pcg64_next(kuda_pcg64_t *rng) {
    /* PCG-XSL-RR-128/64 with standard 128-bit LCG multiplier */
    __uint128_t state = ((__uint128_t)rng->state_hi << 64) | (__uint128_t)rng->state_lo;
    __uint128_t inc   = ((__uint128_t)rng->inc_hi   << 64) | (__uint128_t)rng->inc_lo;
    const __uint128_t MULT = ((__uint128_t)0x2360ED051FC65DA4ULL << 64) | 0x4385DF649FCCF645ULL;
    state = state * MULT + inc;
    rng->state_hi = (uint64_t)(state >> 64);
    rng->state_lo = (uint64_t)state;
    uint64_t x = rng->state_hi ^ rng->state_lo;
    uint32_t rot = (uint32_t)(rng->state_hi >> 58);
    return (x >> rot) | (x << ((-rot) & 63u));
}

static inline void kuda_pcg64_seed(kuda_pcg64_t *rng,
                                   uint64_t seed_hi, uint64_t seed_lo,
                                   uint64_t seq_hi, uint64_t seq_lo) {
    __uint128_t inc = ((((__uint128_t)seq_hi << 64) | (__uint128_t)seq_lo) << 1) | 1u;
    rng->state_hi = 0;
    rng->state_lo = 0;
    rng->inc_hi   = (uint64_t)(inc >> 64);
    rng->inc_lo   = (uint64_t)inc;
    (void)kuda_pcg64_next(rng);
    __uint128_t st = (((__uint128_t)rng->state_hi << 64) | rng->state_lo)
                   + (((__uint128_t)seed_hi << 64) | seed_lo);
    rng->state_hi = (uint64_t)(st >> 64);
    rng->state_lo = (uint64_t)st;
    (void)kuda_pcg64_next(rng);
}

/* =========================================================================
 * 8. Forward-Mode Dual<f64> & Zero-GC Arena Reverse-Mode Autodiff (Tape + MLP)
 * ========================================================================= */

typedef struct {
    double val;
    double der;
} kuda_dual_t;

static inline kuda_dual_t kuda_dual_add(kuda_dual_t a, kuda_dual_t b) {
    return (kuda_dual_t){ a.val + b.val, a.der + b.der };
}
static inline kuda_dual_t kuda_dual_sub(kuda_dual_t a, kuda_dual_t b) {
    return (kuda_dual_t){ a.val - b.val, a.der - b.der };
}
static inline kuda_dual_t kuda_dual_mul(kuda_dual_t a, kuda_dual_t b) {
    return (kuda_dual_t){ a.val * b.val, a.der * b.val + a.val * b.der };
}
static inline kuda_dual_t kuda_dual_div(kuda_dual_t a, kuda_dual_t b) {
    double inv = 1.0 / b.val;
    return (kuda_dual_t){ a.val * inv, (a.der * b.val - a.val * b.der) * inv * inv };
}
static inline kuda_dual_t kuda_dual_tanh(kuda_dual_t a) {
    double t = kuda_tanh(a.val);
    return (kuda_dual_t){ t, a.der * (1.0 - t * t) };
}

/* Forward-mode Dual evaluation of N-D Rosenbrock value and exact gradient (0 alloc). */
static inline double kuda_dual_rosenbrock_grad(const double * restrict x,
                                               double * restrict grad,
                                               size_t n) {
    double fval = 0.0;
    for (size_t d = 0; d < n; d++) {
        kuda_dual_t sum = { 0.0, 0.0 };
        for (size_t i = 0; i + 1 < n; i++) {
            kuda_dual_t xi  = { x[i],     (i == d) ? 1.0 : 0.0 };
            kuda_dual_t xi1 = { x[i + 1], (i + 1 == d) ? 1.0 : 0.0 };
            kuda_dual_t t1  = kuda_dual_sub(xi1, kuda_dual_mul(xi, xi));
            kuda_dual_t t2  = kuda_dual_sub((kuda_dual_t){ 1.0, 0.0 }, xi);
            kuda_dual_t term1 = kuda_dual_mul((kuda_dual_t){ 100.0, 0.0 }, kuda_dual_mul(t1, t1));
            kuda_dual_t term2 = kuda_dual_mul(t2, t2);
            sum = kuda_dual_add(sum, kuda_dual_add(term1, term2));
        }
        if (d == 0) fval = sum.val;
        grad[d] = sum.der;
    }
    return fval;
}

typedef enum {
    KUDA_OP_VAR = 0,
    KUDA_OP_ADD,
    KUDA_OP_SUB,
    KUDA_OP_MUL,
    KUDA_OP_SQUARE,
    KUDA_OP_TANH,
    KUDA_OP_RELU,
    KUDA_OP_SCALE
} kuda_ad_op_t;

typedef struct {
    uint8_t *op;
    int32_t *lhs;
    int32_t *rhs;
    double  *val;
    double  *grad;
    double  *aux;
    int32_t  cap;
    int32_t  len;
} kuda_tape_t;

static inline int kuda_tape_init(kuda_tape_t *t, kuda_arena_t *arena, int32_t cap) {
    t->op   = (uint8_t *)kuda_arena_alloc(arena, (size_t)cap * sizeof(uint8_t), 64);
    t->lhs  = (int32_t *)kuda_arena_alloc(arena, (size_t)cap * sizeof(int32_t), 64);
    t->rhs  = (int32_t *)kuda_arena_alloc(arena, (size_t)cap * sizeof(int32_t), 64);
    t->val  = (double  *)kuda_arena_alloc(arena, (size_t)cap * sizeof(double),  64);
    t->grad = (double  *)kuda_arena_alloc(arena, (size_t)cap * sizeof(double),  64);
    t->aux  = (double  *)kuda_arena_alloc(arena, (size_t)cap * sizeof(double),  64);
    t->cap  = cap;
    t->len  = 0;
    return (t->op && t->lhs && t->rhs && t->val && t->grad && t->aux) ? 0 : -1;
}

static inline void kuda_tape_reset(kuda_tape_t *t) {
    t->len = 0;
}

static inline int32_t kuda_tape_push(kuda_tape_t *t, uint8_t op, int32_t l, int32_t r, double v, double aux) {
    int32_t id = t->len++;
    t->op[id]   = op;
    t->lhs[id]  = l;
    t->rhs[id]  = r;
    t->val[id]  = v;
    t->grad[id] = 0.0;
    t->aux[id]  = aux;
    return id;
}

static inline void kuda_tape_backward(kuda_tape_t *t, int32_t root) {
    for (int32_t i = 0; i < t->len; i++) t->grad[i] = 0.0;
    t->grad[root] = 1.0;
    for (int32_t i = root; i >= 0; i--) {
        double g = t->grad[i];
        if (g == 0.0) continue;
        int32_t l = t->lhs[i], r = t->rhs[i];
        switch (t->op[i]) {
            case KUDA_OP_ADD:    t->grad[l] += g; t->grad[r] += g; break;
            case KUDA_OP_SUB:    t->grad[l] += g; t->grad[r] -= g; break;
            case KUDA_OP_MUL:    t->grad[l] += g * t->val[r]; t->grad[r] += g * t->val[l]; break;
            case KUDA_OP_SQUARE: t->grad[l] += g * 2.0 * t->val[l]; break;
            case KUDA_OP_TANH:   { double tv = t->val[i]; t->grad[l] += g * (1.0 - tv * tv); } break;
            case KUDA_OP_RELU:   if (t->val[l] > 0.0) t->grad[l] += g; break;
            case KUDA_OP_SCALE:  t->grad[l] += g * t->aux[i]; break;
            default: break;
        }
    }
}

/*
 * Zero-GC Arena 2-Layer MLP Forward + Reverse-Mode Backward Pass (MSE Loss).
 * Layer 1: h = tanh(X * W1^T + b1)   where X:[B, Din], W1:[H, Din], b1:[H]
 * Layer 2: y = h * W2^T + b2         where W2:[Dout, H], b2:[Dout]
 * Loss:    L = (1 / (B * Dout)) * sum((y - target)^2)
 * Computes exact gradients dW1, db1, dW2, db2 inside fixed scratch arena (0 heap allocs).
 */
static inline double kuda_mlp2_fwd_bwd(
    size_t B, size_t Din, size_t H, size_t Dout,
    const double * restrict X, const double * restrict target,
    const double * restrict W1, const double * restrict b1,
    const double * restrict W2, const double * restrict b2,
    double * restrict dW1, double * restrict db1,
    double * restrict dW2, double * restrict db2,
    kuda_arena_t *arena)
{
    size_t mark = kuda_arena_mark(arena);
    double *h_act = (double *)kuda_arena_alloc(arena, B * H * sizeof(double), 64);
    double *y_out = (double *)kuda_arena_alloc(arena, B * Dout * sizeof(double), 64);
    double *dy    = (double *)kuda_arena_alloc(arena, B * Dout * sizeof(double), 64);
    double *dh    = (double *)kuda_arena_alloc(arena, H * sizeof(double), 64);
    if (!h_act || !y_out || !dy || !dh) {
        kuda_arena_restore(arena, mark);
        return -1.0;
    }

    for (size_t i = 0; i < H * Din; i++) dW1[i] = 0.0;
    for (size_t i = 0; i < H; i++)       db1[i] = 0.0;
    for (size_t i = 0; i < Dout * H; i++) dW2[i] = 0.0;
    for (size_t i = 0; i < Dout; i++)    db2[i] = 0.0;

    double loss = 0.0;
    double inv_bd = 1.0 / (double)(B * Dout);

    /* Forward pass */
    for (size_t s = 0; s < B; s++) {
        const double *xs = X + s * Din;
        double *hs = h_act + s * H;
        for (size_t j = 0; j < H; j++) {
            double z = b1[j] + kuda_dot_f64_simd(Din, W1 + j * Din, xs);
            hs[j] = kuda_tanh(z);
        }
        double *ys = y_out + s * Dout;
        const double *ts = target + s * Dout;
        double *dys = dy + s * Dout;
        for (size_t o = 0; o < Dout; o++) {
            double pred = b2[o] + kuda_dot_f64_simd(H, W2 + o * H, hs);
            ys[o] = pred;
            double diff = pred - ts[o];
            loss += diff * diff;
            dys[o] = 2.0 * diff * inv_bd;
        }
    }
    loss *= inv_bd;

    /* Reverse-mode backward pass */
    for (size_t s = 0; s < B; s++) {
        const double *xs  = X + s * Din;
        const double *hs  = h_act + s * H;
        const double *dys = dy + s * Dout;

        for (size_t j = 0; j < H; j++) dh[j] = 0.0;

        for (size_t o = 0; o < Dout; o++) {
            double g = dys[o];
            db2[o] += g;
            kuda_axpy_f64_restrict(H, g, hs, dW2 + o * H);
            kuda_axpy_f64_restrict(H, g, W2 + o * H, dh);
        }

        for (size_t j = 0; j < H; j++) {
            double hv = hs[j];
            double dz = dh[j] * (1.0 - hv * hv);
            db1[j] += dz;
            kuda_axpy_f64_restrict(Din, dz, xs, dW1 + j * Din);
        }
    }

    kuda_arena_restore(arena, mark);
    return loss;
}

#ifdef __cplusplus
}
#endif

#endif /* KUDA_SCI_H */
