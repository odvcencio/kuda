/*
 * native_main.c — Target C (`gosx-native` desktop) benchmark & full-buffer snapshot emitter.
 * Compiled together with scene_kernels.c via `ftlc -std=gnu23 -O3 -march=native --facts`.
 */

#include "scene_kernels.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define NUM_WARMUP_FRAMES 30u
#define NUM_BENCH_FRAMES  500u
#define NUM_KERNEL_FRAMES 200u
#define SCENE_SEED        0x474F5358u

static volatile float    g_sink_f32 = 0.0f;
static volatile uint32_t g_sink_u32 = 0u;

static inline double now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1000.0 + (double)ts.tv_nsec * 1e-6;
}

static int cmp_double(const void *a, const void *b) {
    double da = *(const double *)a;
    double db = *(const double *)b;
    return (da > db) - (da < db);
}

static double percentile_sorted(const double *sorted, size_t n, double p) {
    if (n == 0) return 0.0;
    size_t idx = (size_t)((double)(n - 1) * p + 0.5);
    if (idx >= n) idx = n - 1;
    return sorted[idx];
}

static int write_frame_snapshot(const char *path, uint32_t frame_idx) {
    FILE *fp = fopen(path, "wb");
    if (!fp) return -1;

    const SceneFrameStats *st = scene_ptr_stats();
    uint32_t header[4] = {
        0x534E4150u, /* "PAN S" / SNAP magic */
        frame_idx,
        st->visible_count,
        (st->pipeline_switches << 16) | (st->material_switches & 0xFFFFu)
    };
    uint32_t vis = st->visible_count;

    if (fwrite(header, sizeof(uint32_t), 4, fp) != 4) { fclose(fp); return -1; }
    if (fwrite(st->world_min, sizeof(float), 4, fp) != 4) { fclose(fp); return -1; }
    if (fwrite(st->world_max, sizeof(float), 4, fp) != 4) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_bvh_nodes(), sizeof(float), SCENE_NUM_BVH_NODES * 8u, fp) != SCENE_NUM_BVH_NODES * 8u) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_vis_bits(), sizeof(uint32_t), SCENE_VIS_WORDS, fp) != SCENE_VIS_WORDS) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_visible_ids(), sizeof(uint32_t), vis, fp) != vis) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_skin_mats(), sizeof(float), SCENE_NUM_JOINTS * 16u, fp) != SCENE_NUM_JOINTS * 16u) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_normal_mats(), sizeof(float), SCENE_NUM_JOINTS * 12u, fp) != SCENE_NUM_JOINTS * 12u) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_uniform_arena(), sizeof(float), (size_t)vis * SCENE_UNIFORM_FLOATS, fp) != (size_t)vis * SCENE_UNIFORM_FLOATS) { fclose(fp); return -1; }
    if (fwrite(scene_ptr_draw_cmds(), sizeof(uint32_t), (size_t)vis * 4u, fp) != (size_t)vis * 4u) { fclose(fp); return -1; }

    fclose(fp);
    return 0;
}

/* Mock GPU upload stub matching JS WebGPU queue.writeBuffer stub */
static inline void gpu_upload_stub(uint32_t vis) {
    const float *bvh = scene_ptr_bvh_nodes();
    const float *skn = scene_ptr_skin_mats();
    const float *nrm = scene_ptr_normal_mats();
    const float *uni = scene_ptr_uniform_arena();
    const uint32_t *cmd = scene_ptr_draw_cmds();
    g_sink_f32 += bvh[8] + skn[0] + nrm[0] + (vis ? uni[(vis - 1u) * 32u] : 0.0f);
    g_sink_u32 ^= vis ^ (vis ? cmd[(vis - 1u) * 4u] : 0u);
}

int main(int argc, char **argv) {
    const char *snap0_path   = (argc > 1) ? argv[1] : NULL;
    const char *snap499_path = (argc > 2) ? argv[2] : NULL;

    /* 1. Emit deterministic verification snapshots (if requested) outside timed loop */
    if (snap0_path || snap499_path) {
        scene_init(SCENE_SEED);
        for (uint32_t f = 0; f < NUM_BENCH_FRAMES; f++) {
            scene_step_frame(f);
            if (f == 0u && snap0_path) {
                if (write_frame_snapshot(snap0_path, 0u) != 0) {
                    fprintf(stderr, "Failed writing snapshot %s\n", snap0_path);
                    return 1;
                }
            }
            if (f == (NUM_BENCH_FRAMES - 1u) && snap499_path) {
                if (write_frame_snapshot(snap499_path, f) != 0) {
                    fprintf(stderr, "Failed writing snapshot %s\n", snap499_path);
                    return 1;
                }
            }
        }
    }

    /* 2. Warmup */
    scene_init(SCENE_SEED);
    for (uint32_t f = 0; f < NUM_WARMUP_FRAMES; f++) {
        uint32_t vis = scene_step_frame(f);
        gpu_upload_stub(vis);
    }

    /* 3. Re-init deterministically and run 500 timed frames (0..499) */
    scene_init(SCENE_SEED);
    double frame_ms[NUM_BENCH_FRAMES];
    double sum_ms = 0.0;
    uint64_t total_vis = 0;

    for (uint32_t f = 0; f < NUM_BENCH_FRAMES; f++) {
        double t0 = now_ms();
        uint32_t vis = scene_step_frame(f);
        gpu_upload_stub(vis);
        double dt = now_ms() - t0;
        frame_ms[f] = dt;
        sum_ms += dt;
        total_vis += vis;
    }

    /* 3. Per-kernel breakdown over 200 frames */
    scene_init(SCENE_SEED);
    double k1_ms[NUM_KERNEL_FRAMES];
    double k2_ms[NUM_KERNEL_FRAMES];
    double k3_ms[NUM_KERNEL_FRAMES];
    for (uint32_t f = 0; f < NUM_KERNEL_FRAMES; f++) {
        double a0 = now_ms();
        uint32_t vis = kernel1_bvh_cull(f);
        double a1 = now_ms();
        kernel2_skeletal_skin(f);
        double a2 = now_ms();
        uint32_t vis2 = kernel3_draw_sort_pack(f);
        double a3 = now_ms();
        gpu_upload_stub(vis ^ vis2);
        k1_ms[f] = a1 - a0;
        k2_ms[f] = a2 - a1;
        k3_ms[f] = a3 - a2;
    }

    qsort(frame_ms, NUM_BENCH_FRAMES, sizeof(double), cmp_double);
    qsort(k1_ms, NUM_KERNEL_FRAMES, sizeof(double), cmp_double);
    qsort(k2_ms, NUM_KERNEL_FRAMES, sizeof(double), cmp_double);
    qsort(k3_ms, NUM_KERNEL_FRAMES, sizeof(double), cmp_double);

    printf("{\n");
    printf("  \"target\": \"C23 -> ftlc -std=gnu23 -O3 -march=native\",\n");
    printf("  \"frames\": %u,\n", NUM_BENCH_FRAMES);
    printf("  \"avg_visible\": %.1f,\n", (double)total_vis / (double)NUM_BENCH_FRAMES);
    printf("  \"min_ms\": %.4f,\n", frame_ms[0]);
    printf("  \"p50_ms\": %.4f,\n", percentile_sorted(frame_ms, NUM_BENCH_FRAMES, 0.50));
    printf("  \"p95_ms\": %.4f,\n", percentile_sorted(frame_ms, NUM_BENCH_FRAMES, 0.95));
    printf("  \"p99_ms\": %.4f,\n", percentile_sorted(frame_ms, NUM_BENCH_FRAMES, 0.99));
    printf("  \"max_ms\": %.4f,\n", frame_ms[NUM_BENCH_FRAMES - 1]);
    printf("  \"mean_ms\": %.4f,\n", sum_ms / (double)NUM_BENCH_FRAMES);
    printf("  \"k1_p50_ms\": %.4f,\n", percentile_sorted(k1_ms, NUM_KERNEL_FRAMES, 0.50));
    printf("  \"k2_p50_ms\": %.4f,\n", percentile_sorted(k2_ms, NUM_KERNEL_FRAMES, 0.50));
    printf("  \"k3_p50_ms\": %.4f\n", percentile_sorted(k3_ms, NUM_KERNEL_FRAMES, 0.50));
    printf("}\n");
    return 0;
}
