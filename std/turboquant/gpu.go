package turboquant

import "fmt"

// EmitADCWGSL emits a portable WebGPU WGSL compute shader performing batched
// TurboQuant prepared-query Asymmetric Distance Computation (ADC) LUT scoring.
func EmitADCWGSL(bits int) string {
	if bits < 1 || bits > 4 {
		bits = 4
	}
	levels := 1 << bits
	mask := levels - 1
	perWord := 32 / bits
	return fmt.Sprintf(`struct Params {
  num_vecs: u32,
  dim: u32,
  words_per_vec: u32,
  _pad: u32,
};

@group(0) @binding(0) var<uniform> params: Params;
@group(0) @binding(1) var<storage, read> packed_codes: array<u32>;
@group(0) @binding(2) var<storage, read> norms: array<f32>;
@group(0) @binding(3) var<storage, read> adc_lut: array<f32>;
@group(0) @binding(4) var<storage, read_write> scores: array<f32>;

@compute @workgroup_size(64)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
  let vec_idx = gid.x;
  if (vec_idx >= params.num_vecs) {
    return;
  }
  let base = vec_idx * params.words_per_vec;
  var acc: f32 = 0.0;
  for (var d: u32 = 0u; d < params.dim; d = d + 1u) {
    let w = packed_codes[base + (d / %du)];
    let shift = (d %% %du) * %du;
    let q_idx = (w >> shift) & %du;
    acc = acc + adc_lut[d * %du + q_idx];
  }
  scores[vec_idx] = acc * norms[vec_idx];
}
`, perWord, perWord, bits, mask, levels)
}

// EmitADCGLSL450 emits a Vulkan GLSL 450 compute shader for TurboQuant ADC scoring
// (compilable via glslangValidator -V and verifiable with spirv-val).
func EmitADCGLSL450(bits int) string {
	if bits < 1 || bits > 4 {
		bits = 4
	}
	levels := 1 << bits
	mask := levels - 1
	perWord := 32 / bits
	return fmt.Sprintf(`#version 450
layout(local_size_x = 64, local_size_y = 1, local_size_z = 1) in;

layout(push_constant) uniform Params {
  uint num_vecs;
  uint dim;
  uint words_per_vec;
  uint _pad;
} params;

layout(std430, binding = 0) readonly buffer PackedCodes {
  uint packed_codes[];
};

layout(std430, binding = 1) readonly buffer Norms {
  float norms[];
};

layout(std430, binding = 2) readonly buffer ADCLut {
  float adc_lut[];
};

layout(std430, binding = 3) writeonly buffer Scores {
  float scores[];
};

void main() {
  uint vec_idx = gl_GlobalInvocationID.x;
  if (vec_idx >= params.num_vecs) {
    return;
  }
  uint base = vec_idx * params.words_per_vec;
  float acc = 0.0;
  for (uint d = 0u; d < params.dim; d++) {
    uint w = packed_codes[base + (d / %du)];
    uint shift = (d %% %du) * %du;
    uint q_idx = (w >> shift) & %du;
    acc += adc_lut[d * %du + q_idx];
  }
  scores[vec_idx] = acc * norms[vec_idx];
}
`, perWord, perWord, bits, mask, levels)
}

// EmitADCMSL emits an Apple Metal Shading Language (MSL) compute kernel for
// unified-memory TurboQuant prepared-query ADC scoring.
func EmitADCMSL(bits int) string {
	if bits < 1 || bits > 4 {
		bits = 4
	}
	levels := 1 << bits
	mask := levels - 1
	perWord := 32 / bits
	return fmt.Sprintf(`#include <metal_stdlib>
using namespace metal;

struct Params {
    uint num_vecs;
    uint dim;
    uint words_per_vec;
    uint _pad;
};

kernel void tq_adc_score(
    constant Params& params [[buffer(0)]],
    device const uint* packed_codes [[buffer(1)]],
    device const float* norms [[buffer(2)]],
    device const float* adc_lut [[buffer(3)]],
    device float* scores [[buffer(4)]],
    uint vec_idx [[thread_position_in_grid]]) {
    if (vec_idx >= params.num_vecs) {
        return;
    }
    const uint base = vec_idx * params.words_per_vec;
    float acc = 0.0f;
    for (uint d = 0u; d < params.dim; ++d) {
        const uint w = packed_codes[base + (d / %du)];
        const uint shift = (d %% %du) * %du;
        const uint q_idx = (w >> shift) & %du;
        acc += adc_lut[d * %du + q_idx];
    }
    scores[vec_idx] = acc * norms[vec_idx];
}
`, perWord, perWord, bits, mask, levels)
}
