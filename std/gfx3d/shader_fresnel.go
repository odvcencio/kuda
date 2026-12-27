package gfx3d

import (
	"fmt"
	"slices"
)

// Frame and material extensions fit in their existing dynamic strides.
// Apply them after skinning so the skin indices stay at fixed offsets.
func fresnelUniforms(src []UniformBlockSpec, skinned bool) ([]UniformBlockSpec, error) {
	out := slices.Clone(src)
	frame, material := CanonicalUniformSlabSpec(), CanonicalMaterialPBRSpec()
	var foundFrame, foundMaterial bool
	for i, b := range out {
		if b.Binding != 0 {
			continue
		}
		switch b.Group {
		case 0:
			// skinningUniforms has already checked and extended the frame.
			if foundFrame || !skinned && (b.Name != frame.Name || b.Size != frame.Size || !slices.Equal(b.Fields, frame.Fields)) {
				return nil, fmt.Errorf("Fresnel requires the canonical frame uniform block")
			}
			foundFrame = true
			out[i].Fields = append(slices.Clip(b.Fields),
				UniformField{Name: "world_matrix", Type: STMat4f, Offset: b.Size},
				UniformField{Name: "eye_position", Type: STVec4f, Offset: b.Size + 64})
			out[i].Size += 80
		case 1:
			if foundMaterial || b.Name != material.Name || b.Size != material.Size || !slices.Equal(b.Fields, material.Fields) {
				return nil, fmt.Errorf("Fresnel requires the canonical material uniform block")
			}
			foundMaterial = true
			out[i].Fields = append(material.Fields,
				UniformField{Name: "fresnel_face", Type: STVec4f, Offset: 64},
				UniformField{Name: "fresnel_rim", Type: STVec4f, Offset: 80},
				UniformField{Name: "glint_color", Type: STVec4f, Offset: 96},
				UniformField{Name: "glint_light", Type: STVec4f, Offset: 112},
				UniformField{Name: "fresnel_power", Type: STFloat, Offset: 128})
			out[i].Size = 144
		}
	}
	if !foundFrame || !foundMaterial {
		return nil, fmt.Errorf("Fresnel requires frame and material uniform blocks")
	}
	return out, nil
}

const fresnelUnitWGSL = `fn kd_unit(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
  let d = dot(v, v);
  if (d > 1e-20) {
    return v * inverseSqrt(d);
  }
  return fallback;
}

`

// Interpolate the unnormalized eye vector. Renormalizing at the fragment
// avoids a view-angle error on large triangles. Both sides face the eye.
const fresnelFragmentWGSL = `  var n_view = kd_unit(inp.world_normal, vec3<f32>(0.0, 1.0, 0.0));
  var glint = vec4<f32>(0.0);
  if (u_materialuniforms.fresnel_power > 0.0) {
    let v = kd_unit(inp.eye_vector, vec3<f32>(0.0, 0.0, 1.0));
    let ndv = dot(n_view, v);
    if (ndv < 0.0) {
      n_view = -n_view;
    }
    let f = pow(1.0 - min(abs(ndv), 1.0), u_materialuniforms.fresnel_power);
    let layer = mix(u_materialuniforms.fresnel_face, u_materialuniforms.fresnel_rim, f);
    let light = u_materialuniforms.glint_light;
    if (light.w > 0.0) {
      let h = kd_unit(v + light.xyz, vec3<f32>(0.0));
      let catch_light = 0.35 + 0.65 * clamp(dot(n_view, light.xyz), 0.0, 1.0);
      glint = u_materialuniforms.glint_color * (pow(clamp(dot(n_view, h), 0.0, 1.0), light.w) * catch_light);
    }
    surface_color *= vec4<f32>(layer.rgb, min(1.0, layer.a + glint.a));
  }
`
