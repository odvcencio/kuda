package scene3d

import (
	"encoding/binary"
	"fmt"
	"math"
	"unsafe"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// BrowserPlan holds every artifact needed to drive the exact same scene3d.Scene
// inside a browser over Plan 9 `/gpu` (WebGPU WGSL or WebGL2 GLSL 300 es + Elio gather),
// zero-copy over freestanding wasm32+simd128 linear memory. Zero std/web imports.
type BrowserPlan struct {
	Width             int
	Height            int
	WGSL              string
	GLSL300ESVertex   string
	GLSL300ESFragment string
	GatherShader      string
	GatherBackend     string
	ShaderBundleHash  string
	FrameGraphDigest  string
	VertexBytes       []byte
	UniformBytes      []byte
	MaterialBytes     []byte
	CommandStream     []byte
	DrawCalls         int
	Triangles         int
}

// BuildBrowserPlan compiles shaders, validates Elio's WebGL2 gather lowering and
// FrameGraph aliasing, packs zero-copy Vertex/UniformSlab/MaterialPBR buffers,
// and encodes the Plan 9 `/gpu` binary command stream for s.
func BuildBrowserPlan(s *Scene, width, height int) (*BrowserPlan, error) {
	if s == nil {
		return nil, fmt.Errorf("scene3d: nil scene")
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("scene3d: invalid viewport %dx%d", width, height)
	}
	s.Graph.UpdateWorldMatrices()
	vp, _ := s.Camera.ViewProjection(float32(width) / float32(height))

	bundle, err := gfx3d.CompileShader(DefaultShaderProgram(), gfx3d.TargetWGSL, gfx3d.TargetGLSL300ES)
	if err != nil {
		return nil, err
	}
	wgsl := bundle.Artifacts[gfx3d.TargetWGSL]
	es := bundle.Artifacts[gfx3d.TargetGLSL300ES]

	tonemap := gfx3d.ComputeKernelIR{
		Name:          "scene3d_tonemap",
		WorkgroupSize: 64,
		Reads:         []string{"hdr_color"},
		Uniforms: []gfx3d.UniformField{
			{Name: "exposure", Type: gfx3d.STFloat},
			{Name: "gamma", Type: gfx3d.STFloat},
			{Name: "bias", Type: gfx3d.STFloat},
			{Name: "pad0", Type: gfx3d.STFloat},
		},
		Outputs: []gfx3d.GatherOutput{
			{Name: "ldr_out", Type: gfx3d.STVec4f, Format: gfx3d.GatherRGBA16F, Expr: "kd_fetch(hdr_color, hdr_color_w, kd_gid) * u_gather.exposure"},
		},
	}
	gl := gfx3d.LowerGatherKernel(tonemap)

	fg := gfx3d.NewFrameGraph("scene3d_browser_frame")
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "scene_ubo", SizeBytes: 1 << 16})
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "hdr_buf", SizeBytes: uint64(width * height * 8)})
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "backbuf", SizeBytes: uint64(width * height * 4), External: true})
	_ = fg.AddPass(gfx3d.PassDesc{Name: "geometry", Kind: gfx3d.PassRender, Reads: []string{"scene_ubo"}, Writes: []string{"hdr_buf"}, Shader: wgsl.SHA256})
	_ = fg.AddPass(gfx3d.PassDesc{Name: "tonemap", Kind: gfx3d.PassCompute, Reads: []string{"hdr_buf"}, Writes: []string{"backbuf"}, Kernel: &tonemap})
	cg, err := fg.Compile(true)
	if err != nil {
		return nil, err
	}

	var vertBytes, uniBytes, matBytes []byte
	var enc gfx3d.GPUCommandEncoder
	// Reserve deterministic placeholder Fid slots (1=view, 2=pipeline, 3=bindGroup, 4=vertexBuf).
	enc.BeginRenderPass(1, 0, packRGBA8(s.ClearColor))
	enc.SetPipeline(2)
	enc.SetBindGroup(0, 3)

	draws, tris := 0, 0
	var firstVert uint32
	for _, obj := range s.Objects {
		if !obj.Visible || len(obj.Mesh.Vertices) == 0 {
			continue
		}
		vraw := verticesToBytes(obj.Mesh.Vertices)
		vertBytes = append(vertBytes, vraw...)

		slab := s.buildFrameUniform(obj, vp)
		uniBytes = append(uniBytes, uniformSlabToBytes(slab)...)
		matBytes = append(matBytes, materialPBRToBytes(obj.Material.PBR)...)

		nVerts := uint32(len(obj.Mesh.Vertices))
		enc.SetVertexBuffer(0, 4, firstVert*32, nVerts*32)
		enc.Draw(nVerts, 1, 0, 0)
		firstVert += nVerts
		draws++
		tris += obj.Mesh.TriangleCount()
	}
	enc.EndPass()
	enc.Submit()

	return &BrowserPlan{
		Width:             width,
		Height:            height,
		WGSL:              wgsl.Source,
		GLSL300ESVertex:   es.Vertex,
		GLSL300ESFragment: es.Fragment,
		GatherShader:      gl.FragmentShader,
		GatherBackend:     gl.Backend,
		ShaderBundleHash:  bundle.BundleHash,
		FrameGraphDigest:  cg.SealedArtifactDigest,
		VertexBytes:       vertBytes,
		UniformBytes:      uniBytes,
		MaterialBytes:     matBytes,
		CommandStream:     enc.Bytes(),
		DrawCalls:         draws,
		Triangles:         tris,
	}, nil
}

func verticesToBytes(vs []Vertex) []byte {
	out := make([]byte, len(vs)*32)
	for i, v := range vs {
		o := i * 32
		binary.LittleEndian.PutUint32(out[o+0:], math.Float32bits(v.Pos[0]))
		binary.LittleEndian.PutUint32(out[o+4:], math.Float32bits(v.Pos[1]))
		binary.LittleEndian.PutUint32(out[o+8:], math.Float32bits(v.Pos[2]))
		binary.LittleEndian.PutUint32(out[o+12:], math.Float32bits(v.Normal[0]))
		binary.LittleEndian.PutUint32(out[o+16:], math.Float32bits(v.Normal[1]))
		binary.LittleEndian.PutUint32(out[o+20:], math.Float32bits(v.Normal[2]))
		binary.LittleEndian.PutUint32(out[o+24:], math.Float32bits(v.UV[0]))
		binary.LittleEndian.PutUint32(out[o+28:], math.Float32bits(v.UV[1]))
	}
	return out
}

func uniformSlabToBytes(u gfx3d.UniformSlab) []byte {
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u))
	out := make([]byte, len(raw))
	copy(out, raw)
	return out
}

func materialPBRToBytes(m gfx3d.MaterialPBR) []byte {
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&m)), unsafe.Sizeof(m))
	out := make([]byte, len(raw))
	copy(out, raw)
	return out
}
