package gfx3d

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestWebGPUBindingLegacyDigests(t *testing.T) {
	p := meshPipeline()
	check := func(version uint32, want string) {
		t.Helper()
		m, err := meshManifest(p)
		gpuCheck(t, err)
		raw := m.CanonicalBytes()
		i := bytes.Index(raw, []byte("KWGP"))
		if version == 0 && i >= 0 || version != 0 && (i < 0 || leGPU.Uint32(raw[i+4:]) != version) {
			t.Fatalf("unexpected KWGP version, want %d", version)
		}
		if got := fmt.Sprintf("%x", m.Digest); got != want {
			t.Errorf("KWGP %d digest %s, want %s", version, got, want)
		}
	}
	check(1, "83316a32f50ab4996ab40403bb68bcc1236c0ff5452abcb2f8bc4322990b86bb")
	p.WebGPU.BindGroups[0] = append(p.WebGPU.BindGroups[0],
		WebGPUBinding{Binding: 1, Kind: GpuBindingView, Visibility: WebGPUFragment},
		WebGPUBinding{Binding: 2, Kind: GpuBindingSampler, Visibility: WebGPUFragment})
	check(1, "a53e8314dd1ed03e951ba00610b025b45699ab34009e59a8af9644d25f3248af")
	p.WebGPU = nil
	check(0, "25fd4f83cbd4ec33753132a8de87b4d5313cc4565536c9a50e3d537da27383bc")
}

// One dispatch samples a shadow, two environment maps and an integer ID,
// then writes a single output texel through an array storage view.
const boundWGSL = `
@group(0) @binding(0) var<uniform> tint: vec4f;
@group(0) @binding(1) var shadow: texture_depth_2d;
@group(0) @binding(2) var cmp: sampler_comparison;
@group(0) @binding(3) var sky: texture_cube<f32>;
@group(0) @binding(4) var linearSampler: sampler;
@group(0) @binding(5) var probes: texture_cube_array<f32>;
@group(0) @binding(6) var ids: texture_2d<u32>;
@group(0) @binding(7) var outputImage: texture_storage_2d_array<rgba8unorm, write>;
@group(0) @binding(8) var nearestSampler: sampler;
@compute @workgroup_size(1) fn shade() {
    let lit = textureSampleCompareLevel(shadow, cmp, vec2f(0.5), 0.5);
    let dir = vec3f(0.0, 1.0, 0.0);
    let light = textureSampleLevel(sky, linearSampler, dir, 0.0);
    let idx = i32(textureLoad(ids, vec2i(0), 0).x & 1u);
    let bounce = textureSampleLevel(probes, nearestSampler, dir, idx, 0.0);
    textureStore(outputImage, vec2i(0), 0, tint * (lit * light + bounce));
}
`

func boundPipeline() PipelineDescriptor {
	return PipelineDescriptor{
		ID: 2, Kind: 1, SampleCount: 1, ComputeEntry: "shade",
		MinBindingSizes: []BindingSize{{0, 0, 16}},
		WebGPU: &WebGPUState{BindGroups: [][]WebGPUBinding{{
			{Binding: 0, Kind: GpuBindingUniform, Visibility: WebGPUCompute, Dynamic: true},
			{Binding: 1, Kind: GpuBindingView, Visibility: WebGPUCompute, SampleType: "depth", ViewDimension: GpuView2D},
			{Binding: 2, Kind: GpuBindingSampler, Visibility: WebGPUCompute, SamplerType: "comparison"},
			{Binding: 3, Kind: GpuBindingView, Visibility: WebGPUCompute, ViewDimension: GpuViewCube, SampleType: "float"},
			{Binding: 4, Kind: GpuBindingSampler, Visibility: WebGPUCompute, SamplerType: "filtering"},
			{Binding: 5, Kind: GpuBindingView, Visibility: WebGPUCompute, ViewDimension: GpuViewCubeArray, SampleType: "unfilterable-float"},
			{Binding: 6, Kind: GpuBindingView, Visibility: WebGPUCompute, SampleType: "uint"},
			{Binding: 7, Kind: GpuBindingView, Visibility: WebGPUCompute, ViewDimension: GpuView2DArray, StorageFormat: GpuFormatRGBA8, StorageAccess: "write-only"},
			{Binding: 8, Kind: GpuBindingSampler, Visibility: WebGPUCompute, SamplerType: "non-filtering"},
		}}},
	}
}

func boundManifest(t *testing.T, p PipelineDescriptor) *GraphManifest {
	t.Helper()
	g := NewFrameGraph("textures")
	gpuCheck(t, g.AddPass(PassDesc{Name: "shade", Kind: PassCompute}))
	cg, err := g.Compile(false)
	gpuCheck(t, err)
	m, err := cg.BuildManifest(ManifestOptions{Shaders: []ApprovedShaderArtifact{{1, sha256.Sum256([]byte(boundWGSL))}}, Pipelines: []PipelineDescriptor{p}})
	gpuCheck(t, err)
	return m
}

func boundFrame(t *testing.T, m *GraphManifest, id uint64) []byte {
	t.Helper()
	var e GPUCommandEncoderV2
	const h = gpuBase
	if id == 1 {
		e.Record(GpuResShader, h+1, 1, e.Bulk([]byte(boundWGSL)), uint32(len(boundWGSL)))
		e.Record(GpuResPipeline, h+2, 1, h+1, 2)
		e.Record(GpuResBuffer, h+3, 512, GpuUsageUniform|GpuUsageCopyDst)
		texture := func(slot, format, usage, dim, layers, mips uint32) {
			e.Record(GpuResTexture, h+slot, 8, 8, layers, format, usage, mips, 1)
			e.Record(GpuResTextureView, h+slot+1, h+slot, dim, format, 0, 1, 0, layers)
		}
		texture(4, GpuFormatDepth32Float, GpuTextureBinding|GpuTextureAttachment, GpuView2D, 1, 1)
		texture(6, GpuFormatRGBA8, GpuTextureBinding, GpuViewCube, 6, 1)
		texture(8, GpuFormatRGBA16Float, GpuTextureBinding, GpuViewCubeArray, 12, 1)
		texture(10, GpuFormatR32Uint, GpuTextureBinding, GpuView2D, 1, 1)
		texture(12, GpuFormatRGBA8, GpuTextureStorage, GpuView2DArray, 2, 2)
		e.Record(GpuResSampler, h+14, 1, 1, 1, 0, 0, 0, CompareLessEqual, 1)
		e.Record(GpuResSampler, h+15, 1, 1, 1, 0, 0, 0, 0, 1)
		e.Record(GpuResSampler, h+16, 0, 0, 0, 0, 0, 0, 0, 1)
		e.Record(GpuResBindGroup, h+17, h+2, 0, 9, e.BulkWords(
			0, GpuBindingUniform, h+3, 0, 16, 1,
			1, GpuBindingView, h+5, 0, 0, 0,
			2, GpuBindingSampler, h+14, 0, 0, 0,
			3, GpuBindingView, h+7, 0, 0, 0,
			4, GpuBindingSampler, h+15, 0, 0, 0,
			5, GpuBindingView, h+9, 0, 0, 0,
			6, GpuBindingView, h+11, 0, 0, 0,
			7, GpuBindingView, h+13, 0, 0, 0,
			8, GpuBindingSampler, h+16, 0, 0, 0))
	}
	e.Record(GpuOpWriteBuffer, h+3, 256, e.BulkWords(0, 0, 0, 0), 16)
	e.Record(GpuOpBeginComputePass, 1)
	e.Record(GpuOpSetPipeline, h+2)
	e.Record(GpuOpSetBindGroup, 0, h+17, 1, e.BulkWords(256))
	e.Record(GpuOpDispatch, 1, 1, 1)
	e.Record(GpuOpEndPass)
	e.Record(GpuOpSubmit)
	b, err := e.Finalize(m, id, 1, 0)
	gpuCheck(t, err)
	return b
}

func TestWebGPUBindingManifest(t *testing.T) {
	p := boundPipeline()
	m := boundManifest(t, p)
	raw := m.CanonicalBytes()
	i := bytes.Index(raw, []byte("KWGP"))
	if i < 0 || leGPU.Uint32(raw[i+4:]) != 2 {
		t.Fatal("missing KWGP 2 extension")
	}
	if got := fmt.Sprintf("%x", m.Digest); got != "3610a8b6a1565b8d3a4dd63211831f64c626fbf75f07a3274d9493220cc8414b" {
		t.Fatalf("KWGP 2 digest %s", got)
	}
	for name, edit := range map[string]func([]WebGPUBinding){
		"dimension": func(g []WebGPUBinding) { g[3].ViewDimension = GpuViewCubeArray },
		"sample":    func(g []WebGPUBinding) { g[3].SampleType = "unfilterable-float" },
		"sampler":   func(g []WebGPUBinding) { g[4].SamplerType = "non-filtering" },
		"storage":   func(g []WebGPUBinding) { g[7].StorageFormat = GpuFormatRGBA16Float },
	} {
		p := boundPipeline()
		sealed := boundManifest(t, p)
		edit(p.WebGPU.BindGroups[0])
		if sealed.Digest == boundManifest(t, p).Digest || sealed.Digest != boundManifest(t, sealed.pipelines[2]).Digest {
			t.Errorf("%s not independently sealed", name)
		}
	}
	for name, edit := range map[string]func([]WebGPUBinding){
		"unknown dimension":      func(g []WebGPUBinding) { g[1].ViewDimension = 5 },
		"unknown sample":         func(g []WebGPUBinding) { g[1].SampleType = "sint" },
		"unknown sampler":        func(g []WebGPUBinding) { g[2].SamplerType = "linear" },
		"sampler on buffer":      func(g []WebGPUBinding) { g[0].SamplerType = "filtering" },
		"view on buffer":         func(g []WebGPUBinding) { g[0].ViewDimension = GpuView2D },
		"sampler on view":        func(g []WebGPUBinding) { g[1].SamplerType = "comparison" },
		"sample on sampler":      func(g []WebGPUBinding) { g[2].SampleType = "depth" },
		"dynamic sampler":        func(g []WebGPUBinding) { g[2].Dynamic = true },
		"storage sample":         func(g []WebGPUBinding) { g[7].SampleType = "float" },
		"storage cube":           func(g []WebGPUBinding) { g[7].ViewDimension = GpuViewCube },
		"storage access missing": func(g []WebGPUBinding) { g[7].StorageAccess = "" },
		"storage format missing": func(g []WebGPUBinding) { g[7].StorageFormat = 0 },
		"read write":             func(g []WebGPUBinding) { g[7].StorageAccess = "read-write" },
		"optional BGRA":          func(g []WebGPUBinding) { g[7].StorageFormat = GpuFormatBGRA8 },
		"sRGB storage":           func(g []WebGPUBinding) { g[7].StorageFormat = GpuFormatRGBA8SRGB },
		"depth storage":          func(g []WebGPUBinding) { g[7].StorageFormat = GpuFormatDepth32Float },
	} {
		p := boundPipeline()
		edit(p.WebGPU.BindGroups[0])
		if err := p.validateWebGPU(); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	render := meshPipeline()
	render.WebGPU.BindGroups[0] = append(render.WebGPU.BindGroups[0], WebGPUBinding{
		Binding: 1, Kind: GpuBindingView, Visibility: WebGPUVertex, StorageFormat: GpuFormatR32Uint, StorageAccess: "write-only",
	})
	if _, err := meshManifest(render); err == nil {
		t.Fatal("accepted writable storage texture in vertex stage")
	}
}

func TestWebGPUBindingFrame(t *testing.T) {
	m := boundManifest(t, boundPipeline())
	b := boundFrame(t, m, 1)
	f, err := DecodeAndValidateGPUFrameV2(b, m, DeviceLimits{})
	gpuCheck(t, err)
	if f.Dispatches != 1 || f.UploadedBytes != 16 || f.GraphDigest != m.Digest {
		t.Fatalf("wrong receipt: %+v", f.FrameReceipt)
	}
	// Mutate valid resources, then reseal the wire CRC. Each mismatch
	// should fail during validation before replay calls a device method.
	at := map[uint32]int{}
	var entries int
	for _, r := range f.Records {
		if r.Opcode < 0x20 {
			at[r.Words[0]-gpuBase] = int(r.Offset) + 8
		}
		if r.Opcode == GpuResBindGroup {
			entries = int(r.Words[4])
		}
	}
	for _, tc := range []struct {
		name   string
		offset int
		word   uint32
	}{
		{"comparison missing", at[14] + 4*7, CompareDisabled},
		{"comparison on filtering", at[15] + 4*7, CompareLess},
		{"linear non-filtering", at[16] + 4*2, GpuFilterLinear},
		{"anisotropy without linear", at[16] + 4*8, 2},
		{"sampled storage", at[6] + 4*5, GpuTextureStorage},
		{"attachment only", at[4] + 4*5, GpuTextureAttachment},
		{"depth sample count", at[4] + 4*7, 4},
		{"sampled dimension", at[9] + 4*2, GpuView2DArray},
		{"storage usage", at[12] + 4*5, GpuTextureBinding},
		{"storage with optional format", at[12] + 4*4, GpuFormatBGRA8},
		{"storage mips", at[13] + 4*5, 2},
		{"uint as depth", entries + 24 + 8, gpuBase + 11},
		{"depth as uint", entries + 6*24 + 8, gpuBase + 5},
		{"dynamic view", entries + 24 + 20, 1},
		{"wrong kind", entries + 2*24 + 4, GpuBindingView},
	} {
		bad := bytes.Clone(b)
		leGPU.PutUint32(bad[tc.offset:], tc.word)
		resealGPU(bad)
		if _, err := DecodeAndValidateGPUFrameV2(bad, m, DeviceLimits{}); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
	for _, format := range []uint32{GpuFormatRGBA16Float, GpuFormatR32Uint} {
		p := boundPipeline()
		p.WebGPU.BindGroups[0][7].StorageFormat = format
		m := boundManifest(t, p)
		bad := boundFrame(t, m, 1)
		if _, err := DecodeAndValidateGPUFrameV2(bad, m, DeviceLimits{}); err == nil {
			t.Errorf("accepted wrong storage format %d", format)
		}
		leGPU.PutUint32(bad[at[12]+4*4:], format)
		leGPU.PutUint32(bad[at[13]+4*3:], format)
		resealGPU(bad)
		_, err := DecodeAndValidateGPUFrameV2(bad, m, DeviceLimits{})
		gpuCheck(t, err)
	}
}
