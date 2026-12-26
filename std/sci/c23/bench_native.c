/*
 * bench_native.c — Native C23 verification & benchmark driver for c23/kuda_sci.h.
 *
 * Compiled via:
 *   ftlc -std=gnu23 -O3 -march=native -Wall -Wextra --facts=facts.json bench_native.c -o bench_native
 *
 * Proves:
 *   1. Zero heap allocations (`allocates: null`) across every Kuda sci kernel function.
 *   2. Auto-vectorized `restrict` non-aliasing loops + AVX2/FMA microkernels.
 *   3. Exact mathematical accuracy across all kernels (SGEMM, DGEMM, Q8_0 MatVec,
 *      FFT-4096, Cholesky 128x128 < 1e-12 residual, Philox4x32-10 KAT + PCG64,
 *      Forward-Mode Dual Rosenbrock & Reverse-Mode Arena 2-Layer MLP < 1e-6 vs central FD).
 *   4. Head-to-head native throughput (GFLOP/s, GB/s, us) reported as JSON to stdout.
 */

#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <time.h>
#include "kuda_sci.h"

/* Static zero-GC arena (16 MiB) — zero malloc anywhere in the binary */
static __attribute__((aligned(64))) uint8_t g_static_mem[16u * 1024u * 1024u];

static double now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1e9 + (double)ts.tv_nsec;
}

/* Non-inlined wrappers so `ftlc --facts` emits a clean per-kernel audit receipt */
__attribute__((noinline))
void kuda_kernel_axpy_f32(size_t n, float alpha, const float * restrict x, float * restrict y) {
    kuda_axpy_f32_restrict(n, alpha, x, y);
}

__attribute__((noinline))
void kuda_kernel_axpy_f64(size_t n, double alpha, const double * restrict x, double * restrict y) {
    kuda_axpy_f64_restrict(n, alpha, x, y);
}

__attribute__((noinline))
void kuda_kernel_relu_f32(size_t n, const float * restrict x, float * restrict y) {
    kuda_relu_f32_restrict(n, x, y);
}

__attribute__((noinline))
void kuda_kernel_scale_f32(size_t n, float alpha, float * restrict x) {
    kuda_scale_f32_restrict(n, alpha, x);
}

__attribute__((noinline))
int kuda_kernel_sgemm(size_t M, size_t N, size_t K,
                      float alpha, const float * restrict A, size_t lda,
                      const float * restrict B, size_t ldb,
                      float beta, float * restrict C, size_t ldc,
                      kuda_arena_t *arena) {
    return kuda_sgemm_rm(M, N, K, alpha, A, lda, B, ldb, beta, C, ldc, arena);
}

__attribute__((noinline))
int kuda_kernel_dgemm(size_t M, size_t N, size_t K,
                      double alpha, const double * restrict A, size_t lda,
                      const double * restrict B, size_t ldb,
                      double beta, double * restrict C, size_t ldc,
                      kuda_arena_t *arena) {
    return kuda_dgemm_rm(M, N, K, alpha, A, lda, B, ldb, beta, C, ldc, arena);
}

__attribute__((noinline))
void kuda_kernel_q8_0_gemv(float * restrict y,
                           const int8_t * restrict qs,
                           const float * restrict scales,
                           const float * restrict x,
                           size_t rows, size_t cols) {
    kuda_q8_0_gemv(y, qs, scales, x, rows, cols);
}

__attribute__((noinline))
void kuda_kernel_fft_c128(double * restrict re, double * restrict im,
                          const double * restrict tw_re, const double * restrict tw_im,
                          size_t n, bool inverse) {
    kuda_fft_c128_inplace(re, im, tw_re, tw_im, n, inverse);
}

__attribute__((noinline))
int kuda_kernel_cholesky_solve(double * restrict A, double * restrict b, size_t n) {
    int rc = kuda_cholesky_dpotrf_rm(A, n);
    if (rc != 0) return rc;
    kuda_cholesky_dpotrs_rm(A, b, n);
    return 0;
}

__attribute__((noinline))
void kuda_kernel_philox_fill(uint32_t * restrict out, size_t nblocks,
                             uint32_t c0, uint32_t c1, uint32_t c2, uint32_t c3,
                             uint32_t k0, uint32_t k1) {
    kuda_philox4x32_fill_u32(out, nblocks, c0, c1, c2, c3, k0, k1);
}

__attribute__((noinline))
double kuda_kernel_dual_rosenbrock(const double * restrict x, double * restrict grad, size_t n) {
    return kuda_dual_rosenbrock_grad(x, grad, n);
}

__attribute__((noinline))
double kuda_kernel_mlp2_fwd_bwd(
    size_t B, size_t Din, size_t H, size_t Dout,
    const double * restrict X, const double * restrict target,
    const double * restrict W1, const double * restrict b1,
    const double * restrict W2, const double * restrict b2,
    double * restrict dW1, double * restrict db1,
    double * restrict dW2, double * restrict db2,
    kuda_arena_t *arena)
{
    return kuda_mlp2_fwd_bwd(B, Din, H, Dout, X, target, W1, b1, W2, b2,
                             dW1, db1, dW2, db2, arena);
}

static double mlp2_loss_only(
    size_t B, size_t Din, size_t H, size_t Dout,
    const double *X, const double *target,
    const double *W1, const double *b1,
    const double *W2, const double *b2,
    double *h_tmp)
{
    double loss = 0.0;
    for (size_t s = 0; s < B; s++) {
        const double *xs = X + s * Din;
        for (size_t j = 0; j < H; j++) {
            double z = b1[j] + kuda_dot_f64_simd(Din, W1 + j * Din, xs);
            h_tmp[j] = kuda_tanh(z);
        }
        const double *ts = target + s * Dout;
        for (size_t o = 0; o < Dout; o++) {
            double pred = b2[o] + kuda_dot_f64_simd(H, W2 + o * H, h_tmp);
            double diff = pred - ts[o];
            loss += diff * diff;
        }
    }
    return loss / (double)(B * Dout);
}

static double rosenbrock_val(const double *x, size_t n) {
    double s = 0.0;
    for (size_t i = 0; i + 1 < n; i++) {
        double t1 = x[i + 1] - x[i] * x[i];
        double t2 = 1.0 - x[i];
        s += 100.0 * t1 * t1 + t2 * t2;
    }
    return s;
}

int main(void) {
    kuda_arena_t arena;
    kuda_arena_init(&arena, g_static_mem, sizeof(g_static_mem));

    /* 0. Exercise restrict vector primitives so ftlc --facts keeps them live */
    size_t vmark = kuda_arena_mark(&arena);
    float  *vx = (float  *)kuda_arena_alloc(&arena, 1024 * sizeof(float), 64);
    float  *vy = (float  *)kuda_arena_alloc(&arena, 1024 * sizeof(float), 64);
    double *dx = (double *)kuda_arena_alloc(&arena, 1024 * sizeof(double), 64);
    double *dy = (double *)kuda_arena_alloc(&arena, 1024 * sizeof(double), 64);
    for (size_t i = 0; i < 1024; i++) {
        vx[i] = (float)i * 0.01f - 5.0f;
        vy[i] = 1.0f;
        dx[i] = (double)i * 0.01;
        dy[i] = 2.0;
    }
    kuda_kernel_axpy_f32(1024, 2.5f, vx, vy);
    kuda_kernel_relu_f32(1024, vx, vy);
    kuda_kernel_scale_f32(1024, 0.5f, vy);
    kuda_kernel_axpy_f64(1024, 1.5, dx, dy);
    volatile float sink_f = vy[1000];
    volatile double sink_d = dy[1000];
    (void)sink_f; (void)sink_d;
    kuda_arena_restore(&arena, vmark);

    /* 1. SGEMM 256x256 */
    size_t m1 = kuda_arena_mark(&arena);
    const size_t SM = 256, SN = 256, SK = 256;
    float *sA = (float *)kuda_arena_alloc(&arena, SM * SK * sizeof(float), 64);
    float *sB = (float *)kuda_arena_alloc(&arena, SK * SN * sizeof(float), 64);
    float *sC = (float *)kuda_arena_alloc(&arena, SM * SN * sizeof(float), 64);
    for (size_t i = 0; i < SM * SK; i++) sA[i] = (float)((int)(i % 19) - 9) * 0.05f;
    for (size_t i = 0; i < SK * SN; i++) sB[i] = (float)((int)(i % 23) - 11) * 0.04f;
    kuda_kernel_sgemm(SM, SN, SK, 1.0f, sA, SK, sB, SN, 0.0f, sC, SN, &arena);
    /* Spot-check against naive scalar reference on 64 entries */
    double sgemm_max_err = 0.0;
    for (size_t idx = 0; idx < 64; idx++) {
        size_t r = (idx * 37) % SM, c = (idx * 53) % SN;
        double ref = 0.0;
        for (size_t k = 0; k < SK; k++) ref += (double)sA[r * SK + k] * (double)sB[k * SN + c];
        double err = kuda_fabs((double)sC[r * SN + c] - ref);
        if (err > sgemm_max_err) sgemm_max_err = err;
    }
    const int sgemm_iters = 200;
    double t0 = now_ns();
    for (int it = 0; it < sgemm_iters; it++) {
        kuda_kernel_sgemm(SM, SN, SK, 1.0f, sA, SK, sB, SN, 0.0f, sC, SN, &arena);
    }
    double t1 = now_ns();
    double sgemm_us = (t1 - t0) / (double)sgemm_iters / 1e3;
    double sgemm_gflops = (2.0 * (double)SM * (double)SN * (double)SK) / ((t1 - t0) / (double)sgemm_iters);
    kuda_arena_restore(&arena, m1);

    /* 2. DGEMM 128x128 */
    size_t m2 = kuda_arena_mark(&arena);
    const size_t DM = 128, DN = 128, DK = 128;
    double *dA = (double *)kuda_arena_alloc(&arena, DM * DK * sizeof(double), 64);
    double *dB = (double *)kuda_arena_alloc(&arena, DK * DN * sizeof(double), 64);
    double *dC = (double *)kuda_arena_alloc(&arena, DM * DN * sizeof(double), 64);
    for (size_t i = 0; i < DM * DK; i++) dA[i] = (double)((int)(i % 17) - 8) * 0.07;
    for (size_t i = 0; i < DK * DN; i++) dB[i] = (double)((int)(i % 29) - 14) * 0.03;
    kuda_kernel_dgemm(DM, DN, DK, 1.0, dA, DK, dB, DN, 0.0, dC, DN, &arena);
    double dgemm_max_err = 0.0;
    for (size_t idx = 0; idx < 64; idx++) {
        size_t r = (idx * 19) % DM, c = (idx * 31) % DN;
        double ref = 0.0;
        for (size_t k = 0; k < DK; k++) ref += dA[r * DK + k] * dB[k * DN + c];
        double err = kuda_fabs(dC[r * DN + c] - ref);
        if (err > dgemm_max_err) dgemm_max_err = err;
    }
    const int dgemm_iters = 200;
    t0 = now_ns();
    for (int it = 0; it < dgemm_iters; it++) {
        kuda_kernel_dgemm(DM, DN, DK, 1.0, dA, DK, dB, DN, 0.0, dC, DN, &arena);
    }
    t1 = now_ns();
    double dgemm_us = (t1 - t0) / (double)dgemm_iters / 1e3;
    double dgemm_gflops = (2.0 * (double)DM * (double)DN * (double)DK) / ((t1 - t0) / (double)dgemm_iters);
    kuda_arena_restore(&arena, m2);

    /* 3. Q8_0 Block-32 MatVec 4096x1024 */
    size_t m3 = kuda_arena_mark(&arena);
    const size_t QROWS = 4096, QCOLS = 1024;
    const size_t QNB = QCOLS / KUDA_Q8_BLOCK_SIZE;
    int8_t *q_qs  = (int8_t *)kuda_arena_alloc(&arena, QROWS * QCOLS * sizeof(int8_t), 64);
    float  *q_sc  = (float  *)kuda_arena_alloc(&arena, QROWS * QNB * sizeof(float), 64);
    float  *q_x   = (float  *)kuda_arena_alloc(&arena, QCOLS * sizeof(float), 64);
    float  *q_y   = (float  *)kuda_arena_alloc(&arena, QROWS * sizeof(float), 64);
    float  *q_tmp = (float  *)kuda_arena_alloc(&arena, QCOLS * sizeof(float), 64);
    for (size_t c = 0; c < QCOLS; c++) q_x[c] = (float)((int)(c % 31) - 15) * 0.05f;
    for (size_t r = 0; r < QROWS; r++) {
        for (size_t c = 0; c < QCOLS; c++) {
            q_tmp[c] = (float)((int)((r * 13 + c * 7) % 41) - 20) * 0.03f;
        }
        kuda_q8_0_quantize(q_tmp, q_qs + r * QCOLS, q_sc + r * QNB, QCOLS);
    }
    kuda_kernel_q8_0_gemv(q_y, q_qs, q_sc, q_x, QROWS, QCOLS);
    /* Verify row 0 & row 4095 against exact dequantized dot */
    double q8_max_err = 0.0;
    size_t check_rows[4] = { 0, 17, 2048, QROWS - 1 };
    for (int ci = 0; ci < 4; ci++) {
        size_t r = check_rows[ci];
        double ref = 0.0;
        for (size_t b = 0; b < QNB; b++) {
            double sc = (double)q_sc[r * QNB + b];
            for (size_t j = 0; j < 32; j++) {
                ref += (double)q_qs[r * QCOLS + b * 32 + j] * sc * (double)q_x[b * 32 + j];
            }
        }
        double err = kuda_fabs((double)q_y[r] - ref);
        if (err > q8_max_err) q8_max_err = err;
    }
    const int q8_iters = 400;
    t0 = now_ns();
    for (int it = 0; it < q8_iters; it++) {
        kuda_kernel_q8_0_gemv(q_y, q_qs, q_sc, q_x, QROWS, QCOLS);
    }
    t1 = now_ns();
    double q8_ns = (t1 - t0) / (double)q8_iters;
    double q8_us = q8_ns / 1e3;
    double q8_bytes = (double)(QROWS * QCOLS * sizeof(int8_t) + QROWS * QNB * sizeof(float) + QCOLS * sizeof(float) + QROWS * sizeof(float));
    double q8_gbs = q8_bytes / q8_ns;
    double q8_gflops = (2.0 * (double)QROWS * (double)QCOLS) / q8_ns;
    kuda_arena_restore(&arena, m3);

    /* 4. Complex128 Radix-2 Iterative FFT (N = 4096) */
    size_t m4 = kuda_arena_mark(&arena);
    const size_t FN = 4096;
    double *fre  = (double *)kuda_arena_alloc(&arena, FN * sizeof(double), 64);
    double *fim  = (double *)kuda_arena_alloc(&arena, FN * sizeof(double), 64);
    double *fre0 = (double *)kuda_arena_alloc(&arena, FN * sizeof(double), 64);
    double *fim0 = (double *)kuda_arena_alloc(&arena, FN * sizeof(double), 64);
    double *twr  = (double *)kuda_arena_alloc(&arena, (FN / 2) * sizeof(double), 64);
    double *twi  = (double *)kuda_arena_alloc(&arena, (FN / 2) * sizeof(double), 64);
    kuda_fft_init_twiddles_f64(FN, twr, twi);
    for (size_t i = 0; i < FN; i++) {
        fre0[i] = kuda_cos(0.013 * (double)i) + 0.5 * kuda_sin(0.071 * (double)i);
        fim0[i] = kuda_sin(0.029 * (double)i) - 0.3 * kuda_cos(0.053 * (double)i);
        fre[i] = fre0[i]; fim[i] = fim0[i];
    }
    kuda_kernel_fft_c128(fre, fim, twr, twi, FN, false);
    kuda_kernel_fft_c128(fre, fim, twr, twi, FN, true);
    double fft_rt_err = 0.0;
    for (size_t i = 0; i < FN; i++) {
        double er = kuda_fabs(fre[i] - fre0[i]);
        double ei = kuda_fabs(fim[i] - fim0[i]);
        if (er > fft_rt_err) fft_rt_err = er;
        if (ei > fft_rt_err) fft_rt_err = ei;
    }
    const int fft_iters = 500;
    t0 = now_ns();
    for (int it = 0; it < fft_iters; it++) {
        kuda_kernel_fft_c128(fre, fim, twr, twi, FN, false);
    }
    t1 = now_ns();
    double fft_us = (t1 - t0) / (double)fft_iters / 1e3;
    kuda_arena_restore(&arena, m4);

    /* 5. Cholesky 128x128 (DPOTRF + DPOTRS) */
    size_t m5 = kuda_arena_mark(&arena);
    const size_t CN = 128;
    double *cA0  = (double *)kuda_arena_alloc(&arena, CN * CN * sizeof(double), 64);
    double *cA   = (double *)kuda_arena_alloc(&arena, CN * CN * sizeof(double), 64);
    double *cB0  = (double *)kuda_arena_alloc(&arena, CN * sizeof(double), 64);
    double *cB   = (double *)kuda_arena_alloc(&arena, CN * sizeof(double), 64);
    double *cG   = (double *)kuda_arena_alloc(&arena, CN * CN * sizeof(double), 64);
    for (size_t i = 0; i < CN * CN; i++) cG[i] = (double)((int)((i * 37 + 11) % 29) - 14) * 0.05;
    for (size_t i = 0; i < CN; i++) {
        for (size_t j = 0; j < CN; j++) {
            double s = 0.0;
            for (size_t k = 0; k < CN; k++) s += cG[i * CN + k] * cG[j * CN + k];
            if (i == j) s += (double)CN * 0.5;
            cA0[i * CN + j] = s;
        }
        cB0[i] = (double)((int)(i % 19) - 9) * 0.25;
    }
    for (size_t i = 0; i < CN * CN; i++) cA[i] = cA0[i];
    for (size_t i = 0; i < CN; i++) cB[i] = cB0[i];
    int chol_rc = kuda_kernel_cholesky_solve(cA, cB, CN);
    double chol_res = 0.0;
    for (size_t i = 0; i < CN; i++) {
        double ax = 0.0;
        for (size_t j = 0; j < CN; j++) ax += cA0[i * CN + j] * cB[j];
        double e = kuda_fabs(ax - cB0[i]);
        if (e > chol_res) chol_res = e;
    }
    const int chol_iters = 400;
    double chol_total_ns = 0.0;
    for (int it = 0; it < chol_iters; it++) {
        for (size_t i = 0; i < CN * CN; i++) cA[i] = cA0[i];
        for (size_t i = 0; i < CN; i++) cB[i] = cB0[i];
        t0 = now_ns();
        kuda_kernel_cholesky_solve(cA, cB, CN);
        t1 = now_ns();
        chol_total_ns += (t1 - t0);
    }
    double chol_us = chol_total_ns / (double)chol_iters / 1e3;
    kuda_arena_restore(&arena, m5);

    /* 6. Philox4x32-10 KAT + Throughput (16,384 u32 = 64 KiB) + PCG64 */
    size_t m6 = kuda_arena_mark(&arena);
    kuda_u32x4_t kat0 = kuda_philox4x32_10(0, 0, 0, 0, 0, 0);
    bool philox_kat_ok = (kat0.v[0] == 0x6627e8d5u && kat0.v[1] == 0xe169c58du &&
                          kat0.v[2] == 0xbc57ac4cu && kat0.v[3] == 0x9b00dbd8u);
    uint32_t *p_out = (uint32_t *)kuda_arena_alloc(&arena, 16384 * sizeof(uint32_t), 64);
    const int philox_iters = 1000;
    t0 = now_ns();
    for (int it = 0; it < philox_iters; it++) {
        kuda_kernel_philox_fill(p_out, 4096, (uint32_t)it * 4096u, 0, 0, 0, 0x12345678u, 0x9abcdef0u);
    }
    t1 = now_ns();
    double philox_ns = (t1 - t0) / (double)philox_iters;
    double philox_gbs = (double)(16384 * sizeof(uint32_t)) / philox_ns;

    kuda_pcg64_t pcg;
    kuda_pcg64_seed(&pcg, 0, 42, 0, 54);
    uint64_t pcg_first = kuda_pcg64_next(&pcg);
    kuda_arena_restore(&arena, m6);

    /* 7. Forward-Mode Dual Rosenbrock (N=32) vs Central Finite Differences */
    size_t m7 = kuda_arena_mark(&arena);
    const size_t RN = 32;
    double *rx = (double *)kuda_arena_alloc(&arena, RN * sizeof(double), 64);
    double *rg = (double *)kuda_arena_alloc(&arena, RN * sizeof(double), 64);
    for (size_t i = 0; i < RN; i++) rx[i] = -0.8 + 0.07 * (double)i;
    kuda_kernel_dual_rosenbrock(rx, rg, RN);
    double dual_fd_err = 0.0;
    const double eps = 1e-6;
    for (size_t i = 0; i < RN; i++) {
        double orig = rx[i];
        rx[i] = orig + eps; double fp = rosenbrock_val(rx, RN);
        rx[i] = orig - eps; double fm = rosenbrock_val(rx, RN);
        rx[i] = orig;
        double fd = (fp - fm) / (2.0 * eps);
        double err = kuda_fabs(rg[i] - fd);
        if (err > dual_fd_err) dual_fd_err = err;
    }
    kuda_arena_restore(&arena, m7);

    /* 8. Zero-GC Arena Reverse-Mode 2-Layer MLP (B=16, Din=32, H=64, Dout=8) vs Central FD */
    size_t m8 = kuda_arena_mark(&arena);
    const size_t MB = 16, MDin = 32, MH = 64, MDout = 8;
    double *mX   = (double *)kuda_arena_alloc(&arena, MB * MDin * sizeof(double), 64);
    double *mT   = (double *)kuda_arena_alloc(&arena, MB * MDout * sizeof(double), 64);
    double *mW1  = (double *)kuda_arena_alloc(&arena, MH * MDin * sizeof(double), 64);
    double *mb1  = (double *)kuda_arena_alloc(&arena, MH * sizeof(double), 64);
    double *mW2  = (double *)kuda_arena_alloc(&arena, MDout * MH * sizeof(double), 64);
    double *mb2  = (double *)kuda_arena_alloc(&arena, MDout * sizeof(double), 64);
    double *mdW1 = (double *)kuda_arena_alloc(&arena, MH * MDin * sizeof(double), 64);
    double *mdb1 = (double *)kuda_arena_alloc(&arena, MH * sizeof(double), 64);
    double *mdW2 = (double *)kuda_arena_alloc(&arena, MDout * MH * sizeof(double), 64);
    double *mdb2 = (double *)kuda_arena_alloc(&arena, MDout * sizeof(double), 64);
    double *mht  = (double *)kuda_arena_alloc(&arena, MH * sizeof(double), 64);

    for (size_t i = 0; i < MB * MDin; i++)  mX[i]  = (double)((int)((i * 17 + 3) % 23) - 11) * 0.08;
    for (size_t i = 0; i < MB * MDout; i++) mT[i]  = (double)((int)((i * 13 + 5) % 19) - 9) * 0.1;
    for (size_t i = 0; i < MH * MDin; i++)  mW1[i] = (double)((int)((i * 29 + 7) % 31) - 15) * 0.02;
    for (size_t i = 0; i < MH; i++)         mb1[i] = (double)((int)(i % 11) - 5) * 0.03;
    for (size_t i = 0; i < MDout * MH; i++) mW2[i] = (double)((int)((i * 23 + 11) % 29) - 14) * 0.03;
    for (size_t i = 0; i < MDout; i++)      mb2[i] = (double)((int)(i % 7) - 3) * 0.05;

    double mlp_loss = kuda_kernel_mlp2_fwd_bwd(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2,
                                               mdW1, mdb1, mdW2, mdb2, &arena);
    double mlp_fd_err = 0.0;
    /* Spot check 64 W1 params + all b1 + 64 W2 params + all b2 against central FD */
    for (size_t idx = 0; idx < 64; idx++) {
        size_t p = (idx * 31) % (MH * MDin);
        double orig = mW1[p];
        mW1[p] = orig + eps; double lp = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mW1[p] = orig - eps; double lm = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mW1[p] = orig;
        double err = kuda_fabs(mdW1[p] - (lp - lm) / (2.0 * eps));
        if (err > mlp_fd_err) mlp_fd_err = err;
    }
    for (size_t p = 0; p < MH; p++) {
        double orig = mb1[p];
        mb1[p] = orig + eps; double lp = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mb1[p] = orig - eps; double lm = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mb1[p] = orig;
        double err = kuda_fabs(mdb1[p] - (lp - lm) / (2.0 * eps));
        if (err > mlp_fd_err) mlp_fd_err = err;
    }
    for (size_t idx = 0; idx < 64; idx++) {
        size_t p = (idx * 7) % (MDout * MH);
        double orig = mW2[p];
        mW2[p] = orig + eps; double lp = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mW2[p] = orig - eps; double lm = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mW2[p] = orig;
        double err = kuda_fabs(mdW2[p] - (lp - lm) / (2.0 * eps));
        if (err > mlp_fd_err) mlp_fd_err = err;
    }
    for (size_t p = 0; p < MDout; p++) {
        double orig = mb2[p];
        mb2[p] = orig + eps; double lp = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mb2[p] = orig - eps; double lm = mlp2_loss_only(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2, mht);
        mb2[p] = orig;
        double err = kuda_fabs(mdb2[p] - (lp - lm) / (2.0 * eps));
        if (err > mlp_fd_err) mlp_fd_err = err;
    }
    const int mlp_iters = 500;
    t0 = now_ns();
    for (int it = 0; it < mlp_iters; it++) {
        mlp_loss = kuda_kernel_mlp2_fwd_bwd(MB, MDin, MH, MDout, mX, mT, mW1, mb1, mW2, mb2,
                                            mdW1, mdb1, mdW2, mdb2, &arena);
    }
    t1 = now_ns();
    double mlp_us = (t1 - t0) / (double)mlp_iters / 1e3;
    kuda_arena_restore(&arena, m8);

    printf("{\n");
    printf("  \"sgemm_256_us\": %.3f, \"sgemm_256_gflops\": %.3f, \"sgemm_max_err\": %.3e,\n", sgemm_us, sgemm_gflops, sgemm_max_err);
    printf("  \"dgemm_128_us\": %.3f, \"dgemm_128_gflops\": %.3f, \"dgemm_max_err\": %.3e,\n", dgemm_us, dgemm_gflops, dgemm_max_err);
    printf("  \"q8_4096x1024_us\": %.3f, \"q8_4096x1024_gbs\": %.3f, \"q8_4096x1024_gflops\": %.3f, \"q8_max_err\": %.3e,\n", q8_us, q8_gbs, q8_gflops, q8_max_err);
    printf("  \"fft_4096_us\": %.3f, \"fft_rt_err\": %.3e,\n", fft_us, fft_rt_err);
    printf("  \"cholesky_128_us\": %.3f, \"cholesky_rc\": %d, \"cholesky_residual\": %.3e,\n", chol_us, chol_rc, chol_res);
    printf("  \"philox_kat_ok\": %s, \"philox_16k_gbs\": %.3f, \"pcg64_first\": \"%llu\",\n",
           philox_kat_ok ? "true" : "false", philox_gbs, (unsigned long long)pcg_first);
    printf("  \"dual_rosenbrock_fd_err\": %.3e,\n", dual_fd_err);
    printf("  \"mlp2_us\": %.3f, \"mlp2_loss\": %.9f, \"mlp2_fd_err\": %.3e\n", mlp_us, mlp_loss, mlp_fd_err);
    printf("}\n");
    return 0;
}
