package gfx3d

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSkinningShader(t *testing.T) {
	for _, mods := range []ShaderModuleFlag{ModSkinning, ModSkinning | ModLighting | ModCinema | ModBaseColorTexture | ModInstancing | ModInstanceColor} {
		prog := DefaultPBRShaderProgram("rig", mods, true)
		b, err := CompileShader(prog, TargetWGSL)
		if err != nil {
			t.Fatal(err)
		}
		frame := b.Layouts[0]
		if !slices.Contains(b.Modules, "skinning") || frame.Std140Size != 144 || !frame.ZeroDriftOK ||
			frame.Offsets["skin_vertex"] != 128 || frame.Offsets["skin_joint"] != 132 || frame.Offsets["skin_count"] != 136 {
			t.Fatalf("wrong skinned layout %+v, modules %v", frame, b.Modules)
		}
		if prog.Uniforms[0].Size != 128 || !slices.Equal(prog.Uniforms[0].Fields, CanonicalUniformSlabSpec().Fields) {
			t.Fatal("compilation changed the source uniform block")
		}
		a := b.Artifacts[TargetWGSL]
		for _, src := range []string{a.Source, a.SpecularMRT.Source} {
			for _, want := range []string{
				"@builtin(vertex_index)", "raw.vertex_index < u_frameuniforms.skin_count",
				"skin_influences[u_frameuniforms.skin_vertex + raw.vertex_index]",
				"any(w > vec4<f32>(0.0))", "pose * vec4<f32>(raw.position, 1.0)",
				"cross(y, z), cross(z, x), cross(x, y)", "(cof * raw.normal) * sign(det)",
				"out.uv = inp.uv",
			} {
				if !strings.Contains(src, want) {
					t.Fatalf("missing %q in shader", want)
				}
			}
			if strings.Count(src, "skin_palette[base + ") != 4 {
				t.Fatal("shader did not blend four local indices")
			}
			if mods&ModInstancing != 0 && strings.Index(src, "let instance_transform") < strings.Index(src, "inp.position =") {
				t.Fatal("instance transform must follow skinning")
			}
			if naga, err := exec.LookPath("naga"); err == nil {
				path := filepath.Join(t.TempDir(), "rig.wgsl")
				if err := os.WriteFile(path, []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(naga, path).CombinedOutput(); err != nil {
					t.Fatalf("naga rejected mod %d: %v\n%s", mods, err, out)
				}
				t.Logf("Naga validated mod %d", mods)
			}
		}
	}
}

func TestSkinningShaderRejectsIncompatibleLayouts(t *testing.T) {
	prog := DefaultPBRShaderProgram("rig", ModSkinning, false)
	for _, target := range []ShaderTarget{TargetGLSL300ES, TargetGLSL450, TargetMSL} {
		if _, err := CompileShader(prog, target); err == nil {
			t.Errorf("accepted skinning for %s", target)
		}
	}
	for _, binding := range []uint32{0, 1, 2} {
		bad := prog
		bad.Uniforms = append(bad.Uniforms, UniformBlockSpec{Name: "Clash", Binding: binding})
		if _, err := CompileShader(bad, TargetWGSL); err == nil {
			t.Errorf("accepted conflicting binding %d", binding)
		}
	}
	prog.Uniforms = prog.Uniforms[1:]
	if _, err := CompileShader(prog, TargetWGSL); err == nil {
		t.Fatal("accepted missing frame block")
	}
}
