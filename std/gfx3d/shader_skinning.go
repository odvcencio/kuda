package gfx3d

import (
	"fmt"
	"slices"
)

// SkinnedFrameSize is the canonical 128-byte frame block plus three u32
// skin offsets/counts and four bytes of tail padding. The extra fields fit
// inside the existing 256-byte dynamic uniform stride.
const SkinnedFrameSize = 144

func skinningUniforms(src []UniformBlockSpec) ([]UniformBlockSpec, error) {
	out := slices.Clone(src)
	frame := CanonicalUniformSlabSpec()
	found := false
	for i, u := range out {
		if u.Group != 0 {
			continue
		}
		switch u.Binding {
		case 0:
			if found || u.Name != frame.Name || u.Size != frame.Size || !slices.Equal(u.Fields, frame.Fields) {
				return nil, fmt.Errorf("skinning requires the canonical frame uniform block")
			}
			found = true
			out[i].Fields = append(frame.Fields,
				UniformField{Name: "skin_vertex", Type: STUint, Offset: 128},
				UniformField{Name: "skin_joint", Type: STUint, Offset: 132},
				UniformField{Name: "skin_count", Type: STUint, Offset: 136})
			out[i].Size = SkinnedFrameSize
		case 1, 2:
			return nil, fmt.Errorf("uniform %s conflicts with skinning binding %d", u.Name, u.Binding)
		}
	}
	if !found {
		return nil, fmt.Errorf("skinning requires the canonical frame uniform block")
	}
	return out, nil
}

// Two packed u16 pairs followed by four f32 weights. The vec2 members
// keep the storage array stride at 24 bytes with no inter-vertex padding.
const skinningBindingsWGSL = `struct SkinInfluence {
  joints: vec2<u32>,
  weights01: vec2<f32>,
  weights23: vec2<f32>,
};
@group(0) @binding(1) var<storage, read> skin_influences: array<SkinInfluence>;
@group(0) @binding(2) var<storage, read> skin_palette: array<mat4x4<f32>>;

`

// Draws use local vertex indices, including indexed draws. Deform in mesh
// space before the ordinary instance and object transforms. An unweighted
// vertex stays in bind pose. For a singular blend retain its input normal.
const skinningVertexWGSL = `  var inp = raw;
  if (raw.vertex_index < u_frameuniforms.skin_count) {
    let v = skin_influences[u_frameuniforms.skin_vertex + raw.vertex_index];
    let w = vec4<f32>(v.weights01, v.weights23);
    if (any(w > vec4<f32>(0.0))) {
      let base = u_frameuniforms.skin_joint;
      let pose = skin_palette[base + (v.joints.x & 65535u)] * w.x
               + skin_palette[base + (v.joints.x >> 16u)] * w.y
               + skin_palette[base + (v.joints.y & 65535u)] * w.z
               + skin_palette[base + (v.joints.y >> 16u)] * w.w;
      inp.position = (pose * vec4<f32>(raw.position, 1.0)).xyz;
      let x = pose[0].xyz;
      let y = pose[1].xyz;
      let z = pose[2].xyz;
      let cof = mat3x3<f32>(cross(y, z), cross(z, x), cross(x, y));
      let det = dot(x, cof[0]);
      if (det != 0.0) {
        inp.normal = (cof * raw.normal) * sign(det);
      }
    }
  }
`
