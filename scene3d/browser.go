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
	Width               int
	Height              int
	WGSL                string
	GLSL300ESVertex     string
	GLSL300ESFragment   string
	GatherShader        string
	GatherBackend       string
	ShaderBundleHash    string
	FrameGraphDigest    string
	VertexBytes         []byte
	InstanceBytes       []byte // slot 1, empty for the ordinary single-buffer pipeline
	InstanceStrideBytes int    // 0 for ordinary draws, 64 for transforms, 80 with RGBA
	UniformBytes        []byte
	MaterialBytes       []byte
	CommandStream       []byte
	DrawCalls           int
	Triangles           int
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

	// One pipeline per pass. Ordinary objects in a mixed pass get one
	// identity transform and white tint. Hidden batches do not select it.
	var rows, vertices, draws uint64
	stride := 0
	for i := range s.Objects {
		obj := &s.Objects[i]
		if count := obj.instanceCount(); count > 0 {
			stride = max(stride, obj.instances.stride)
			rows += uint64(count)
			vertices += uint64(len(obj.Mesh.Vertices))
			draws++
		}
	}
	limit := min(uint64(math.MaxInt), uint64(math.MaxUint32))
	instanceStrideBytes := stride * 4
	instanced := stride != 0
	if vertices > limit/32 || draws > limit/BrowserUniformStride || (instanced && rows > limit/uint64(instanceStrideBytes)) {
		return nil, fmt.Errorf("scene3d: browser buffer exceeds /gpu address range")
	}
	prog := DefaultShaderProgram()
	var instances []byte
	if instanced {
		prog.Modules |= gfx3d.ModInstancing
		if stride == InstanceStrideFloats {
			prog.Modules |= gfx3d.ModInstanceColor
		}
		instances = make([]byte, 0, rows*uint64(instanceStrideBytes))
	}
	bundle, err := gfx3d.CompileShader(prog, gfx3d.TargetWGSL, gfx3d.TargetGLSL300ES)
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
	reads := []string{"scene_ubo"}
	uboSize := uint64(1 << 16)
	if instanced {
		uboSize = draws * BrowserUniformStride
		_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "instance_stream", SizeBytes: uint64(cap(instances)), External: true})
		_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "material_ubo", SizeBytes: uboSize, External: true})
		reads = append(reads, "instance_stream", "material_ubo")
	}
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "scene_ubo", SizeBytes: uboSize})
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "hdr_buf", SizeBytes: uint64(width * height * 8)})
	_ = fg.AddBuffer(gfx3d.BufferDesc{Name: "backbuf", SizeBytes: uint64(width * height * 4), External: true})
	_ = fg.AddPass(gfx3d.PassDesc{Name: "geometry", Kind: gfx3d.PassRender, Reads: reads, Writes: []string{"hdr_buf"}, Shader: wgsl.SHA256})
	_ = fg.AddPass(gfx3d.PassDesc{Name: "tonemap", Kind: gfx3d.PassCompute, Reads: []string{"hdr_buf"}, Writes: []string{"backbuf"}, Kernel: &tonemap})
	cg, err := fg.Compile(true)
	if err != nil {
		return nil, err
	}

	var vertBytes, uniBytes, matBytes []byte
	var enc gfx3d.GPUCommandEncoder
	// Keep the original header and packed slabs for ordinary scenes.
	enc.BeginRenderPass(1, 0, packRGBA8(s.ClearColor))
	if !instanced {
		enc.SetPipeline(2)
		enc.SetBindGroup(0, 3)
	} else {
		// Fids in allocation order: view, shader, pipeline, vertex buffer,
		// instance buffer, frame buffer, material buffer, then group pairs.
		enc.SetPipeline(3)
		uniBytes = make([]byte, uboSize)
		matBytes = make([]byte, uboSize)
	}

	var tris int
	var draw uint32
	for _, obj := range s.Objects {
		count := obj.instanceCount()
		if count == 0 {
			continue
		}
		if obj.Mesh.TriangleCount() > (math.MaxInt-tris)/count {
			return nil, fmt.Errorf("scene3d: browser triangle count overflow")
		}
		vertexOffset, instanceOffset := uint32(len(vertBytes)), uint32(len(instances))
		vraw := verticesToBytes(obj.Mesh.Vertices)
		vertBytes = append(vertBytes, vraw...)

		slab := s.buildFrameUniform(obj, vp)
		if instanced {
			// All draws in this pass use the same shader, including ordinary
			// meshes with an identity row. The material supplies base alpha.
			slab.MaterialParams.Z = 1
			instances = obj.instances.appendTo(instances, stride)
			offset := draw * BrowserUniformStride
			copy(uniBytes[offset:], uniformSlabToBytes(slab))
			copy(matBytes[offset:], materialPBRToBytes(obj.Material.PBR))
			enc.SetBindGroup(0, 8+2*draw)
			enc.SetBindGroup(1, 9+2*draw)
		} else {
			uniBytes = append(uniBytes, uniformSlabToBytes(slab)...)
			matBytes = append(matBytes, materialPBRToBytes(obj.Material.PBR)...)
		}

		enc.SetVertexBuffer(0, 4, vertexOffset, uint32(len(vraw)))
		if instanced {
			enc.SetVertexBuffer(1, 5, instanceOffset, uint32(count*instanceStrideBytes))
		}
		enc.Draw(uint32(len(obj.Mesh.Vertices)), uint32(count), 0, 0)
		draw++
		tris += obj.Mesh.TriangleCount() * count
	}
	enc.EndPass()
	enc.Submit()

	return &BrowserPlan{
		Width:               width,
		Height:              height,
		WGSL:                wgsl.Source,
		GLSL300ESVertex:     es.Vertex,
		GLSL300ESFragment:   es.Fragment,
		GatherShader:        gl.FragmentShader,
		GatherBackend:       gl.Backend,
		ShaderBundleHash:    bundle.BundleHash,
		FrameGraphDigest:    cg.SealedArtifactDigest,
		VertexBytes:         vertBytes,
		InstanceBytes:       instances,
		InstanceStrideBytes: instanceStrideBytes,
		UniformBytes:        uniBytes,
		MaterialBytes:       matBytes,
		CommandStream:       enc.Bytes(),
		DrawCalls:           int(draws),
		Triangles:           tris,
	}, nil
}

func verticesToBytes(vs []Vertex) []byte {
	out := make([]byte, len(vs)*32)
	for i, v := range vs {
		putVertex(out[i*32:], v)
	}
	return out
}

func putVertex(out []byte, v Vertex) {
	binary.LittleEndian.PutUint32(out, math.Float32bits(v.Pos[0]))
	binary.LittleEndian.PutUint32(out[4:], math.Float32bits(v.Pos[1]))
	binary.LittleEndian.PutUint32(out[8:], math.Float32bits(v.Pos[2]))
	binary.LittleEndian.PutUint32(out[12:], math.Float32bits(v.Normal[0]))
	binary.LittleEndian.PutUint32(out[16:], math.Float32bits(v.Normal[1]))
	binary.LittleEndian.PutUint32(out[20:], math.Float32bits(v.Normal[2]))
	binary.LittleEndian.PutUint32(out[24:], math.Float32bits(v.UV[0]))
	binary.LittleEndian.PutUint32(out[28:], math.Float32bits(v.UV[1]))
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
