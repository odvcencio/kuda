//go:build ignore

// gen_asm.go compiles Kuda std/sci leaf AVX2+FMA C23 microkernels through
// `ftlc -std=gnu23 -g -O3 -march=haswell --cache=off --facts`, statically verifies
// Go ABI0 safety invariants (zero allocs, zero syscalls, zero calls, zero frame/spills,
// zero forbidden register touches, zero .rodata/RIP-relative accesses, mandatory
// VZEROUPPER before RET whenever YMM registers are used), and emits
// `kernels_amd64.go` + `kernels_amd64.s`.
//
// Usage:
//   GOWORK=off go run gen_asm.go --ftlc /path/to/ftlc
package main

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type ftlcFactsFile struct {
	FTLCFacts int            `json:"ftlc_facts"`
	Opt       int            `json:"opt"`
	Functions []ftlcFuncFact `json:"functions"`
}

type ftlcFuncFact struct {
	Name       string `json:"name"`
	Runtime    bool   `json:"runtime"`
	CodeBytes  int    `json:"code_bytes"`
	FrameBytes int    `json:"frame_bytes"`
	SpillSlots int    `json:"spill_slots"`
	Calls      []any  `json:"calls"`
	Allocates  any    `json:"allocates"`
	Syscall    any    `json:"syscall"`
}

type kernelSpec struct {
	AsmStub      string
	CSymbol      string
	ArgSize      int
	FirstParam   string
	PassFramePtr bool
	DirectArgs   []string // Go FP param names when !PassFramePtr
	RetType      string   // "", "float64"
	RetOff       int
}

var kernels = []kernelSpec{
	{
		AsmStub:      "sgemmUK6x16Asm",
		CSymbol:      "kuda_asm_sgemm_uk_6x16",
		ArgSize:      40,
		FirstParam:   "k",
		PassFramePtr: true,
	},
	{
		AsmStub:      "dgemmUK4x8Asm",
		CSymbol:      "kuda_asm_dgemm_uk_4x8",
		ArgSize:      40,
		FirstParam:   "k",
		PassFramePtr: false,
		DirectArgs:   []string{"k+0(FP)", "ap+8(FP)", "bp+16(FP)", "c+24(FP)", "ldc+32(FP)"},
	},
	{
		AsmStub:      "q8Gemv4RowsAsm",
		CSymbol:      "kuda_asm_q8_0_gemv_4rows",
		ArgSize:      40,
		FirstParam:   "y4",
		PassFramePtr: true,
	},
	{
		AsmStub:      "dotF64Asm",
		CSymbol:      "kuda_asm_dot_f64",
		ArgSize:      32,
		FirstParam:   "a",
		PassFramePtr: false,
		DirectArgs:   []string{"a+0(FP)", "b+8(FP)", "n+16(FP)"},
		RetType:      "float64",
		RetOff:       24,
	},
	{
		AsmStub:      "axpyF64Asm",
		CSymbol:      "kuda_asm_axpy_f64",
		ArgSize:      32,
		FirstParam:   "x",
		PassFramePtr: true,
	},
	{
		AsmStub:      "fftBlockF64Asm",
		CSymbol:      "kuda_asm_fft_block_f64",
		ArgSize:      40,
		FirstParam:   "r0",
		PassFramePtr: false,
		DirectArgs:   []string{"r0+0(FP)", "i0+8(FP)", "twRe+16(FP)", "twIm+24(FP)", "half+32(FP)"},
	},
	{
		AsmStub:      "philoxFillU32Asm",
		CSymbol:      "kuda_asm_philox4x32_fill_u32",
		ArgSize:      48,
		FirstParam:   "out",
		PassFramePtr: true,
	},
}

const cSource = `// Leaf AVX2+FMA microkernels for Kuda std/sci CGO_ENABLED=0 Plan 9 .s bridge.
#include <stdint.h>
#include <stddef.h>
#include <immintrin.h>

typedef struct {
    size_t k;
    const float *ap;
    const float *bp;
    float *c;
    size_t ldc;
} SGEMM6x16Frame;
_Static_assert(sizeof(SGEMM6x16Frame) == 40, "SGEMM6x16Frame size");

typedef struct {
    float *y4;
    const int8_t *qs4;
    const float *sc4;
    const float *x;
    size_t nblocks;
} Q8Gemv4Frame;
_Static_assert(sizeof(Q8Gemv4Frame) == 40, "Q8Gemv4Frame size");

typedef struct {
    const double *x;
    double *y;
    size_t n;
    double alpha;
} AxpyF64Frame;
_Static_assert(sizeof(AxpyF64Frame) == 32, "AxpyF64Frame size");

typedef struct {
    uint32_t *out;
    const uint64_t *consts; /* [M0, M1, W0, W1, MASK32, INC4, 0, 1, 2, 3] */
    size_t nblocks;
    uint32_t c0;
    uint32_t c1;
    uint32_t c2;
    uint32_t c3;
    uint32_t k0;
    uint32_t k1;
} PhiloxFillFrame;
_Static_assert(sizeof(PhiloxFillFrame) == 48, "PhiloxFillFrame size");

__attribute__((noinline))
void kuda_asm_sgemm_uk_6x16(const SGEMM6x16Frame * restrict f) {
    float *cptr = f->c;
    size_t ldc = f->ldc;
    __m256 c00 = _mm256_loadu_ps(cptr + 0), c01 = _mm256_loadu_ps(cptr + 8); cptr += ldc;
    __m256 c10 = _mm256_loadu_ps(cptr + 0), c11 = _mm256_loadu_ps(cptr + 8); cptr += ldc;
    __m256 c20 = _mm256_loadu_ps(cptr + 0), c21 = _mm256_loadu_ps(cptr + 8); cptr += ldc;
    __m256 c30 = _mm256_loadu_ps(cptr + 0), c31 = _mm256_loadu_ps(cptr + 8); cptr += ldc;
    __m256 c40 = _mm256_loadu_ps(cptr + 0), c41 = _mm256_loadu_ps(cptr + 8); cptr += ldc;
    __m256 c50 = _mm256_loadu_ps(cptr + 0), c51 = _mm256_loadu_ps(cptr + 8);

    const float *a = f->ap;
    const float *b = f->bp;
    for (size_t k = f->k; k > 0; k--, a += 6, b += 16) {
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

    cptr = f->c;
    ldc = f->ldc;
    _mm256_storeu_ps(cptr + 0, c00); _mm256_storeu_ps(cptr + 8, c01); cptr += ldc;
    _mm256_storeu_ps(cptr + 0, c10); _mm256_storeu_ps(cptr + 8, c11); cptr += ldc;
    _mm256_storeu_ps(cptr + 0, c20); _mm256_storeu_ps(cptr + 8, c21); cptr += ldc;
    _mm256_storeu_ps(cptr + 0, c30); _mm256_storeu_ps(cptr + 8, c31); cptr += ldc;
    _mm256_storeu_ps(cptr + 0, c40); _mm256_storeu_ps(cptr + 8, c41); cptr += ldc;
    _mm256_storeu_ps(cptr + 0, c50); _mm256_storeu_ps(cptr + 8, c51);
}

__attribute__((noinline))
void kuda_asm_dgemm_uk_4x8(size_t K,
                           const double * restrict Ap,
                           const double * restrict Bp,
                           double * restrict C, size_t ldc) {
    double *cptr = C;
    __m256d c00 = _mm256_loadu_pd(cptr + 0), c01 = _mm256_loadu_pd(cptr + 4); cptr += ldc;
    __m256d c10 = _mm256_loadu_pd(cptr + 0), c11 = _mm256_loadu_pd(cptr + 4); cptr += ldc;
    __m256d c20 = _mm256_loadu_pd(cptr + 0), c21 = _mm256_loadu_pd(cptr + 4); cptr += ldc;
    __m256d c30 = _mm256_loadu_pd(cptr + 0), c31 = _mm256_loadu_pd(cptr + 4);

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

    cptr = C;
    _mm256_storeu_pd(cptr + 0, c00); _mm256_storeu_pd(cptr + 4, c01); cptr += ldc;
    _mm256_storeu_pd(cptr + 0, c10); _mm256_storeu_pd(cptr + 4, c11); cptr += ldc;
    _mm256_storeu_pd(cptr + 0, c20); _mm256_storeu_pd(cptr + 4, c21); cptr += ldc;
    _mm256_storeu_pd(cptr + 0, c30); _mm256_storeu_pd(cptr + 4, c31);
}

__attribute__((noinline))
void kuda_asm_q8_0_gemv_4rows(const Q8Gemv4Frame * restrict f) {
    size_t nblocks = f->nblocks;
    size_t qstride = nblocks << 5;
    const int8_t *qs = f->qs4;
    const float *sc = f->sc4;
    const float *x = f->x;

    __m256 a0 = _mm256_setzero_ps();
    __m256 a1 = _mm256_setzero_ps();
    __m256 a2 = _mm256_setzero_ps();
    __m256 a3 = _mm256_setzero_ps();

    for (size_t rem = nblocks; rem > 0; rem--, qs += 32, sc += 1, x += 32) {
        __m256 x0 = _mm256_loadu_ps(x +  0);
        __m256 x1 = _mm256_loadu_ps(x +  8);
        __m256 x2 = _mm256_loadu_ps(x + 16);
        __m256 x3 = _mm256_loadu_ps(x + 24);

        const int8_t *q = qs;
        const float *s = sc;
        {
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a0 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s), a0);
        }
        q += qstride; s += nblocks;
        {
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a1 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s), a1);
        }
        q += qstride; s += nblocks;
        {
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a2 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s), a2);
        }
        q += qstride; s += nblocks;
        {
            __m256 p0 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  0)))), x0);
            __m256 p1 = _mm256_mul_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q +  8)))), x1);
            p0 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 16)))), x2, p0);
            p1 = _mm256_fmadd_ps(_mm256_cvtepi32_ps(_mm256_cvtepi8_epi32(_mm_loadl_epi64((const __m128i *)(q + 24)))), x3, p1);
            a3 = _mm256_fmadd_ps(_mm256_add_ps(p0, p1), _mm256_broadcast_ss(s), a3);
        }
    }

    __m128 r0 = _mm_add_ps(_mm256_castps256_ps128(a0), _mm256_extractf128_ps(a0, 1));
    __m128 r1 = _mm_add_ps(_mm256_castps256_ps128(a1), _mm256_extractf128_ps(a1, 1));
    __m128 r2 = _mm_add_ps(_mm256_castps256_ps128(a2), _mm256_extractf128_ps(a2, 1));
    __m128 r3 = _mm_add_ps(_mm256_castps256_ps128(a3), _mm256_extractf128_ps(a3, 1));
    __m128 h01 = _mm_hadd_ps(r0, r1);
    __m128 h23 = _mm_hadd_ps(r2, r3);
    _mm_storeu_ps(f->y4, _mm_hadd_ps(h01, h23));
}

__attribute__((noinline))
double kuda_asm_dot_f64(const double * restrict a, const double * restrict b, size_t n) {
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
}

__attribute__((noinline))
void kuda_asm_axpy_f64(const AxpyF64Frame * restrict f) {
    const double * restrict x = f->x;
    double * restrict y = f->y;
    size_t n = f->n;
    __m256d av = _mm256_broadcast_sd(&f->alpha);
    size_t i = 0;
    for (; i + 16 <= n; i += 16) {
        _mm256_storeu_pd(y + i +  0, _mm256_fmadd_pd(av, _mm256_loadu_pd(x + i +  0), _mm256_loadu_pd(y + i +  0)));
        _mm256_storeu_pd(y + i +  4, _mm256_fmadd_pd(av, _mm256_loadu_pd(x + i +  4), _mm256_loadu_pd(y + i +  4)));
        _mm256_storeu_pd(y + i +  8, _mm256_fmadd_pd(av, _mm256_loadu_pd(x + i +  8), _mm256_loadu_pd(y + i +  8)));
        _mm256_storeu_pd(y + i + 12, _mm256_fmadd_pd(av, _mm256_loadu_pd(x + i + 12), _mm256_loadu_pd(y + i + 12)));
    }
    for (; i + 4 <= n; i += 4) {
        _mm256_storeu_pd(y + i, _mm256_fmadd_pd(av, _mm256_loadu_pd(x + i), _mm256_loadu_pd(y + i)));
    }
    double a = f->alpha;
    for (; i < n; i++) y[i] += a * x[i];
}

__attribute__((noinline))
void kuda_asm_fft_block_f64(double * restrict r0,
                            double * restrict i0,
                            const double * restrict tw_re,
                            const double * restrict tw_im,
                            size_t half) {
    /* Single contiguous stage-twiddle AVX2+FMA Radix-2 butterfly block (half >= 4) */
    double * restrict r1 = r0 + half;
    double * restrict i1 = i0 + half;
    for (size_t k = 0; k < half; k += 4) {
        __m256d ur = _mm256_loadu_pd(r0 + k);
        __m256d ui = _mm256_loadu_pd(i0 + k);
        __m256d vr = _mm256_loadu_pd(r1 + k);
        __m256d vi = _mm256_loadu_pd(i1 + k);
        __m256d wr = _mm256_loadu_pd(tw_re + k);
        __m256d wi = _mm256_loadu_pd(tw_im + k);
        __m256d tr = _mm256_fmsub_pd(vr, wr, _mm256_mul_pd(vi, wi));
        __m256d ti = _mm256_fmadd_pd(vr, wi, _mm256_mul_pd(vi, wr));
        _mm256_storeu_pd(r0 + k, _mm256_add_pd(ur, tr));
        _mm256_storeu_pd(i0 + k, _mm256_add_pd(ui, ti));
        _mm256_storeu_pd(r1 + k, _mm256_sub_pd(ur, tr));
        _mm256_storeu_pd(i1 + k, _mm256_sub_pd(ui, ti));
    }
}

__attribute__((noinline))
void kuda_asm_philox4x32_fill_u32(const PhiloxFillFrame * restrict f) {
    uint32_t * restrict out = f->out;
    const uint64_t * restrict C = f->consts;
    size_t nblocks = f->nblocks;

    __m256i m0     = _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 0)));
    __m256i m1     = _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 1)));
    __m256i w0     = _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 2)));
    __m256i w1     = _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 3)));
    __m256i mask32 = _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 4)));
    __m256i c0_vec = _mm256_add_epi64(
        _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->c0)), mask32),
        _mm256_loadu_si256((const __m256i *)(C + 6)));

    for (size_t i = 0; i + 4 <= nblocks; i += 4) {
        __m256i v0  = c0_vec;
        __m256i v1  = _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->c1)), mask32);
        __m256i v2  = _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->c2)), mask32);
        __m256i v3  = _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->c3)), mask32);
        __m256i rk0 = _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->k0)), mask32);
        __m256i rk1 = _mm256_and_si256(_mm256_broadcastd_epi32(_mm_cvtsi32_si128((int)f->k1)), mask32);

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
        c0_vec = _mm256_add_epi64(c0_vec, _mm256_broadcastq_epi64(_mm_loadl_epi64((const __m128i *)(C + 5))));
    }
}

int main(int argc, char **argv) {
    /* Opaque argv-driven calls prevent interprocedural constant specialization! */
    if (argc > 1000) {
        size_t u = (size_t)argc;
        size_t ldc = (size_t)(uintptr_t)argv[4];
        kuda_asm_sgemm_uk_6x16((const SGEMM6x16Frame *)argv[0]);
        kuda_asm_dgemm_uk_4x8(u, (const double *)argv[0], (const double *)argv[1], (double *)argv[2], ldc);
        kuda_asm_q8_0_gemv_4rows((const Q8Gemv4Frame *)argv[0]);
        double d = kuda_asm_dot_f64((const double *)argv[0], (const double *)argv[1], u);
        kuda_asm_axpy_f64((const AxpyF64Frame *)argv[1]);
        kuda_asm_fft_block_f64((double *)argv[0], (double *)argv[1], (const double *)argv[2], (const double *)argv[3], ldc);
        kuda_asm_philox4x32_fill_u32((const PhiloxFillFrame *)argv[3]);
        return (int)d;
    }
    return 0;
}
`

var forbiddenRegRe = regexp.MustCompile(`\b(r14|r14d|r14w|r14b|rbp|ebp|bp|bpl|rsp|esp|sp|spl|rbx|ebx|r12|r12d|r13|r13d|r15|r15d|call|syscall)\b`)
var sysVArgRegs = []string{"DI", "SI", "DX", "CX", "R8", "R9"}

type extracted struct {
	Code        []byte
	DisasmLines []string
	Fact        ftlcFuncFact
	UsesYMM     bool
	HasVZeroUp  bool
}

func main() {
	ftlcPath := flag.String("ftlc", "", "path to ftlc binary (defaults to $FTLC, PATH, or ~/.local/bin/ftlc)")
	outDir := flag.String("out", ".", "output directory for kernels_amd64.{go,s}")
	flag.Parse()

	if *ftlcPath == "" {
		if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
			*ftlcPath = env
		} else if p, err := exec.LookPath("ftlc"); err == nil {
			*ftlcPath = p
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			*ftlcPath = filepath.Join(home, ".local", "bin", "ftlc")
		}
	}

	tmpDir, err := os.MkdirTemp("", "kuda-sci-genasm-*")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	verOut, err := exec.Command(*ftlcPath, "--version").CombinedOutput()
	if err != nil {
		fatal(fmt.Errorf("ftlc --version: %w (%s)", err, string(verOut)))
	}
	ftlcVer := strings.TrimSpace(strings.Split(string(verOut), "\n")[0])

	cPath := filepath.Join(tmpDir, "sci_asm.c")
	elfPath := filepath.Join(tmpDir, "sci_asm.elf")
	factsPath := filepath.Join(tmpDir, "facts.json")

	if err := os.WriteFile(cPath, []byte(cSource), 0o600); err != nil {
		fatal(err)
	}

	cmd := exec.Command(*ftlcPath,
		"-std=gnu23", "-g", "-O3", "-march=haswell",
		"--cache=off",
		"--facts="+factsPath,
		cPath, "-o", elfPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		fatal(fmt.Errorf("ftlc compile failed: %w\n%s", err, string(out)))
	}

	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		fatal(err)
	}
	var facts ftlcFactsFile
	if err := json.Unmarshal(factsRaw, &facts); err != nil {
		fatal(err)
	}
	factByName := make(map[string]ftlcFuncFact, len(facts.Functions))
	for _, fn := range facts.Functions {
		factByName[fn.Name] = fn
	}

	ef, err := elf.Open(elfPath)
	if err != nil {
		fatal(err)
	}
	defer ef.Close()

	if ro := ef.Section(".rodata"); ro != nil && ro.Size != 0 {
		fatal(fmt.Errorf("expected 0-byte .rodata, got %d bytes", ro.Size))
	}
	textSec := ef.Section(".text")
	if textSec == nil {
		fatal(fmt.Errorf("missing .text section"))
	}
	textBytes, err := textSec.Data()
	if err != nil {
		fatal(err)
	}
	syms, err := ef.Symbols()
	if err != nil {
		fatal(err)
	}
	symByName := make(map[string]elf.Symbol, len(syms))
	for _, s := range syms {
		symByName[s.Name] = s
	}

	results := make(map[string]extracted, len(kernels))
	totalBytes := 0
	for _, k := range kernels {
		fact, ok := factByName[k.CSymbol]
		if !ok {
			fatal(fmt.Errorf("%s missing from ftlc --facts", k.CSymbol))
		}
		if fact.Allocates != nil {
			fatal(fmt.Errorf("%s allocates=%v", k.CSymbol, fact.Allocates))
		}
		if fact.Syscall != nil {
			fatal(fmt.Errorf("%s syscall=%v", k.CSymbol, fact.Syscall))
		}
		if len(fact.Calls) != 0 {
			fatal(fmt.Errorf("%s calls=%v (must be leaf)", k.CSymbol, fact.Calls))
		}
		if fact.FrameBytes != 0 || fact.SpillSlots != 0 {
			fatal(fmt.Errorf("%s frame_bytes=%d spill_slots=%d (must be 0/0)", k.CSymbol, fact.FrameBytes, fact.SpillSlots))
		}
		sym, ok := symByName[k.CSymbol]
		if !ok {
			fatal(fmt.Errorf("%s missing from ELF symtab", k.CSymbol))
		}
		startOff := int(sym.Value - textSec.Addr)
		code := append([]byte(nil), textBytes[startOff:startOff+fact.CodeBytes]...)
		if len(code) == 0 || code[len(code)-1] != 0xc3 {
			fatal(fmt.Errorf("%s does not end with RET (0xc3)", k.CSymbol))
		}

		disCmd := exec.Command("objdump", "-d", "-Mintel",
			fmt.Sprintf("--start-address=0x%x", sym.Value),
			fmt.Sprintf("--stop-address=0x%x", sym.Value+uint64(fact.CodeBytes)),
			elfPath,
		)
		disOut, err := disCmd.CombinedOutput()
		if err != nil {
			fatal(fmt.Errorf("objdump %s: %w\n%s", k.CSymbol, err, string(disOut)))
		}
		var disLines []string
		usesYMM := false
		hasVZeroUp := false
		for _, line := range strings.Split(string(disOut), "\n") {
			trim := strings.TrimSpace(line)
			if trim == "" || strings.HasPrefix(trim, elfPath) || strings.HasPrefix(trim, "Disassembly of") || strings.HasSuffix(trim, ">:") {
				continue
			}
			parts := strings.SplitN(trim, "\t", 3)
			if len(parts) < 3 {
				continue
			}
			inst := strings.TrimSpace(parts[2])
			disLines = append(disLines, fmt.Sprintf("%-8s %-24s %s", strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), inst))
			if m := forbiddenRegRe.FindString(inst); m != "" {
				fatal(fmt.Errorf("Go ABI violation in %s: %q touches forbidden %q", k.CSymbol, inst, m))
			}
			if strings.Contains(inst, "rip") {
				fatal(fmt.Errorf("PIC violation in %s: %q uses RIP-relative addressing", k.CSymbol, inst))
			}
			if strings.Contains(inst, "ymm") {
				usesYMM = true
			}
			if strings.HasPrefix(inst, "vzeroupper") {
				hasVZeroUp = true
			}
		}
		if !usesYMM {
			fatal(fmt.Errorf("%s did not emit 256-bit YMM AVX2 code", k.CSymbol))
		}
		if !hasVZeroUp || !bytes.Contains(code, []byte{0xc5, 0xf8, 0x77}) {
			fatal(fmt.Errorf("%s uses YMM without VZEROUPPER", k.CSymbol))
		}
		results[k.CSymbol] = extracted{
			Code: code, DisasmLines: disLines, Fact: fact, UsesYMM: usesYMM, HasVZeroUp: hasVZeroUp,
		}
		totalBytes += len(code)
		fmt.Printf("VERIFIED %-30s code=%4d B  frame=0  spills=0  alloc=nil  ymm=true  vzeroupper=true\n",
			k.CSymbol, len(code))
	}

	// Emit kernels_amd64.s
	var sb strings.Builder
	sb.WriteString("// Code generated by `go run gen_asm.go`; DO NOT EDIT.\n")
	sb.WriteString("//go:build amd64 && !race && !purego\n\n")
	sb.WriteString("#include \"textflag.h\"\n\n")
	sb.WriteString("// Verified Go ABI0 Invariants across all embedded `ftlc -O3 -march=haswell` AVX2+FMA blobs:\n")
	sb.WriteString("//   - allocates == nil, syscall == nil, calls == [] (100% self-contained leaf .text)\n")
	sb.WriteString("//   - frame_bytes == 0, spill_slots == 0 (SP & pcsp invariant at every instruction)\n")
	sb.WriteString("//   - R14 (Go g), BP (frame), SP (stack), RBX/R12/R13/R15 untouched\n")
	sb.WriteString("//   - 0-byte .rodata, 0 RIP-relative accesses (100% position-independent)\n")
	sb.WriteString("//   - VZEROUPPER (c5 f8 77) emitted before RET (zero SSE stall on Go's XORPS X15,X15)\n\n")

	for _, k := range kernels {
		ext := results[k.CSymbol]
		blobSym := k.CSymbol + "_ftlc"
		fmt.Fprintf(&sb, "// %s -> %s (%s, code_bytes=%d, frame_bytes=0, ymm=true, vzeroupper=true)\n",
			k.AsmStub, k.CSymbol, ftlcVer, len(ext.Code))
		fmt.Fprintf(&sb, "TEXT ·%s(SB), NOSPLIT, $0-%d\n", k.AsmStub, k.ArgSize)
		if k.PassFramePtr {
			fmt.Fprintf(&sb, "\tLEAQ %s+0(FP), DI\n", k.FirstParam)
		} else {
			for i, a := range k.DirectArgs {
				fmt.Fprintf(&sb, "\tMOVQ %s, %s\n", a, sysVArgRegs[i])
			}
		}
		fmt.Fprintf(&sb, "\tCALL ·%s(SB)\n", blobSym)
		if k.RetType == "float64" {
			fmt.Fprintf(&sb, "\tMOVSD X0, ret+%d(FP)\n", k.RetOff)
		}
		sb.WriteString("\tRET\n\n")

		fmt.Fprintf(&sb, "// Disassembly of %s (%d bytes):\n", k.CSymbol, len(ext.Code))
		for _, dl := range ext.DisasmLines {
			fmt.Fprintf(&sb, "//   %s\n", dl)
		}
		fmt.Fprintf(&sb, "TEXT ·%s(SB), NOSPLIT|NOFRAME, $0-0\n", blobSym)
		for i := 0; i < len(ext.Code); i += 8 {
			end := i + 8
			if end > len(ext.Code) {
				end = len(ext.Code)
			}
			sb.WriteString("\t")
			for j := i; j < end; j++ {
				if j > i {
					sb.WriteString("; ")
				}
				fmt.Fprintf(&sb, "BYTE $0x%02x", ext.Code[j])
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}

	asmPath := filepath.Join(*outDir, "kernels_amd64.s")
	if err := os.WriteFile(asmPath, []byte(sb.String()), 0o644); err != nil {
		fatal(err)
	}

	goBridge := `// Code generated by ` + "`go run gen_asm.go`" + `; DO NOT EDIT.
//go:build amd64 && !race && !purego

package sci

import "unsafe"

// BackendMode reports which dual-mode execution backend was selected at compile time.
func BackendMode() string {
	return "ftlc-amd64-plan9-asm"
}

//go:noescape
func sgemmUK6x16Asm(k uintptr, ap, bp, c *float32, ldc uintptr)

//go:noescape
func dgemmUK4x8Asm(k uintptr, ap, bp, c *float64, ldc uintptr)

//go:noescape
func q8Gemv4RowsAsm(y4 *float32, qs4 *int8, sc4, x *float32, nblocks uintptr)

//go:noescape
func dotF64Asm(a, b *float64, n uintptr) float64

//go:noescape
func axpyF64Asm(x, y *float64, n uintptr, alpha float64)

//go:noescape
func fftBlockF64Asm(r0, i0, twRe, twIm *float64, half uintptr)

//go:noescape
func philoxFillU32Asm(out *uint32, consts *uint64, nblocks uintptr, c0, c1, c2, c3, k0, k1 uint32)

var philoxAVX2Consts = [10]uint64{
	0x00000000D2511F53, // M0
	0x00000000CD9E8D57, // M1
	0x000000009E3779B9, // W0
	0x00000000BB67AE85, // W1
	0x00000000FFFFFFFF, // MASK32
	4,                  // INC4
	0, 1, 2, 3,         // lane offsets
}

func sgemmUK6x16Kernel(k int, ap, bp, c []float32, ldc int) {
	if k <= 0 {
		return
	}
	sgemmUK6x16Asm(uintptr(k), unsafe.SliceData(ap), unsafe.SliceData(bp), unsafe.SliceData(c), uintptr(ldc))
}

func dgemmUK4x8Kernel(k int, ap, bp, c []float64, ldc int) {
	if k <= 0 {
		return
	}
	dgemmUK4x8Asm(uintptr(k), unsafe.SliceData(ap), unsafe.SliceData(bp), unsafe.SliceData(c), uintptr(ldc))
}

func q8Gemv4RowsKernel(y4 []float32, qs4 []int8, sc4 []float32, x []float32, nblocks int) {
	if nblocks <= 0 {
		return
	}
	q8Gemv4RowsAsm(unsafe.SliceData(y4), unsafe.SliceData(qs4), unsafe.SliceData(sc4), unsafe.SliceData(x), uintptr(nblocks))
}

func dotF64Kernel(a, b []float64, n int) float64 {
	if n <= 0 {
		return 0
	}
	return dotF64Asm(unsafe.SliceData(a), unsafe.SliceData(b), uintptr(n))
}

func axpyF64Kernel(alpha float64, x, y []float64, n int) {
	if n <= 0 {
		return
	}
	axpyF64Asm(unsafe.SliceData(x), unsafe.SliceData(y), uintptr(n), alpha)
}

func fftStageF64Kernel(re, im, twRe, twIm []float64, n, half int) {
	if n <= 1 || half < 4 {
		pureGoFFTStageF64(re, im, twRe, twIm, n, half)
		return
	}
	twR := unsafe.SliceData(twRe)
	twI := unsafe.SliceData(twIm)
	step := half << 1
	for j := 0; j < n; j += step {
		fftBlockF64Asm(&re[j], &im[j], twR, twI, uintptr(half))
	}
}

func philoxFillU32Kernel(out []uint32, nblocks int, c0, c1, c2, c3, k0, k1 uint32) {
	if nblocks <= 0 {
		return
	}
	n4 := nblocks &^ 3
	if n4 > 0 && uint64(c0)+uint64(n4) <= 0xFFFFFFFF {
		philoxFillU32Asm(unsafe.SliceData(out), &philoxAVX2Consts[0], uintptr(n4), c0, c1, c2, c3, k0, k1)
		if n4 < nblocks {
			pureGoPhiloxFillU32(out[n4*4:], nblocks-n4, c0+uint32(n4), c1, c2, c3, k0, k1)
		}
		return
	}
	pureGoPhiloxFillU32(out, nblocks, c0, c1, c2, c3, k0, k1)
}
`
	goPath := filepath.Join(*outDir, "kernels_amd64.go")
	if err := os.WriteFile(goPath, []byte(goBridge), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("EMITTED %s and %s (%d kernels, %d bytes total AVX2+FMA machine code)\n",
		goPath, asmPath, len(kernels), totalBytes)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "gen_asm error: %v\n", err)
	os.Exit(1)
}
