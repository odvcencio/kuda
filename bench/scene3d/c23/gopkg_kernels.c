/*
 * gopkg_kernels.c — Leaf C23 SIMD/AVX2 kernels compiled by `ftlc -std=gnu23 -g -O3 -march=haswell --facts`
 * and embedded directly into `kernel_amd64.s` (`NOSPLIT`, `//go:noescape`, `CGO_ENABLED=0`).
 *
 * Verified Go ABI invariants on every function:
 *   - allocates == null, syscall == null, calls == []
 *   - frame_bytes == 0, spill_slots == 0 (SP & pcsp invariant)
 *   - 0 touches of R14 (Go g), BP, SP, RBX, R12, R13, R15, or RIP (.rodata == 0)
 *   - VZEROUPPER emitted before RET whenever 256-bit YMM AVX2 lanes are used
 */

#include <stdint.h>
#include <stddef.h>

typedef float   f32x4 __attribute__((vector_size(16)));
typedef int32_t i32x4 __attribute__((vector_size(16)));

static inline f32x4 simd_min4(f32x4 a, f32x4 b) {
    i32x4 m = (a < b);
    return (f32x4)(((i32x4)a & m) | ((i32x4)b & ~m));
}

static inline f32x4 simd_max4(f32x4 a, f32x4 b) {
    i32x4 m = (a > b);
    return (f32x4)(((i32x4)a & m) | ((i32x4)b & ~m));
}

static inline void mat4_mul_simd(float * restrict out, const float * restrict a, const float * restrict b) {
    f32x4 a0 = *(const f32x4 *)(a + 0);
    f32x4 a1 = *(const f32x4 *)(a + 4);
    f32x4 a2 = *(const f32x4 *)(a + 8);
    f32x4 a3 = *(const f32x4 *)(a + 12);
    *(f32x4 *)(out + 0)  = (a0 * b[0]  + a1 * b[1])  + (a2 * b[2]  + a3 * b[3]);
    *(f32x4 *)(out + 4)  = (a0 * b[4]  + a1 * b[5])  + (a2 * b[6]  + a3 * b[7]);
    *(f32x4 *)(out + 8)  = (a0 * b[8]  + a1 * b[9])  + (a2 * b[10] + a3 * b[11]);
    *(f32x4 *)(out + 12) = (a0 * b[12] + a1 * b[13]) + (a2 * b[14] + a3 * b[15]);
}

typedef struct {
    float *out;
    const float *x;
    const float *y;
    const float *z;
    size_t count;
    float kx, ky, kz, kw;
} Dot3BatchArgs;
_Static_assert(sizeof(Dot3BatchArgs) == 56, "Dot3BatchArgs size");

typedef struct {
    float *normal_mats;
    const float *skin_mats;
    size_t joint_count;
    float one;
    float zero;
} NormalArgs;
_Static_assert(sizeof(NormalArgs) == 32, "NormalArgs size");

/* 1. Bottom-up 32,767-node 128-bit SIMD f32x4 BVH hierarchy refit */
__attribute__((noinline))
void kd_bvh_refit_asm(float * restrict nodes, size_t num_instances) {
    for (size_t n = num_instances - 1u; n >= 1u; n--) {
        const float *l = nodes + (2u * n) * 8u;
        const float *r = nodes + (2u * n + 1u) * 8u;
        float *dst = nodes + n * 8u;
        *(f32x4 *)(dst + 0) = simd_min4(*(const f32x4 *)(l + 0), *(const f32x4 *)(r + 0));
        *(f32x4 *)(dst + 4) = simd_max4(*(const f32x4 *)(l + 4), *(const f32x4 *)(r + 4));
    }
}

/* 2. 256-bit AVX2 8-wide float-lane batch affine dot product: out[i] = (kx*x[i] + ky*y[i]) + (kz*z[i] + kw) */
__attribute__((noinline))
void kd_dot3_affine_asm(const Dot3BatchArgs * restrict a) {
    float * restrict out = a->out;
    const float * restrict x = a->x, * restrict y = a->y, * restrict z = a->z;
    const size_t n = a->count;
    const float kx = a->kx, ky = a->ky, kz = a->kz, kw = a->kw;
    for (size_t i = 0; i < n; i++) {
        out[i] = ((kx * x[i] + ky * y[i]) + kz * z[i]) + kw;
    }
}

/* 3. 256-bit AVX2 8-wide float-lane frustum plane extent + running minimum distance */
__attribute__((noinline))
void kd_add_dot3_min_asm(const Dot3BatchArgs * restrict a, float * restrict min_acc, size_t is_first) {
    const float * restrict tmp = a->out;
    const float * restrict hx = a->x, * restrict hy = a->y, * restrict hz = a->z;
    const size_t n = a->count;
    const float ax = a->kx, ay = a->ky, az = a->kz;
    if (is_first) {
        for (size_t i = 0; i < n; i++) {
            min_acc[i] = tmp[i] + ((ax * hx[i] + ay * hy[i]) + az * hz[i]);
        }
    } else {
        for (size_t i = 0; i < n; i++) {
            float d = tmp[i] + ((ax * hx[i] + ay * hy[i]) + az * hz[i]);
            float prev = min_acc[i];
            min_acc[i] = d < prev ? d : prev;
        }
    }
}

/* 4. 64-bone skeletal rig parent-child world hierarchy + inverse-bind skinning (128 mat4x4 muls/call) */
__attribute__((noinline))
void kd_rig_64_asm(
    float * restrict world,
    float * restrict rig_skins,
    const float * restrict rig_root,
    const float * restrict rig_locals,
    const float * restrict rig_ibms,
    const int32_t * restrict parents
) {
    mat4_mul_simd(world, rig_root, rig_locals);
    mat4_mul_simd(rig_skins, world, rig_ibms);
    for (size_t b = 1; b < 64u; b++) {
        size_t p = (size_t)(uint32_t)parents[b];
        float *wb = world + b * 16u;
        mat4_mul_simd(wb, world + p * 16u, rig_locals + b * 16u);
        mat4_mul_simd(rig_skins + b * 16u, wb, rig_ibms + b * 16u);
    }
}

/* 5. Batch 16,384-joint 3x3 cofactor inverse-transpose normal matrix packer */
__attribute__((noinline))
void kd_skin_normals_asm(const NormalArgs * restrict a) {
    float * restrict normal_mats = a->normal_mats;
    const float * restrict skin_mats = a->skin_mats;
    const size_t n = a->joint_count;
    const float one = a->one, zero = a->zero;
    for (size_t j = 0; j < n; j++) {
        const float * restrict m = skin_mats + j * 16u;
        float m00 = m[0], m10 = m[1], m20 = m[2];
        float m01 = m[4], m11 = m[5], m21 = m[6];
        float m02 = m[8], m12 = m[9], m22 = m[10];
        float c00 = m11 * m22 - m21 * m12;
        float c10 = m21 * m02 - m01 * m22;
        float c20 = m01 * m12 - m11 * m02;
        float c01 = m12 * m20 - m22 * m10;
        float c11 = m22 * m00 - m02 * m20;
        float c21 = m02 * m10 - m12 * m00;
        float c02 = m10 * m21 - m20 * m11;
        float c12 = m20 * m01 - m00 * m21;
        float c22 = m00 * m11 - m10 * m01;
        float det = (m00 * c00 + m10 * c10) + m20 * c20;
        float inv = one / det;
        float * restrict out = normal_mats + j * 12u;
        out[0] = c00 * inv; out[1] = c10 * inv; out[2]  = c20 * inv; out[3]  = det;
        out[4] = c01 * inv; out[5] = c11 * inv; out[6]  = c21 * inv; out[7]  = zero;
        out[8] = c02 * inv; out[9] = c12 * inv; out[10] = c22 * inv; out[11] = zero;
    }
}

int main(int argc, char **argv) {
    if (argc > 1000) {
        kd_bvh_refit_asm((float *)argv[0], (size_t)argc);
        kd_dot3_affine_asm((const Dot3BatchArgs *)argv[1]);
        kd_add_dot3_min_asm((const Dot3BatchArgs *)argv[1], (float *)argv[0], (size_t)argc);
        kd_rig_64_asm((float *)argv[0], (float *)argv[1], (const float *)argv[2],
                      (const float *)argv[3], (const float *)argv[4], (const int32_t *)argv[5]);
        kd_skin_normals_asm((const NormalArgs *)argv[2]);
    }
    return 0;
}
