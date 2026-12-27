package gfx3d

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestORMShader(t *testing.T) {
	const base = ModLighting | ModBaseColorTexture | ModORMTexture
	for _, flags := range []ShaderModuleFlag{base, base | ModCinema | ModSkinning | ModFresnel | ModInstancing | ModInstanceColor} {
		prog := DefaultPBRShaderProgram("orm", flags, true)
		b, err := CompileShader(prog, TargetWGSL)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(b.Modules, "orm_texture") {
			t.Fatal("missing ORM module")
		}
		art := b.Artifacts[TargetWGSL]
		for _, src := range []string{art.Source, art.SpecularMRT.Source} {
			for _, term := range []string{
				"@group(1) @binding(3) var orm_texture: texture_2d<f32>",
				"textureSample(orm_texture, base_color_sampler, inp.uv).rgb",
				"hemi * occlusion + ndl * 0.85",
				"u_materialuniforms.roughness * orm.g, u_materialuniforms.metalness * orm.b, orm.r",
			} {
				if strings.Count(src, term) != 1 {
					t.Fatalf("expected one %q", term)
				}
			}
			if strings.Contains(src, "orm.a") || strings.Count(src, "textureSample(") != 2 {
				t.Fatal("ORM changed opacity or sample count")
			}
			if naga, e := exec.LookPath("naga"); e == nil {
				path := filepath.Join(t.TempDir(), "orm.wgsl")
				if err := os.WriteFile(path, []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(naga, path).CombinedOutput(); err != nil {
					t.Fatalf("naga: %v %s", err, out)
				}
				t.Logf("Naga accepted ORM flags %d", flags)
			}
		}
	}
	for _, flags := range []ShaderModuleFlag{base &^ ModBaseColorTexture, base &^ ModLighting} {
		if _, err := CompileShader(DefaultPBRShaderProgram("orm", flags, false), TargetWGSL); err == nil {
			t.Fatal("missing dependency")
		}
	}
	prog := DefaultPBRShaderProgram("orm", base, false)
	for _, tgt := range []ShaderTarget{TargetGLSL300ES, TargetGLSL450, TargetMSL} {
		if _, err := CompileShader(prog, tgt); err == nil {
			t.Fatal("accepted unsupported target")
		}
	}
	prog.Uniforms[1].Binding = 3
	if _, err := CompileShader(prog, TargetWGSL); err == nil {
		t.Fatal("accepted uniform collision")
	}
}

func TestORMBindingFormats(t *testing.T) {
	p := boundPipeline()
	p.WebGPU.BindGroups[0][3].SampleFormat = GpuFormatRGBA8
	m := boundManifest(t, p)
	if m.webGPUVersion != 4 {
		t.Fatal("sample format missing from layout")
	}
	p.WebGPU.BindGroups[0][3].SampleFormat = GpuFormatRGBA8SRGB
	other := boundManifest(t, p)
	if m.Digest == other.Digest {
		t.Fatal("sample format missing from digest")
	}
	_, err := DecodeAndValidateGPUFrameV2(boundFrame(t, m, 1), m, DeviceLimits{})
	gpuCheck(t, err)
	if _, err := DecodeAndValidateGPUFrameV2(boundFrame(t, other, 1), other, DeviceLimits{}); err == nil || !strings.Contains(err.Error(), "texture layout mismatch") {
		t.Fatalf("accepted linear image in sRGB binding: %v", err)
	}
	for _, binding := range []int{0, 1, 2, 6, 7} {
		p := boundPipeline()
		p.WebGPU.BindGroups[0][binding].SampleFormat = GpuFormatRGBA8
		if p.validateWebGPU() == nil {
			t.Fatalf("accepted sample format on incompatible binding %d", binding)
		}
	}
}

func TestORMUploadFormats(t *testing.T) {
	_, graph := testGraph(t)
	tex := []TextureUploadV2{{gpuBase + 100, 2, 1, 1}, {gpuBase + 101, 2, 1, 1}}
	legacy, err := graph.WithTextureUploads(tex)
	gpuCheck(t, err)
	formats := []uint32{GpuFormatRGBA8SRGB, GpuFormatRGBA8SRGB}
	srgb, err := graph.WithTextureUploadFormats(tex, formats)
	gpuCheck(t, err)
	if !bytes.Equal(srgb.CanonicalBytes(), legacy.CanonicalBytes()) {
		t.Fatal("legacy manifest changed")
	}
	formats[1] = GpuFormatRGBA8
	m, err := graph.WithTextureUploadFormats(tex, formats)
	gpuCheck(t, err)
	formats[1] = GpuFormatRGBA8SRGB
	if m.Digest == legacy.Digest {
		t.Fatal("format not sealed")
	}
	for _, bad := range [][]uint32{{GpuFormatRGBA8}, {GpuFormatRGBA8, GpuFormatBGRA8}, {0, GpuFormatRGBA8}, {GpuFormatDepth24Plus, GpuFormatRGBA8}} {
		if _, err := graph.WithTextureUploadFormats(tex, bad); err == nil {
			t.Fatalf("accepted formats %v", bad)
		}
	}
	for _, format := range []uint32{GpuFormatRGBA8, GpuFormatRGBA8SRGB} {
		var e GPUCommandEncoderV2
		for i, s := range tex {
			desc := s.descriptor()
			if i == 1 {
				desc[4] = format
			}
			e.Record(GpuResTexture, desc[:]...)
			e.Record(GpuOpWriteTexture, s.Handle, 0, 0, 2, 1, 8, 1, e.Bulk(make([]byte, 8)), 8)
		}
		e.Record(GpuOpSubmit)
		buf, err := e.Finalize(m, 1, 1, 0)
		gpuCheck(t, err)
		_, err = DecodeAndValidateGPUFrameV2(buf, m, DefaultDeviceLimits())
		if (err == nil) != (format == GpuFormatRGBA8) {
			t.Fatalf("staged format %d: %v", format, err)
		}
	}
}
