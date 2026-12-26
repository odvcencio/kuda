/*
 * scene_kernels.c — Unified zero-GC C23 3D frame kernels for GoSX scene3d.
 *
 * Compiles identically without #ifdef divergence across hot loops to:
 *   - Target B: Freestanding wasm32 + simd128 (zero libc, zero WASI, zero TinyGo)
 *   - Target C: Native desktop x86-64 via `ftlc -std=gnu23 -O3 -march=native --facts`
 *
 * Modeled on GoSX client/runtime/scene3d/{gpu-bvh-wgpu.ts,bvh-refit.ts,animation.ts,webgpu-passes.ts,webgpu.ts}
 * and client/js/bootstrap-src/{11-scene-math.ts,15-scene-draw-plan.ts}:
 *   - Kernel 1: Dynamic AABB update + 32,767-node BVH hierarchy refit + 6-plane Gribb-Hartmann
 *               frustum culling bitset (512 x u32) + visible draw list compaction (16,384 instances).
 *   - Kernel 2: 256 rigs x 64 bones = 16,384 animated local TRS -> parent-child hierarchy mat4x4
 *               -> inverse-bind skinning mat4x4 + 3x4 affine cofactor normal matrix packs.
 *   - Kernel 3: 64-bit pipeline/material/depth draw-key construction, linear-arena 8-pass LSD
 *               radix sort, and 128-byte aligned per-draw uniform arena slab packing.
 */

#include "scene_kernels.h"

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

/* -------------------------------------------------------------------------
 * Static Linear-Memory Frame Arena (64-byte cacheline / SIMD aligned, zero malloc)
 * ------------------------------------------------------------------------- */
typedef struct {
    /* Frame output summary */
    SceneFrameStats stats;

    /* Material table (64 materials) */
    float mat_roughness[SCENE_NUM_MATERIALS];
    float mat_metalness[SCENE_NUM_MATERIALS];
    float mat_opacity[SCENE_NUM_MATERIALS];

    /* Instance authored scene state (SoA for SIMD lane efficiency) */
    float    inst_base_x[SCENE_NUM_INSTANCES];
    float    inst_base_y[SCENE_NUM_INSTANCES];
    float    inst_base_z[SCENE_NUM_INSTANCES];
    float    inst_half_x[SCENE_NUM_INSTANCES];
    float    inst_half_y[SCENE_NUM_INSTANCES];
    float    inst_half_z[SCENE_NUM_INSTANCES];
    float    inst_inv_hx[SCENE_NUM_INSTANCES];
    float    inst_inv_hy[SCENE_NUM_INSTANCES];
    float    inst_inv_hz[SCENE_NUM_INSTANCES];
    float    inst_phase[SCENE_NUM_INSTANCES];
    uint8_t  inst_pass[SCENE_NUM_INSTANCES];
    uint8_t  inst_pipeline[SCENE_NUM_INSTANCES];
    uint8_t  inst_material[SCENE_NUM_INSTANCES];
    uint16_t inst_mesh[SCENE_NUM_INSTANCES];

    /* Per-frame dynamic instance state */
    float    cur_cx[SCENE_NUM_INSTANCES];
    float    cur_cy[SCENE_NUM_INSTANCES];
    float    cur_cz[SCENE_NUM_INSTANCES];
    float    cur_osc[SCENE_NUM_INSTANCES];
    float    leaf_min_x[SCENE_NUM_INSTANCES];
    float    leaf_min_y[SCENE_NUM_INSTANCES];
    float    leaf_min_z[SCENE_NUM_INSTANCES];
    float    leaf_max_x[SCENE_NUM_INSTANCES];
    float    leaf_max_y[SCENE_NUM_INSTANCES];
    float    leaf_max_z[SCENE_NUM_INSTANCES];
    float    frustum_min_d[SCENE_NUM_INSTANCES];
    float    inst_depth[SCENE_NUM_INSTANCES];

    /* Kernel 1 GPU-ready outputs: 32,768 x 32B BVHNode (8 floats each), 512-word bitset, compacted IDs */
    __attribute__((aligned(16))) float bvh_nodes[SCENE_NUM_BVH_NODES * 8u];
    uint32_t vis_bits[SCENE_VIS_WORDS];
    uint32_t visible_ids[SCENE_NUM_INSTANCES];

    /* Kernel 2 skeletal hierarchy & skinning inputs (256 rigs x 64 bones = 16,384 joints) */
    int32_t  bone_parent[SCENE_BONES_PER_RIG];
    float    joint_rest_tx[SCENE_NUM_JOINTS];
    float    joint_rest_ty[SCENE_NUM_JOINTS];
    float    joint_rest_tz[SCENE_NUM_JOINTS];
    float    joint_freq[SCENE_NUM_JOINTS];
    float    joint_phase[SCENE_NUM_JOINTS];
    __attribute__((aligned(32))) float rig_roots[SCENE_NUM_RIGS * 16u];
    __attribute__((aligned(32))) float inv_bind_mats[SCENE_NUM_JOINTS * 16u];
    __attribute__((aligned(32))) float local_mats[SCENE_NUM_JOINTS * 16u];
    __attribute__((aligned(32))) float world_scratch[SCENE_BONES_PER_RIG * 16u];

    /* Kernel 2 GPU-ready outputs: 16,384 x 64B skin mat4x4 + 16,384 x 48B cofactor normal 3x4 */
    __attribute__((aligned(32))) float skin_mats[SCENE_NUM_JOINTS * 16u];
    __attribute__((aligned(32))) float normal_mats[SCENE_NUM_JOINTS * 12u];

    /* Kernel 3 linear-arena radix sort scratch + GPU-ready 128B uniform arena + 16B draw commands */
    uint64_t sort_keys_a[SCENE_NUM_INSTANCES];
    uint64_t sort_keys_b[SCENE_NUM_INSTANCES];
    __attribute__((aligned(16))) float uniform_arena[SCENE_NUM_INSTANCES * SCENE_UNIFORM_FLOATS];
    __attribute__((aligned(16))) uint32_t draw_cmds[SCENE_NUM_INSTANCES * 4u];
} SceneArena;

static __attribute__((aligned(64))) SceneArena g_arena;

/* -------------------------------------------------------------------------
 * Freestanding deterministic f32 math & PRNG (zero libm, bit-identical init)
 * ------------------------------------------------------------------------- */
static inline uint32_t rng_next(uint32_t *state) {
    uint32_t x = *state;
    x ^= x << 13;
    x ^= x >> 17;
    x ^= x << 5;
    *state = x;
    return x;
}

static inline float rng_f32(uint32_t *state) {
    return (float)(rng_next(state) >> 8) * (1.0f / 16777216.0f);
}

static inline float gosx_absf(float x) {
    return x < 0.0f ? -x : x;
}

static inline float gosx_sqrtf(float x) {
    return __builtin_sqrtf(x);
}

/* 7th-order minimax f32 sine after exact range reduction to [-pi/2, pi/2] */
static inline float gosx_sinf(float x) {
    const float INV_TWO_PI = 0.159154943f;
    const float TWO_PI     = 6.28318531f;
    const float PI         = 3.14159265f;
    const float HALF_PI    = 1.57079633f;
    int32_t q = (int32_t)(x * INV_TWO_PI);
    float r = x - (float)q * TWO_PI;
    if (r > PI)  r -= TWO_PI;
    if (r < -PI) r += TWO_PI;
    if (r > HALF_PI)       r = PI - r;
    else if (r < -HALF_PI) r = -PI - r;
    float r2 = r * r;
    return r * (1.0f + r2 * (-0.166666567f + r2 * (0.008333025f - r2 * 0.000198074f)));
}

static inline float gosx_cosf(float x) {
    return gosx_sinf(x + 1.57079633f);
}

/* Column-major 4x4 matrix multiply using 4-wide f32x4 SIMD columns (11-scene-math.ts:372) */
static inline void mat4_mul_simd(float * restrict out, const float * restrict a, const float * restrict b) {
    f32x4 a0 = *(const f32x4 *)(a + 0);
    f32x4 a1 = *(const f32x4 *)(a + 4);
    f32x4 a2 = *(const f32x4 *)(a + 8);
    f32x4 a3 = *(const f32x4 *)(a + 12);

    f32x4 c0 = (a0 * b[0] + a1 * b[1]) + (a2 * b[2] + a3 * b[3]);
    f32x4 c1 = (a0 * b[4] + a1 * b[5]) + (a2 * b[6] + a3 * b[7]);
    f32x4 c2 = (a0 * b[8] + a1 * b[9]) + (a2 * b[10] + a3 * b[11]);
    f32x4 c3 = (a0 * b[12] + a1 * b[13]) + (a2 * b[14] + a3 * b[15]);

    *(f32x4 *)(out + 0)  = c0;
    *(f32x4 *)(out + 4)  = c1;
    *(f32x4 *)(out + 8)  = c2;
    *(f32x4 *)(out + 12) = c3;
}

/* -------------------------------------------------------------------------
 * Scene Initialization (Deterministic Spatial LBVH Leaves + 64-Bone Rigs)
 * ------------------------------------------------------------------------- */
void scene_init(uint32_t seed) {
    uint32_t rng = seed ? seed : 0x474F5358u;

    /* 1. Initialize 64 PBR materials */
    for (uint32_t m = 0; m < SCENE_NUM_MATERIALS; m++) {
        float rf = rng_f32(&rng);
        float mf = rng_f32(&rng);
        float of = rng_f32(&rng);
        g_arena.mat_roughness[m] = 0.08f + 0.88f * rf;
        g_arena.mat_metalness[m] = (m & 3u) == 0u ? (0.7f + 0.3f * mf) : (0.05f * mf);
        g_arena.mat_opacity[m]   = (m >= 52u) ? (0.35f + 0.55f * of) : 1.0f;
    }

    /* 2. Initialize 16,384 spatially ordered dynamic instances (32 x 16 x 32 Morton-like cells) */
    for (uint32_t i = 0; i < SCENE_NUM_INSTANCES; i++) {
        uint32_t gx = i & 31u;
        uint32_t gy = (i >> 5) & 15u;
        uint32_t gz = (i >> 9) & 31u;
        float jx = rng_f32(&rng) - 0.5f;
        float jy = rng_f32(&rng) - 0.5f;
        float jz = rng_f32(&rng) - 0.5f;

        g_arena.inst_base_x[i] = ((float)gx - 15.5f) * 6.0f + jx * 3.5f;
        g_arena.inst_base_y[i] = ((float)gy - 7.5f)  * 4.0f + jy * 2.5f;
        g_arena.inst_base_z[i] = ((float)gz - 15.5f) * 6.0f + jz * 3.5f;

        float hx = 0.45f + rng_f32(&rng) * 1.35f;
        float hy = 0.45f + rng_f32(&rng) * 1.65f;
        float hz = 0.45f + rng_f32(&rng) * 1.35f;
        g_arena.inst_half_x[i] = hx;
        g_arena.inst_half_y[i] = hy;
        g_arena.inst_half_z[i] = hz;
        g_arena.inst_inv_hx[i] = 1.0f / hx;
        g_arena.inst_inv_hy[i] = 1.0f / hy;
        g_arena.inst_inv_hz[i] = 1.0f / hz;
        g_arena.inst_phase[i]  = rng_f32(&rng);

        uint32_t mat = rng_next(&rng) & 63u;
        uint32_t pipe = (mat >> 3) & 7u;
        uint8_t pass = 0u;
        if (mat >= 58u) pass = 2u;      /* additive */
        else if (mat >= 52u) pass = 1u; /* alpha */
        g_arena.inst_material[i] = (uint8_t)mat;
        g_arena.inst_pipeline[i] = (uint8_t)pipe;
        g_arena.inst_pass[i]     = pass;
        g_arena.inst_mesh[i]     = (uint16_t)(rng_next(&rng) & 255u);
    }

    /* Zero BVH root slot 0 */
    for (uint32_t k = 0; k < 8u; k++) {
        g_arena.bvh_nodes[k] = 0.0f;
    }

    /* 3. Build realistic 64-bone character rig parent hierarchy (parent[b] < b) */
    g_arena.bone_parent[0] = -1; /* Pelvis root */
    for (uint32_t b = 1; b <= 5; b++)  g_arena.bone_parent[b] = (int32_t)(b - 1); /* Spine 1..5 */
    g_arena.bone_parent[6] = 5;  /* Neck */
    g_arena.bone_parent[7] = 6;  /* Head */
    g_arena.bone_parent[8] = 7;  /* Jaw */
    g_arena.bone_parent[9] = 7;  /* Left eye */
    g_arena.bone_parent[10] = 7; /* Right eye */
    g_arena.bone_parent[11] = 7; /* Helmet/crest */
    /* Left arm + 5 x 3-joint fingers (12..31) + twist bones (32..33) */
    g_arena.bone_parent[12] = 5;  /* L clavicle */
    g_arena.bone_parent[13] = 12; /* L upper arm */
    g_arena.bone_parent[14] = 13; /* L forearm */
    g_arena.bone_parent[15] = 14; /* L hand */
    for (uint32_t f = 0; f < 5; f++) {
        uint32_t base = 16u + f * 3u;
        g_arena.bone_parent[base]     = 15;
        g_arena.bone_parent[base + 1] = (int32_t)base;
        g_arena.bone_parent[base + 2] = (int32_t)(base + 1);
    }
    g_arena.bone_parent[31] = 13; /* L upper-arm twist */
    g_arena.bone_parent[32] = 14; /* L forearm twist */
    g_arena.bone_parent[33] = 4;  /* Cape root */
    /* Right arm + 5 x 3-joint fingers (34..53) + twist bones (54..55) */
    g_arena.bone_parent[34] = 5;  /* R clavicle */
    g_arena.bone_parent[35] = 34; /* R upper arm */
    g_arena.bone_parent[36] = 35; /* R forearm */
    g_arena.bone_parent[37] = 36; /* R hand */
    for (uint32_t f = 0; f < 5; f++) {
        uint32_t base = 38u + f * 3u;
        g_arena.bone_parent[base]     = 37;
        g_arena.bone_parent[base + 1] = (int32_t)base;
        g_arena.bone_parent[base + 2] = (int32_t)(base + 1);
    }
    g_arena.bone_parent[53] = 35; /* R upper-arm twist */
    g_arena.bone_parent[54] = 36; /* R forearm twist */
    g_arena.bone_parent[55] = 33; /* Cape tail */
    /* Left leg (56..59) and Right leg (60..63) */
    g_arena.bone_parent[56] = 0;  g_arena.bone_parent[57] = 56; g_arena.bone_parent[58] = 57; g_arena.bone_parent[59] = 58;
    g_arena.bone_parent[60] = 0;  g_arena.bone_parent[61] = 60; g_arena.bone_parent[62] = 61; g_arena.bone_parent[63] = 62;

    /* 4. Initialize 256 rig root matrices & 16,384 joint rest transforms + inverse-bind matrices */
    for (uint32_t r = 0; r < SCENE_NUM_RIGS; r++) {
        float *root = g_arena.rig_roots + r * 16u;
        for (uint32_t k = 0; k < 16u; k++) root[k] = 0.0f;
        root[0] = 1.0f; root[5] = 1.0f; root[10] = 1.0f; root[15] = 1.0f;
        root[12] = ((float)(r & 15u) - 7.5f) * 4.0f;
        root[13] = 0.0f;
        root[14] = ((float)(r >> 4) - 7.5f) * 4.0f;

        float rest_wx[SCENE_BONES_PER_RIG];
        float rest_wy[SCENE_BONES_PER_RIG];
        float rest_wz[SCENE_BONES_PER_RIG];

        for (uint32_t b = 0; b < SCENE_BONES_PER_RIG; b++) {
            uint32_t j = r * SCENE_BONES_PER_RIG + b;
            float lx = (rng_f32(&rng) - 0.5f) * 0.30f;
            float ly = 0.12f + rng_f32(&rng) * 0.22f;
            float lz = (rng_f32(&rng) - 0.5f) * 0.20f;
            g_arena.joint_rest_tx[j] = lx;
            g_arena.joint_rest_ty[j] = ly;
            g_arena.joint_rest_tz[j] = lz;
            g_arena.joint_freq[j]    = 0.8f + rng_f32(&rng) * 2.4f;
            g_arena.joint_phase[j]   = rng_f32(&rng) * 6.28318531f;

            int32_t p = g_arena.bone_parent[b];
            if (p < 0) {
                rest_wx[b] = root[12] + lx;
                rest_wy[b] = root[13] + ly;
                rest_wz[b] = root[14] + lz;
            } else {
                rest_wx[b] = rest_wx[p] + lx;
                rest_wy[b] = rest_wy[p] + ly;
                rest_wz[b] = rest_wz[p] + lz;
            }

            float *ibm = g_arena.inv_bind_mats + j * 16u;
            for (uint32_t k = 0; k < 16u; k++) ibm[k] = 0.0f;
            ibm[0]  = 1.0f;
            ibm[5]  = 1.0f;
            ibm[10] = 1.0f;
            ibm[12] = -rest_wx[b];
            ibm[13] = -rest_wy[b];
            ibm[14] = -rest_wz[b];
            ibm[15] = 1.0f;
        }
    }
}

/* -------------------------------------------------------------------------
 * Kernel 1 Helpers: Camera VP + Gribb-Hartmann Frustum + Vectorized BVH & Cull
 * ------------------------------------------------------------------------- */
static void build_camera_vp_and_planes(uint32_t frame_idx, float * restrict planes, float * restrict abs_planes, float * restrict view_row2) {
    float t = (float)frame_idx * 0.016666668f;
    float angle = t * 0.35f + 0.40f;
    float ex = 84.0f * gosx_cosf(angle);
    float ey = 26.0f + 10.0f * gosx_sinf(t * 0.50f);
    float ez = 84.0f * gosx_sinf(angle);

    /* LookAt(eye -> (0,0,0), up=(0,1,0)), right-handed camera (-Z forward) */
    float fx = -ex, fy = -ey, fz = -ez;
    float flen = 1.0f / gosx_sqrtf(fx * fx + fy * fy + fz * fz);
    fx *= flen; fy *= flen; fz *= flen;

    /* s = normalize(cross(f, up=(0,1,0))) = normalize((-fz, 0, fx)) */
    float sx = -fz, sy = 0.0f, sz = fx;
    float slen = 1.0f / gosx_sqrtf(sx * sx + sz * sz);
    sx *= slen; sz *= slen;

    /* u = cross(s, f) */
    float ux = sy * fz - sz * fy;
    float uy = sz * fx - sx * fz;
    float uz = sx * fy - sy * fx;

    __attribute__((aligned(32))) float view[16];
    view[0] = sx;  view[4] = sy;  view[8]  = sz;  view[12] = -(sx * ex + sy * ey + sz * ez);
    view[1] = ux;  view[5] = uy;  view[9]  = uz;  view[13] = -(ux * ex + uy * ey + uz * ez);
    view[2] = -fx; view[6] = -fy; view[10] = -fz; view[14] =  (fx * ex + fy * ey + fz * ez);
    view[3] = 0.0f; view[7] = 0.0f; view[11] = 0.0f; view[15] = 1.0f;

    view_row2[0] = view[2];
    view_row2[1] = view[6];
    view_row2[2] = view[10];
    view_row2[3] = view[14];

    /* WebGPU [0, 1] clip-depth perspective matrix: fovY = 60 deg (1/tan(30 deg) = 1.7320508f), aspect = 16/9 */
    const float focal = 1.7320508f;
    const float aspect = 1.7777778f;
    const float near_z = 1.0f;
    const float far_z  = 320.0f;
    __attribute__((aligned(32))) float proj[16];
    for (uint32_t k = 0; k < 16u; k++) proj[k] = 0.0f;
    proj[0]  = focal / aspect;
    proj[5]  = focal;
    proj[10] = far_z / (near_z - far_z);
    proj[11] = -1.0f;
    proj[14] = (near_z * far_z) / (near_z - far_z);

    __attribute__((aligned(32))) float vp[16];
    mat4_mul_simd(vp, proj, view);

    /* Gribb-Hartmann frustum extraction (11-scene-math.ts:764, WebGPU [0,1] near = R2) */
    float r0[4] = { vp[0], vp[4], vp[8],  vp[12] };
    float r1[4] = { vp[1], vp[5], vp[9],  vp[13] };
    float r2[4] = { vp[2], vp[6], vp[10], vp[14] };
    float r3[4] = { vp[3], vp[7], vp[11], vp[15] };

    float raw[6][4] = {
        { r3[0] + r0[0], r3[1] + r0[1], r3[2] + r0[2], r3[3] + r0[3] }, /* left */
        { r3[0] - r0[0], r3[1] - r0[1], r3[2] - r0[2], r3[3] - r0[3] }, /* right */
        { r3[0] + r1[0], r3[1] + r1[1], r3[2] + r1[2], r3[3] + r1[3] }, /* bottom */
        { r3[0] - r1[0], r3[1] - r1[1], r3[2] - r1[2], r3[3] - r1[3] }, /* top */
        { r2[0],         r2[1],         r2[2],         r2[3]         }, /* near [0,1] */
        { r3[0] - r2[0], r3[1] - r2[1], r3[2] - r2[2], r3[3] - r2[3] }  /* far */
    };

    for (uint32_t p = 0; p < 6u; p++) {
        float nx = raw[p][0], ny = raw[p][1], nz = raw[p][2], nw = raw[p][3];
        float inv_l = 1.0f / gosx_sqrtf(nx * nx + ny * ny + nz * nz);
        float px = nx * inv_l, py = ny * inv_l, pz = nz * inv_l, pw = nw * inv_l;
        planes[p * 4u + 0] = px;
        planes[p * 4u + 1] = py;
        planes[p * 4u + 2] = pz;
        planes[p * 4u + 3] = pw;
        abs_planes[p * 4u + 0] = gosx_absf(px);
        abs_planes[p * 4u + 1] = gosx_absf(py);
        abs_planes[p * 4u + 2] = gosx_absf(pz);
        abs_planes[p * 4u + 3] = 0.0f;
    }
}

__attribute__((noinline))
static void bvh_update_leaves_soa(
    float * restrict cur_cx, float * restrict cur_cy, float * restrict cur_cz, float * restrict cur_osc,
    float * restrict min_x, float * restrict min_y, float * restrict min_z,
    float * restrict max_x, float * restrict max_y, float * restrict max_z,
    const float * restrict bx, const float * restrict by, const float * restrict bz,
    const float * restrict hx, const float * restrict hy, const float * restrict hz,
    const float * restrict phase,
    float s1, float c1, float s2, float c2, size_t count
) {
    for (size_t i = 0; i < count; i++) {
        float ph = phase[i];
        float oma = 1.0f - ph;
        float osc1 = s1 * ph + c1 * oma;
        float osc2 = s2 * oma - c2 * ph;
        float cx = bx[i] + osc1 * 2.25f;
        float cy = by[i] + osc2 * 1.50f;
        float cz = bz[i] + (osc1 - osc2) * 1.75f;
        float ex = hx[i], ey = hy[i], ez = hz[i];
        cur_cx[i]  = cx;
        cur_cy[i]  = cy;
        cur_cz[i]  = cz;
        cur_osc[i] = osc1;
        min_x[i]   = cx - ex;
        min_y[i]   = cy - ey;
        min_z[i]   = cz - ez;
        max_x[i]   = cx + ex;
        max_y[i]   = cy + ey;
        max_z[i]   = cz + ez;
    }
}

__attribute__((noinline))
static void bvh_refit_hierarchy(float * restrict nodes) {
    /* Pack leaves into 32-byte BVHNode slots [16384..32767] */
    float * restrict leaf_dst = nodes + SCENE_NUM_INSTANCES * 8u;
    for (size_t i = 0; i < SCENE_NUM_INSTANCES; i++) {
        f32x4 lo = { g_arena.leaf_min_x[i], g_arena.leaf_min_y[i], g_arena.leaf_min_z[i], (float)i };
        f32x4 hi = { g_arena.leaf_max_x[i], g_arena.leaf_max_y[i], g_arena.leaf_max_z[i], 1.0f };
        *(f32x4 *)(leaf_dst + i * 8u + 0) = lo;
        *(f32x4 *)(leaf_dst + i * 8u + 4) = hi;
    }

    /* Bottom-up SIMD f32x4 AABB refit across all 16,383 interior BVH nodes */
    for (size_t n = SCENE_NUM_INSTANCES - 1u; n >= 1u; n--) {
        const float *l = nodes + (2u * n) * 8u;
        const float *r = nodes + (2u * n + 1u) * 8u;
        float *dst = nodes + n * 8u;

        f32x4 l_min = *(const f32x4 *)(l + 0);
        f32x4 r_min = *(const f32x4 *)(r + 0);
        f32x4 l_max = *(const f32x4 *)(l + 4);
        f32x4 r_max = *(const f32x4 *)(r + 4);

        *(f32x4 *)(dst + 0) = simd_min4(l_min, r_min);
        *(f32x4 *)(dst + 4) = simd_max4(l_max, r_max);
    }
}

__attribute__((noinline))
static void bvh_frustum_eval_soa(
    float * restrict out_min_d, float * restrict out_depth,
    const float * restrict cx_arr, const float * restrict cy_arr, const float * restrict cz_arr,
    const float * restrict hx_arr, const float * restrict hy_arr, const float * restrict hz_arr,
    const float * restrict planes, const float * restrict abs_planes, const float * restrict view_row2,
    size_t count
) {
    float p0x = planes[0],  p0y = planes[1],  p0z = planes[2],  p0w = planes[3];
    float p1x = planes[4],  p1y = planes[5],  p1z = planes[6],  p1w = planes[7];
    float p2x = planes[8],  p2y = planes[9],  p2z = planes[10], p2w = planes[11];
    float p3x = planes[12], p3y = planes[13], p3z = planes[14], p3w = planes[15];
    float p4x = planes[16], p4y = planes[17], p4z = planes[18], p4w = planes[19];
    float p5x = planes[20], p5y = planes[21], p5z = planes[22], p5w = planes[23];

    float a0x = abs_planes[0],  a0y = abs_planes[1],  a0z = abs_planes[2];
    float a1x = abs_planes[4],  a1y = abs_planes[5],  a1z = abs_planes[6];
    float a2x = abs_planes[8],  a2y = abs_planes[9],  a2z = abs_planes[10];
    float a3x = abs_planes[12], a3y = abs_planes[13], a3z = abs_planes[14];
    float a4x = abs_planes[16], a4y = abs_planes[17], a4z = abs_planes[18];
    float a5x = abs_planes[20], a5y = abs_planes[21], a5z = abs_planes[22];

    float r2x = view_row2[0], r2y = view_row2[1], r2z = view_row2[2], r2w = view_row2[3];

    for (size_t i = 0; i < count; i++) {
        float cx = cx_arr[i], cy = cy_arr[i], cz = cz_arr[i];
        float ex = hx_arr[i], ey = hy_arr[i], ez = hz_arr[i];

        float d0 = (p0x * cx + p0y * cy + p0z * cz + p0w) + (a0x * ex + a0y * ey + a0z * ez);
        float d1 = (p1x * cx + p1y * cy + p1z * cz + p1w) + (a1x * ex + a1y * ey + a1z * ez);
        float d2 = (p2x * cx + p2y * cy + p2z * cz + p2w) + (a2x * ex + a2y * ey + a2z * ez);
        float d3 = (p3x * cx + p3y * cy + p3z * cz + p3w) + (a3x * ex + a3y * ey + a3z * ez);
        float d4 = (p4x * cx + p4y * cy + p4z * cz + p4w) + (a4x * ex + a4y * ey + a4z * ez);
        float d5 = (p5x * cx + p5y * cy + p5z * cz + p5w) + (a5x * ex + a5y * ey + a5z * ez);

        float m01 = d0 < d1 ? d0 : d1;
        float m23 = d2 < d3 ? d2 : d3;
        float m45 = d4 < d5 ? d4 : d5;
        float m03 = m01 < m23 ? m01 : m23;
        out_min_d[i] = m03 < m45 ? m03 : m45;
        out_depth[i] = -(r2x * cx + r2y * cy + r2z * cz + r2w);
    }
}

uint32_t kernel1_bvh_cull(uint32_t frame_idx) {
    float t = (float)frame_idx * 0.016666668f;
    float s1 = gosx_sinf(t * 1.70f);
    float c1 = gosx_cosf(t * 1.70f);
    float s2 = gosx_sinf(t * 2.30f);
    float c2 = gosx_cosf(t * 2.30f);

    float planes[24];
    float abs_planes[24];
    float view_row2[4];
    build_camera_vp_and_planes(frame_idx, planes, abs_planes, view_row2);

    bvh_update_leaves_soa(
        g_arena.cur_cx, g_arena.cur_cy, g_arena.cur_cz, g_arena.cur_osc,
        g_arena.leaf_min_x, g_arena.leaf_min_y, g_arena.leaf_min_z,
        g_arena.leaf_max_x, g_arena.leaf_max_y, g_arena.leaf_max_z,
        g_arena.inst_base_x, g_arena.inst_base_y, g_arena.inst_base_z,
        g_arena.inst_half_x, g_arena.inst_half_y, g_arena.inst_half_z,
        g_arena.inst_phase, s1, c1, s2, c2, SCENE_NUM_INSTANCES
    );

    bvh_refit_hierarchy(g_arena.bvh_nodes);

    /* Record root world bounds from node 1 */
    g_arena.stats.world_min[0] = g_arena.bvh_nodes[8 + 0];
    g_arena.stats.world_min[1] = g_arena.bvh_nodes[8 + 1];
    g_arena.stats.world_min[2] = g_arena.bvh_nodes[8 + 2];
    g_arena.stats.world_min[3] = 0.0f;
    g_arena.stats.world_max[0] = g_arena.bvh_nodes[8 + 4];
    g_arena.stats.world_max[1] = g_arena.bvh_nodes[8 + 5];
    g_arena.stats.world_max[2] = g_arena.bvh_nodes[8 + 6];
    g_arena.stats.world_max[3] = 0.0f;

    bvh_frustum_eval_soa(
        g_arena.frustum_min_d, g_arena.inst_depth,
        g_arena.cur_cx, g_arena.cur_cy, g_arena.cur_cz,
        g_arena.inst_half_x, g_arena.inst_half_y, g_arena.inst_half_z,
        planes, abs_planes, view_row2, SCENE_NUM_INSTANCES
    );

    /* Pack 512-word visibility bitset and compact visible draw IDs */
    uint32_t vis_count = 0u;
    const float * restrict min_d = g_arena.frustum_min_d;
    uint32_t * restrict vis_ids = g_arena.visible_ids;
    for (uint32_t w = 0; w < SCENE_VIS_WORDS; w++) {
        uint32_t base = w * 32u;
        uint32_t mask = 0u;
        for (uint32_t b = 0; b < 32u; b++) {
            uint32_t idx = base + b;
            if (min_d[idx] >= 0.0f) {
                mask |= (1u << b);
                vis_ids[vis_count++] = idx;
            }
        }
        g_arena.vis_bits[w] = mask;
    }

    g_arena.stats.visible_count = vis_count;
    return vis_count;
}

/* -------------------------------------------------------------------------
 * Kernel 2: Skeletal Hierarchy & Mat4 Skinning (256 Rigs x 64 Bones = 16,384 Joints)
 * ------------------------------------------------------------------------- */
__attribute__((noinline))
static void skin_compose_local_trs(
    float * restrict local_mats,
    const float * restrict rest_tx, const float * restrict rest_ty, const float * restrict rest_tz,
    const float * restrict freq, const float * restrict phase,
    float s_anim, float c_anim, size_t joint_count
) {
    for (size_t j = 0; j < joint_count; j++) {
        float ph = phase[j];
        float fr = freq[j];
        /* Smooth algebraic pose oscillation driven by frame harmonic & per-joint phase */
        float wave_a = s_anim * (0.28f * fr) + c_anim * (0.06f * ph - 0.18f);
        float wave_b = c_anim * (0.22f * fr) - s_anim * (0.05f * ph - 0.15f);
        float wave_c = (wave_a - wave_b) * 0.50f;

        float qx = wave_a * 0.35f;
        float qy = wave_b * 0.40f;
        float qz = wave_c * 0.30f;
        float qw = 1.0f;
        float inv_len = 1.0f / gosx_sqrtf(qx * qx + qy * qy + qz * qz + qw * qw);
        qx *= inv_len;
        qy *= inv_len;
        qz *= inv_len;
        qw *= inv_len;

        float sx = 1.0f + wave_a * 0.05f;
        float sy = 1.0f + wave_b * 0.05f;
        float sz = 1.0f - wave_c * 0.05f;

        float tx = rest_tx[j] + wave_a * 0.015f;
        float ty = rest_ty[j] + wave_b * 0.010f;
        float tz = rest_tz[j] + wave_c * 0.015f;

        /* Exact sceneTRSToMat4Into (11-scene-math.ts:458) */
        float x2 = qx + qx, y2 = qy + qy, z2 = qz + qz;
        float xx = qx * x2, xy = qx * y2, xz = qx * z2;
        float yy = qy * y2, yz = qy * z2, zz = qz * z2;
        float wx = qw * x2, wy = qw * y2, wz = qw * z2;

        float * restrict out = local_mats + j * 16u;
        f32x4 col0 = { (1.0f - (yy + zz)) * sx, (xy + wz) * sx,          (xz - wy) * sx,          0.0f };
        f32x4 col1 = { (xy - wz) * sy,          (1.0f - (xx + zz)) * sy, (yz + wx) * sy,          0.0f };
        f32x4 col2 = { (xz + wy) * sz,          (yz - wx) * sz,          (1.0f - (xx + yy)) * sz, 0.0f };
        f32x4 col3 = { tx,                      ty,                      tz,                      1.0f };
        *(f32x4 *)(out + 0)  = col0;
        *(f32x4 *)(out + 4)  = col1;
        *(f32x4 *)(out + 8)  = col2;
        *(f32x4 *)(out + 12) = col3;
    }
}

__attribute__((noinline))
static void skin_hierarchy_and_invbind(void) {
    float * restrict world = g_arena.world_scratch;
    const int32_t * restrict parents = g_arena.bone_parent;

    for (uint32_t r = 0; r < SCENE_NUM_RIGS; r++) {
        uint32_t base_j = r * SCENE_BONES_PER_RIG;
        const float *rig_root = g_arena.rig_roots + r * 16u;
        const float *rig_locals = g_arena.local_mats + base_j * 16u;
        const float *rig_ibms   = g_arena.inv_bind_mats + base_j * 16u;
        float *rig_skins        = g_arena.skin_mats + base_j * 16u;

        /* Root bone 0 */
        mat4_mul_simd(world + 0, rig_root, rig_locals + 0);
        mat4_mul_simd(rig_skins + 0, world + 0, rig_ibms + 0);

        /* Child bones 1..63 in topological parent-first order */
        for (uint32_t b = 1; b < SCENE_BONES_PER_RIG; b++) {
            uint32_t p = (uint32_t)parents[b];
            float *wb = world + b * 16u;
            mat4_mul_simd(wb, world + p * 16u, rig_locals + b * 16u);
            mat4_mul_simd(rig_skins + b * 16u, wb, rig_ibms + b * 16u);
        }
    }
}

static inline f32x4 simd_cross3(f32x4 a, f32x4 b) {
    f32x4 a_yzx = __builtin_shufflevector(a, a, 1, 2, 0, 3);
    f32x4 b_zxy = __builtin_shufflevector(b, b, 2, 0, 1, 3);
    f32x4 a_zxy = __builtin_shufflevector(a, a, 2, 0, 1, 3);
    f32x4 b_yzx = __builtin_shufflevector(b, b, 1, 2, 0, 3);
    return a_yzx * b_zxy - a_zxy * b_yzx;
}

__attribute__((noinline))
static void skin_pack_normal_cofactors(
    float * restrict normal_mats,
    const float * restrict skin_mats,
    size_t joint_count
) {
    /* SIMD f32x4 affine 3x3 cofactor inverse-transpose (11-scene-math.ts:386 / WGSL_AFFINE_NORMAL) */
    for (size_t j = 0; j < joint_count; j++) {
        const float * restrict m = skin_mats + j * 16u;
        f32x4 v0 = *(const f32x4 *)(m + 0);
        f32x4 v1 = *(const f32x4 *)(m + 4);
        f32x4 v2 = *(const f32x4 *)(m + 8);

        f32x4 c0 = simd_cross3(v1, v2);
        f32x4 c1 = simd_cross3(v2, v0);
        f32x4 c2 = simd_cross3(v0, v1);

        f32x4 dp = v0 * c0;
        float det = (dp[0] + dp[1]) + dp[2];
        float inv_det = 1.0f / det;

        f32x4 n0 = c0 * inv_det;
        f32x4 n1 = c1 * inv_det;
        f32x4 n2 = c2 * inv_det;
        n0[3] = det;
        n1[3] = 0.0f;
        n2[3] = 0.0f;

        float * restrict out = normal_mats + j * 12u;
        *(f32x4 *)(out + 0) = n0;
        *(f32x4 *)(out + 4) = n1;
        *(f32x4 *)(out + 8) = n2;
    }
}

void kernel2_skeletal_skin(uint32_t frame_idx) {
    float t = (float)frame_idx * 0.016666668f;
    float s_anim = gosx_sinf(t * 2.10f);
    float c_anim = gosx_cosf(t * 2.10f);

    skin_compose_local_trs(
        g_arena.local_mats,
        g_arena.joint_rest_tx, g_arena.joint_rest_ty, g_arena.joint_rest_tz,
        g_arena.joint_freq, g_arena.joint_phase,
        s_anim, c_anim, SCENE_NUM_JOINTS
    );
    skin_hierarchy_and_invbind();
    skin_pack_normal_cofactors(g_arena.normal_mats, g_arena.skin_mats, SCENE_NUM_JOINTS);
}

/* -------------------------------------------------------------------------
 * Kernel 3: Draw-Plan 64-Bit Key Sort & 128-Byte Uniform Arena Pack
 * ------------------------------------------------------------------------- */
static void radix_sort_u64(uint64_t * restrict keys, uint64_t * restrict tmp, uint32_t n) {
    if (n <= 1u) return;
    uint32_t hist[8][256];
    for (uint32_t p = 0; p < 8u; p++) {
        for (uint32_t b = 0; b < 256u; b++) hist[p][b] = 0u;
    }
    for (uint32_t i = 0; i < n; i++) {
        uint64_t k = keys[i];
        hist[0][(k >>  0) & 0xFFu]++;
        hist[1][(k >>  8) & 0xFFu]++;
        hist[2][(k >> 16) & 0xFFu]++;
        hist[3][(k >> 24) & 0xFFu]++;
        hist[4][(k >> 32) & 0xFFu]++;
        hist[5][(k >> 40) & 0xFFu]++;
        hist[6][(k >> 48) & 0xFFu]++;
        hist[7][(k >> 56) & 0xFFu]++;
    }

    uint64_t *src = keys;
    uint64_t *dst = tmp;
    for (uint32_t pass = 0; pass < 8u; pass++) {
        uint32_t *h = hist[pass];
        /* Skip pass if all keys share identical byte in this position */
        uint32_t trivial = 0u;
        for (uint32_t b = 0; b < 256u; b++) {
            if (h[b] == n) { trivial = 1u; break; }
        }
        if (trivial) continue;

        uint32_t sum = 0u;
        for (uint32_t b = 0; b < 256u; b++) {
            uint32_t c = h[b];
            h[b] = sum;
            sum += c;
        }
        uint32_t shift = pass * 8u;
        for (uint32_t i = 0; i < n; i++) {
            uint64_t k = src[i];
            uint32_t bucket = (uint32_t)((k >> shift) & 0xFFu);
            dst[h[bucket]++] = k;
        }
        uint64_t *swap = src;
        src = dst;
        dst = swap;
    }
    if (src != keys) {
        for (uint32_t i = 0; i < n; i++) keys[i] = src[i];
    }
}

uint32_t kernel3_draw_sort_pack(uint32_t frame_idx) {
    (void)frame_idx;
    uint32_t vis_count = g_arena.stats.visible_count;
    const uint32_t * restrict vis_ids = g_arena.visible_ids;
    uint64_t * restrict keys = g_arena.sort_keys_a;

    /* 1. Build deterministic 64-bit sort keys:
     *    [63:62] pass (0=opaque, 1=alpha, 2=additive)
     *    [61:58] pipeline_id (0..7)
     *    [57:50] material_id (0..63)
     *    [49:26] 24-bit depth_key (front-to-back for opaque, back-to-front for alpha/additive)
     *    [25:14] mesh_id (0..255)
     *    [13:0]  unique instance_id tie-breaker (0..16383)
     */
    for (uint32_t k = 0; k < vis_count; k++) {
        uint32_t id = vis_ids[k];
        float d = g_arena.inst_depth[id];
        if (d < 0.0f) d = 0.0f;
        if (d > 511.0f) d = 511.0f;
        uint32_t qdepth = (uint32_t)(d * 64.0f); /* 1.5cm buckets, 0..32704 */
        uint32_t pass = (uint32_t)g_arena.inst_pass[id];
        uint32_t depth_key = (pass == 0u) ? qdepth : (0xFFFFFFu - qdepth);
        uint64_t key =
            ((uint64_t)pass << 62) |
            ((uint64_t)g_arena.inst_pipeline[id] << 58) |
            ((uint64_t)g_arena.inst_material[id] << 50) |
            ((uint64_t)depth_key << 26) |
            ((uint64_t)g_arena.inst_mesh[id] << 14) |
            (uint64_t)id;
        keys[k] = key;
    }

    /* 2. Linear-arena 64-bit LSD Radix Sort */
    radix_sort_u64(keys, g_arena.sort_keys_b, vis_count);

    /* 3. Pack 128-byte aligned per-draw uniform slabs + 16-byte draw command stream */
    uint32_t pipe_switches = 0u;
    uint32_t mat_switches  = 0u;
    uint32_t prev_pipe     = 0xFFFFFFFFu;
    uint32_t prev_mat      = 0xFFFFFFFFu;

    float * restrict u_arena  = g_arena.uniform_arena;
    uint32_t * restrict dcmds = g_arena.draw_cmds;

    for (uint32_t k = 0; k < vis_count; k++) {
        uint64_t key = keys[k];
        uint32_t id   = (uint32_t)(key & 0x3FFFu);
        uint32_t pass = (uint32_t)((key >> 62) & 0x3u);
        uint32_t pipe = (uint32_t)g_arena.inst_pipeline[id];
        uint32_t mat  = (uint32_t)g_arena.inst_material[id];

        if (pipe != prev_pipe) {
            pipe_switches++;
            prev_pipe = pipe;
            prev_mat  = 0xFFFFFFFFu;
        }
        if (mat != prev_mat) {
            mat_switches++;
            prev_mat = mat;
        }

        /* Algebraic unit-circle rotation from cur_osc[id] */
        float u = g_arena.cur_osc[id] * 0.5f;
        float u2 = u * u;
        float inv_d = 1.0f / (1.0f + u2);
        float c_y = (1.0f - u2) * inv_d;
        float s_y = (2.0f * u) * inv_d;

        float hx = g_arena.inst_half_x[id];
        float hy = g_arena.inst_half_y[id];
        float hz = g_arena.inst_half_z[id];
        float ihx = g_arena.inst_inv_hx[id];
        float ihy = g_arena.inst_inv_hy[id];
        float ihz = g_arena.inst_inv_hz[id];
        float cx = g_arena.cur_cx[id];
        float cy = g_arena.cur_cy[id];
        float cz = g_arena.cur_cz[id];

        float * restrict slab = u_arena + k * SCENE_UNIFORM_FLOATS;
        f32x4 col0 = { c_y * hx,  0.0f, -s_y * hx,  0.0f };
        f32x4 col1 = { 0.0f,      hy,    0.0f,      0.0f };
        f32x4 col2 = { s_y * hz,  0.0f,  c_y * hz,  0.0f };
        f32x4 col3 = { cx,        cy,    cz,        1.0f };
        f32x4 nrm0 = { c_y * ihx, 0.0f, -s_y * ihx, hx * hy * hz };
        f32x4 nrm1 = { 0.0f,      ihy,   0.0f,      0.0f };
        f32x4 nrm2 = { s_y * ihz, 0.0f,  c_y * ihz, 0.0f };
        f32x4 mprm = {
            g_arena.mat_roughness[mat],
            g_arena.mat_metalness[mat],
            g_arena.mat_opacity[mat],
            g_arena.inst_depth[id]
        };

        *(f32x4 *)(slab + 0)  = col0;
        *(f32x4 *)(slab + 4)  = col1;
        *(f32x4 *)(slab + 8)  = col2;
        *(f32x4 *)(slab + 12) = col3;
        *(f32x4 *)(slab + 16) = nrm0;
        *(f32x4 *)(slab + 20) = nrm1;
        *(f32x4 *)(slab + 24) = nrm2;
        *(f32x4 *)(slab + 28) = mprm;

        uint32_t * restrict cmd = dcmds + k * 4u;
        cmd[0] = id;
        cmd[1] = k * 128u;
        cmd[2] = (pipe << 16) | mat;
        cmd[3] = pass;
    }

    g_arena.stats.pipeline_switches = pipe_switches;
    g_arena.stats.material_switches = mat_switches;
    return vis_count;
}

uint32_t scene_step_frame(uint32_t frame_idx) {
    kernel1_bvh_cull(frame_idx);
    kernel2_skeletal_skin(frame_idx);
    return kernel3_draw_sort_pack(frame_idx);
}

/* -------------------------------------------------------------------------
 * Zero-Copy Buffer Accessors for WASM Linear-Memory / Native Verification
 * ------------------------------------------------------------------------- */
const SceneFrameStats *scene_ptr_stats(void)   { return &g_arena.stats; }
const float    *scene_ptr_bvh_nodes(void)      { return g_arena.bvh_nodes; }
const uint32_t *scene_ptr_vis_bits(void)       { return g_arena.vis_bits; }
const uint32_t *scene_ptr_visible_ids(void)    { return g_arena.visible_ids; }
const float    *scene_ptr_skin_mats(void)      { return g_arena.skin_mats; }
const float    *scene_ptr_normal_mats(void)    { return g_arena.normal_mats; }
const float    *scene_ptr_uniform_arena(void)  { return g_arena.uniform_arena; }
const uint32_t *scene_ptr_draw_cmds(void)      { return g_arena.draw_cmds; }
