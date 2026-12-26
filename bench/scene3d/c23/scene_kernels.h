#ifndef GOSX_SCENE_KERNELS_H
#define GOSX_SCENE_KERNELS_H

#include <stdint.h>
#include <stddef.h>

#define SCENE_NUM_INSTANCES 16384u
#define SCENE_NUM_BVH_NODES 32768u /* 1..16383 interior, 16384..32767 leaves */
#define SCENE_VIS_WORDS     512u   /* 16384 / 32 */
#define SCENE_NUM_RIGS      256u
#define SCENE_BONES_PER_RIG 64u
#define SCENE_NUM_JOINTS    16384u /* 256 * 64 */
#define SCENE_NUM_MATERIALS 64u
#define SCENE_UNIFORM_FLOATS 32u   /* 128-byte per-draw uniform slab */

#if defined(__wasm32__)
#define GOSX_EXPORT(name) __attribute__((export_name(#name), visibility("default")))
#else
#define GOSX_EXPORT(name)
#endif

typedef struct {
    uint32_t visible_count;
    uint32_t pipeline_switches;
    uint32_t material_switches;
    uint32_t pad0;
    float    world_min[4];
    float    world_max[4];
} SceneFrameStats;

GOSX_EXPORT(scene_init)           void     scene_init(uint32_t seed);
GOSX_EXPORT(kernel1_bvh_cull)     uint32_t kernel1_bvh_cull(uint32_t frame_idx);
GOSX_EXPORT(kernel2_skeletal_skin) void    kernel2_skeletal_skin(uint32_t frame_idx);
GOSX_EXPORT(kernel3_draw_sort_pack) uint32_t kernel3_draw_sort_pack(uint32_t frame_idx);
GOSX_EXPORT(scene_step_frame)     uint32_t scene_step_frame(uint32_t frame_idx);

/* Zero-copy linear-memory buffer pointers / byte offsets for WebGPU host uploads */
GOSX_EXPORT(scene_ptr_stats)         const SceneFrameStats *scene_ptr_stats(void);
GOSX_EXPORT(scene_ptr_bvh_nodes)     const float    *scene_ptr_bvh_nodes(void);
GOSX_EXPORT(scene_ptr_vis_bits)      const uint32_t *scene_ptr_vis_bits(void);
GOSX_EXPORT(scene_ptr_visible_ids)   const uint32_t *scene_ptr_visible_ids(void);
GOSX_EXPORT(scene_ptr_skin_mats)     const float    *scene_ptr_skin_mats(void);
GOSX_EXPORT(scene_ptr_normal_mats)   const float    *scene_ptr_normal_mats(void);
GOSX_EXPORT(scene_ptr_uniform_arena) const float    *scene_ptr_uniform_arena(void);
GOSX_EXPORT(scene_ptr_draw_cmds)     const uint32_t *scene_ptr_draw_cmds(void);

#endif /* GOSX_SCENE_KERNELS_H */
