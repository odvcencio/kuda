package gfx3d

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFresnelShader(t *testing.T) {
	for _, mods := range []ShaderModuleFlag{
		ModFresnel, ModFresnel | ModLighting | ModCinema,
		ModFresnel | ModBaseColorTexture | ModInstancing,
		ModFresnel | ModLighting | ModCinema | ModBaseColorTexture | ModSkinning | ModInstancing | ModInstanceColor,
	} {
		prog := DefaultPBRShaderProgram("curved", mods, true)
		bundle, err := CompileShader(prog, TargetWGSL)
		if err != nil {
			t.Fatal(err)
		}
		frame, material := bundle.Layouts[0], bundle.Layouts[1]
		world := uint32(128)
		if mods&ModSkinning != 0 {
			world = 144
			if frame.Offsets["skin_count"] != 136 {
				t.Fatal("skin offsets changed")
			}
		}
		if !slices.Contains(bundle.Modules, "fresnel") || frame.Offsets["world_matrix"] != world || frame.Offsets["eye_position"] != world+64 || frame.Std140Size != world+80 || !frame.ZeroDriftOK || !material.ZeroDriftOK ||
			material.Offsets["fresnel_face"] != 64 || material.Offsets["fresnel_rim"] != 80 || material.Offsets["glint_color"] != 96 ||
			material.Offsets["glint_light"] != 112 || material.Offsets["fresnel_power"] != 128 || material.Std140Size != 144 {
			t.Fatalf("unexpected Fresnel layout %+v %+v", frame, material)
		}
		if !slices.Equal(prog.Uniforms[0].Fields, CanonicalUniformSlabSpec().Fields) || !slices.Equal(prog.Uniforms[1].Fields, CanonicalMaterialPBRSpec().Fields) {
			t.Fatal("changed caller uniforms")
		}
		art := bundle.Artifacts[TargetWGSL]
		for _, src := range []string{art.Source, art.SpecularMRT.Source} {
			for _, word := range []string{
				"kd_unit(inp.eye_vector,", "kd_unit(inp.world_normal,", "pow(1.0 - min(abs(ndv), 1.0), u_materialuniforms.fresnel_power)",
				"mix(u_materialuniforms.fresnel_face, u_materialuniforms.fresnel_rim, f)",
				"min(1.0, layer.a + glint.a)", "rgb = rgb + glint.rgb;", "surface_color.a * u_frameuniforms.material_params.z",
			} {
				if strings.Count(src, word) != 1 {
					t.Fatalf("expected one %q", word)
				}
			}
			if strings.Contains(src, "world_matrix * instance_transform * vec4<f32>(inp.position, 1.0)") != (mods&ModInstancing != 0) ||
				strings.Contains(src, "textureSample(") != (mods&ModBaseColorTexture != 0) ||
				strings.Contains(src, "surface_color.a * u_frameuniforms.material_params.z * inp.instance_color.a") != (mods&ModInstanceColor != 0) {
				t.Fatalf("missing or duplicate modulation for modules %d", mods)
			}
			if naga, err := exec.LookPath("naga"); err == nil {
				path := filepath.Join(t.TempDir(), "curved.wgsl")
				if err := os.WriteFile(path, []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(naga, path).CombinedOutput(); err != nil {
					t.Fatalf("naga rejected modules %d: %v\n%s", mods, err, out)
				}
				t.Logf("Naga accepted modules %d", mods)
			}
		}
	}
}

func TestFresnelInvalidProgram(t *testing.T) {
	prog := DefaultPBRShaderProgram("curved", ModFresnel, false)
	for _, target := range []ShaderTarget{TargetGLSL300ES, TargetGLSL450, TargetMSL} {
		if _, err := CompileShader(prog, target); err == nil {
			t.Fatalf("accepted %s", target)
		}
	}
	for _, u := range [][]UniformBlockSpec{prog.Uniforms[:1], prog.Uniforms[1:], {prog.Uniforms[0], prog.Uniforms[1], prog.Uniforms[1]}, {{Name: "Wrong"}, prog.Uniforms[1]}} {
		bad := prog
		bad.Uniforms = u
		if _, err := CompileShader(bad, TargetWGSL); err == nil {
			t.Fatal("accepted invalid frame/material layout")
		}
	}
}
