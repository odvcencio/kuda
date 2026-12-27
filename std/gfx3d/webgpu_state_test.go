package gfx3d

import (
	"crypto/sha256"
	"math"
	"testing"
)

const meshWGSL = `
@group(0) @binding(0) var<uniform> tint: vec4f;
@vertex fn vs(@location(0) position: vec3f, @location(1) translation: vec2f) -> @builtin(position) vec4f {
    return vec4f(position.xy + translation, position.z, 1.0);
}
@fragment fn fs() -> @location(0) vec4f { return tint; }
`

func meshPipeline() PipelineDescriptor {
	return PipelineDescriptor{
		ID: 2, VertexEntry: "vs", FragmentEntry: "fs", SampleCount: 1,
		VertexStrides: []uint32{12, 8}, ColorFormats: []uint32{GpuFormatBGRA8},
		DepthFormat: GpuFormatDepth24Plus, MinBindingSizes: []BindingSize{{0, 0, 16}},
		WebGPU: &WebGPUState{
			VertexBuffers: []WebGPUVertexLayout{
				{Attributes: []WebGPUVertexAttribute{{0, 0, "float32x3"}}},
				{Instance: true, Attributes: []WebGPUVertexAttribute{{1, 0, "float32x2"}}},
			},
			BindGroups:   [][]WebGPUBinding{{{Binding: 0, Kind: GpuBindingUniform, Visibility: 2, Dynamic: true}}},
			DepthCompare: CompareLess, DepthWrite: true, Blend: []string{"alpha"}, CullMode: "back",
		},
	}
}

func meshManifest(p PipelineDescriptor) (*GraphManifest, error) {
	g := NewFrameGraph("mesh")
	if err := g.AddPass(PassDesc{Name: "mesh", Kind: PassRender}); err != nil {
		return nil, err
	}
	cg, err := g.Compile(false)
	if err != nil {
		return nil, err
	}
	return cg.BuildManifest(ManifestOptions{Shaders: []ApprovedShaderArtifact{{1, sha256.Sum256([]byte(meshWGSL))}}, Pipelines: []PipelineDescriptor{p}})
}

func TestWebGPUStateSealed(t *testing.T) {
	for name, edit := range map[string]func(*WebGPUState){
		"blend":   func(s *WebGPUState) { s.Blend[0] = "premultiplied" },
		"depth":   func(s *WebGPUState) { s.DepthWrite = false },
		"binding": func(s *WebGPUState) { s.BindGroups[0][0].Dynamic = false },
		"layout":  func(s *WebGPUState) { s.VertexBuffers[0].Attributes[0].Location = 2 },
		"step":    func(s *WebGPUState) { s.VertexBuffers[1].Instance = false },
	} {
		p := meshPipeline()
		a, err := meshManifest(p)
		gpuCheck(t, err)
		edit(p.WebGPU)
		b, err := meshManifest(p)
		gpuCheck(t, err)
		c, err := meshManifest(a.pipelines[2])
		gpuCheck(t, err)
		if a.Digest == b.Digest || a.Digest != c.Digest {
			t.Errorf("%s is not independently sealed", name)
		}
	}
	for name, edit := range map[string]func(*WebGPUState){
		"missing stride":           func(s *WebGPUState) { s.VertexBuffers = s.VertexBuffers[:1] },
		"attribute outside stride": func(s *WebGPUState) { s.VertexBuffers[0].Attributes[0].Offset = 4 },
		"duplicate location":       func(s *WebGPUState) { s.VertexBuffers[1].Attributes[0].Location = 0 },
		"unknown format":           func(s *WebGPUState) { s.VertexBuffers[0].Attributes[0].Format = "unknown" },
		"unknown blend":            func(s *WebGPUState) { s.Blend[0] = "unknown" },
		"dynamic sampler":          func(s *WebGPUState) { s.BindGroups[0][0].Kind = GpuBindingSampler },
	} {
		p := meshPipeline()
		edit(p.WebGPU)
		if _, err := meshManifest(p); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

// meshFrame reuses all persistent resources after the initial frame.
func meshFrame(t *testing.T, m *GraphManifest, id uint32, surface, indexed bool, instances, dynamic uint32) []byte {
	t.Helper()
	var e GPUCommandEncoderV2
	const h = gpuBase
	color := uint32(h + 9)
	flags := uint32(0)
	if surface {
		flags = GpuFrameSurface
		color = id<<16 | 9
		e.Record(GpuResSurfaceView, color)
	}
	if id == 1 {
		e.Record(GpuResShader, h+1, 1, e.Bulk([]byte(meshWGSL)), uint32(len(meshWGSL)))
		e.Record(GpuResPipeline, h+2, 0, h+1, 2)
		e.Record(GpuResBuffer, h+3, 36, GpuUsageVertex|GpuUsageCopyDst)
		e.Record(GpuResBuffer, h+4, 16, GpuUsageVertex|GpuUsageCopyDst)
		e.Record(GpuResBuffer, h+5, 8, GpuUsageIndex|GpuUsageCopyDst)
		e.Record(GpuResBuffer, h+6, 512, GpuUsageUniform|GpuUsageCopyDst)
		e.Record(GpuResBindGroup, h+7, h+2, 0, 1, e.BulkWords(0, GpuBindingUniform, h+6, 0, 16, dynamic))
		if !surface {
			e.Record(GpuResTexture, h+8, 16, 16, 1, GpuFormatBGRA8, GpuTextureAttachment, 1, 1)
			e.Record(GpuResTextureView, color, h+8, GpuView2D, GpuFormatBGRA8, 0, 1, 0, 1)
		}
		e.Record(GpuResTexture, h+10, 16, 16, 1, GpuFormatDepth24Plus, GpuTextureAttachment, 1, 1)
		e.Record(GpuResTextureView, h+11, h+10, GpuView2D, GpuFormatDepth24Plus, 0, 1, 0, 1)
		e.Record(GpuOpWriteBuffer, h+3, 0, e.BulkWords(0, 0, 0, math.Float32bits(1), 0, 0, 0, math.Float32bits(1), 0), 36)
		e.Record(GpuOpWriteBuffer, h+5, 0, e.BulkWords(1<<16, 2), 8)
	}
	e.Record(GpuOpWriteBuffer, h+4, 0, e.BulkWords(0, 0, math.Float32bits(.5), 0), 16)
	e.Record(GpuOpWriteBuffer, h+6, 256, e.BulkWords(math.Float32bits(1), 0, 0, math.Float32bits(.5)), 16)
	e.Record(GpuOpBeginRenderPass, 1, 1, e.BulkWords(color, 0, 0, 0, 0, 0, 0, math.Float32bits(1)), e.BulkWords(h+11, 1, 0, 0, math.Float32bits(1), 0, 0, 0), 1)
	e.Record(GpuOpSetPipeline, h+2)
	if dynamic != 0 {
		e.Record(GpuOpSetBindGroup, 0, h+7, 1, e.BulkWords(256))
	} else {
		e.Record(GpuOpSetBindGroup, 0, h+7, 0, 0)
	}
	e.Record(GpuOpSetVertexBuffer, 0, h+3, 0, 36)
	e.Record(GpuOpSetVertexBuffer, 1, h+4, 0, 16)
	if indexed {
		e.Record(GpuOpSetIndexBuffer, h+5, GpuIndexUint16, 0, 6)
		e.Record(GpuOpDrawIndexed, 3, instances, 0, 0, 0)
	} else {
		e.Record(GpuOpDraw, 3, instances, 0, 0)
	}
	e.Record(GpuOpEndPass)
	e.Record(GpuOpSubmit)
	f, err := e.Finalize(m, uint64(id), 1, flags)
	gpuCheck(t, err)
	return f
}

func TestWebGPUInstanceRanges(t *testing.T) {
	m, err := meshManifest(meshPipeline())
	gpuCheck(t, err)
	for _, indexed := range []bool{false, true} {
		for _, test := range []struct {
			instances, dynamic uint32
			ok                 bool
		}{{2, 1, true}, {3, 1, false}, {2, 0, false}} {
			f := meshFrame(t, m, 1, false, indexed, test.instances, test.dynamic)
			_, err := DecodeAndValidateGPUFrameV2(f, m, DefaultDeviceLimits())
			if (err == nil) != test.ok {
				t.Errorf("indexed=%v case=%+v, error=%v", indexed, test, err)
			}
		}
	}
}
