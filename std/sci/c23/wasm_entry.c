/*
 * wasm_entry.c — Freestanding wasm32 + simd128 export entrypoints for c23/kuda_sci.h.
 * Zero libc, zero WASI, zero host imports (`zig cc --target=wasm32-freestanding -nostdlib -msimd128 -O3`).
 */

#include "kuda_sci.h"

#define WASM_EXPORT(name) __attribute__((export_name(#name)))

/* Static 2 MiB aligned linear-memory arena inside WebAssembly linear memory */
static __attribute__((aligned(64))) uint8_t g_wasm_arena_mem[2u * 1024u * 1024u];
static kuda_arena_t g_wasm_arena;

WASM_EXPORT(kuda_wasm_init)
void kuda_wasm_init(void) {
    kuda_arena_init(&g_wasm_arena, g_wasm_arena_mem, sizeof(g_wasm_arena_mem));
}

WASM_EXPORT(kuda_wasm_arena_ptr)
uintptr_t kuda_wasm_arena_ptr(void) {
    return (uintptr_t)g_wasm_arena_mem;
}

WASM_EXPORT(kuda_wasm_sgemm)
int32_t kuda_wasm_sgemm(uint32_t m, uint32_t n, uint32_t k,
                        float alpha, const float *a, const float *b,
                        float beta, float *c) {
    kuda_arena_init(&g_wasm_arena, g_wasm_arena_mem, sizeof(g_wasm_arena_mem));
    return (int32_t)kuda_sgemm_rm(m, n, k, alpha, a, k, b, n, beta, c, n, &g_wasm_arena);
}

WASM_EXPORT(kuda_wasm_dgemm)
int32_t kuda_wasm_dgemm(uint32_t m, uint32_t n, uint32_t k,
                        double alpha, const double *a, const double *b,
                        double beta, double *c) {
    kuda_arena_init(&g_wasm_arena, g_wasm_arena_mem, sizeof(g_wasm_arena_mem));
    return (int32_t)kuda_dgemm_rm(m, n, k, alpha, a, k, b, n, beta, c, n, &g_wasm_arena);
}

WASM_EXPORT(kuda_wasm_q8_gemv)
void kuda_wasm_q8_gemv(float *y, const int8_t *qs, const float *scales,
                       const float *x, uint32_t rows, uint32_t cols) {
    kuda_q8_0_gemv(y, qs, scales, x, rows, cols);
}

WASM_EXPORT(kuda_wasm_fft_c128)
void kuda_wasm_fft_c128(double *re, double *im,
                        const double *tw_re, const double *tw_im,
                        uint32_t n, uint32_t inverse) {
    kuda_fft_c128_inplace(re, im, tw_re, tw_im, n, inverse != 0);
}

WASM_EXPORT(kuda_wasm_cholesky_solve)
int32_t kuda_wasm_cholesky_solve(double *a, double *b, uint32_t n) {
    int rc = kuda_cholesky_dpotrf_rm(a, n);
    if (rc != 0) return rc;
    kuda_cholesky_dpotrs_rm(a, b, n);
    return 0;
}

WASM_EXPORT(kuda_wasm_philox_fill)
void kuda_wasm_philox_fill(uint32_t *out, uint32_t nblocks,
                           uint32_t c0, uint32_t c1, uint32_t c2, uint32_t c3,
                           uint32_t k0, uint32_t k1) {
    kuda_philox4x32_fill_u32(out, nblocks, c0, c1, c2, c3, k0, k1);
}

WASM_EXPORT(kuda_wasm_dual_rosenbrock)
double kuda_wasm_dual_rosenbrock(const double *x, double *grad, uint32_t n) {
    return kuda_dual_rosenbrock_grad(x, grad, n);
}

WASM_EXPORT(kuda_wasm_mlp2_fwd_bwd)
double kuda_wasm_mlp2_fwd_bwd(uint32_t B, uint32_t Din, uint32_t H, uint32_t Dout,
                              const double *X, const double *target,
                              const double *W1, const double *b1,
                              const double *W2, const double *b2,
                              double *dW1, double *db1, double *dW2, double *db2) {
    kuda_arena_init(&g_wasm_arena, g_wasm_arena_mem, sizeof(g_wasm_arena_mem));
    return kuda_mlp2_fwd_bwd(B, Din, H, Dout, X, target, W1, b1, W2, b2,
                             dW1, db1, dW2, db2, &g_wasm_arena);
}
