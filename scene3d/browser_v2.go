package scene3d

import (
	"crypto/sha256"
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

const uniformStrideV2 = 256

// BrowserPlanV2 owns one fixed-topology snapshot and one GPU replay session.
// Use its setters to animate the snapshot. Rebuild it and its player to change
// topology, the object list or the surface. A plan is not safe for concurrent use.
type BrowserPlanV2 struct {
	Manifest   *gfx3d.GraphManifest
	Camera     Camera
	ClearColor [4]float32

	state                           Scene
	surface                         gfx3d.ReplayCapabilities
	ranges                          []meshRangeV2
	skins                           *skinStateV2
	fresnel                         map[ObjectID]BrowserFresnelV2
	fresnelStart, fresnelEnd        int // pending material byte interval
	frameSize, materialSize         uint32
	overlay                         *depthOverlayV2
	textures                        []RGBA8Texture
	orm                             *ormBindingsV2
	mipmaps                         map[int][]RGBA8Texture // additional levels by snapshot texture index
	staging                         *textureStagingV2
	vertices, indices, shader       []byte
	instances                       []byte
	instanceStride                  int // floats per row in slot 1, zero for ordinary scenes
	uniforms, materials             []byte
	lastCamera                      Camera
	verticesDirty                   bool
	transformsDirty, materialsDirty bool
	lastID                          uint64
	epoch, surfaceHandle            uint32
}

// BuildBrowserPlanV2 copies the scene into a WebGPU triangle-list plan. Each
// optional index slice addresses the vertices of the object returned by AddMesh.
// An absent key means consecutive triangles. Geometry and scene edits made by
// the caller after this call never affect the snapshot. An instance stream
// reserves as many rows as it has at build time. SurfaceFormat selects an
// RGBA8 or BGRA8 view. Use the corresponding sRGB format to encode linear
// output and ClearColor for display.
func BuildBrowserPlanV2(s *Scene, surface gfx3d.ReplayCapabilities, indices map[ObjectID][]int) (*BrowserPlanV2, error) {
	return BuildBrowserPlanV2WithInstanceCapacity(s, surface, indices, nil)
}

// BuildBrowserPlanV2WithInstanceCapacity reserves additional room for streams
// declared with Scene.SetInstances or Scene.SetInstanceTransforms. Each map
// value is the maximum number of rows, including the initial ones.
func BuildBrowserPlanV2WithInstanceCapacity(s *Scene, surface gfx3d.ReplayCapabilities, indices map[ObjectID][]int, capacity map[ObjectID]int) (*BrowserPlanV2, error) {
	return BuildBrowserPlanV2WithOptions(s, surface, BrowserPlanOptionsV2{Indices: indices, InstanceCapacity: capacity})
}

// BrowserPlanOptionsV2 specifies optional mesh data by Scene.AddMesh ID.
// Use keyed literals to allow additional options.
// Reusing a texture pointer shares one upload per color space. Objects with
// the same pair of textures share a bind group per pipeline.
type BrowserPlanOptionsV2 struct {
	Indices           map[ObjectID][]int
	InstanceCapacity  map[ObjectID]int
	BaseColorTextures map[ObjectID]*RGBA8Texture
	// ORMTextures holds linear data on the mesh UVs. R scales ambient
	// light, G scales roughness, B scales metalness and A is ignored.
	ORMTextures map[ObjectID]*RGBA8Texture
	Skins       map[ObjectID]BrowserSkinV2
	Fresnel     map[ObjectID]BrowserFresnelV2 // automatically drawn as depth overlays
	Overlay     BrowserDepthOverlayV2
	// TextureStagingBytes opts into PrepareTextures and caps the total
	// unique image bytes, including mipmaps. Zero keeps single-frame setup.
	TextureStagingBytes uint32
}

// BuildBrowserPlanV2WithOptions snapshots geometry, instances, skins and
// textures. Omit either map to leave its material channels unchanged.
func BuildBrowserPlanV2WithOptions(s *Scene, surface gfx3d.ReplayCapabilities, options BrowserPlanOptionsV2) (*BrowserPlanV2, error) {
	return BuildBrowserPlanV2WithMipmaps(s, surface, options, nil)
}

// BuildBrowserPlanV2WithMipmaps snapshots additional texture levels.
// Each key must occur in BaseColorTextures or ORMTextures. Its slice starts
// at level 1. Halve each axis independently, rounding down to at least one
// texel. Stop at or before 1x1. The sampler blends adjacent levels linearly.
// An omitted or empty slice keeps only the original image.
func BuildBrowserPlanV2WithMipmaps(s *Scene, surface gfx3d.ReplayCapabilities, options BrowserPlanOptionsV2, mipmaps map[*RGBA8Texture][]RGBA8Texture) (*BrowserPlanV2, error) {
	if s == nil {
		return nil, fmt.Errorf("scene3d: nil scene")
	}
	pixels := uint64(surface.SurfaceWidth) * uint64(surface.SurfaceHeight)
	if pixels == 0 || pixels > math.MaxUint32/4 {
		return nil, fmt.Errorf("scene3d: invalid surface dimensions")
	}
	switch surface.SurfaceFormat {
	case gfx3d.GpuFormatBGRA8, gfx3d.GpuFormatRGBA8, gfx3d.GpuFormatBGRA8SRGB, gfx3d.GpuFormatRGBA8SRGB:
	default:
		return nil, fmt.Errorf("scene3d: expected an RGBA8 or BGRA8 surface (unorm or sRGB)")
	}
	p := &BrowserPlanV2{surface: surface, Camera: s.Camera, ClearColor: s.ClearColor}
	if err := p.snapshotMeshes(s, options.Indices, options.InstanceCapacity); err != nil {
		return nil, err
	}
	p.uniforms = make([]byte, uniformStrideV2*len(p.ranges))
	p.materials = make([]byte, len(p.uniforms))
	prog := DefaultShaderProgram()
	if len(options.Fresnel) != 0 {
		if err := p.snapshotFresnel(options.Fresnel); err != nil {
			return nil, err
		}
		prog.Modules |= gfx3d.ModFresnel
	}
	frameBindings := []gfx3d.WebGPUBinding{
		{Binding: 0, Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUVertex | gfx3d.WebGPUFragment, Dynamic: true},
	}
	sizes := []gfx3d.BindingSize{{Group: 0, Binding: 0}}
	if len(options.Skins) != 0 {
		prog.Modules |= gfx3d.ModSkinning
		frameBindings = append(frameBindings,
			gfx3d.WebGPUBinding{Binding: 1, Kind: gfx3d.GpuBindingReadStorage, Visibility: gfx3d.WebGPUVertex},
			gfx3d.WebGPUBinding{Binding: 2, Kind: gfx3d.GpuBindingReadStorage, Visibility: gfx3d.WebGPUVertex})
		sizes = append(sizes,
			gfx3d.BindingSize{Group: 0, Binding: 1, Size: influenceStrideV2},
			gfx3d.BindingSize{Group: 0, Binding: 2, Size: jointStrideV2})
	}
	materialBindings := []gfx3d.WebGPUBinding{
		{Binding: 0, Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUFragment, Dynamic: true},
	}
	textured := len(options.BaseColorTextures) != 0 || len(options.ORMTextures) != 0
	if textured {
		prog.Modules |= gfx3d.ModBaseColorTexture
		materialBindings = append(materialBindings,
			gfx3d.WebGPUBinding{Binding: 1, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment},
			gfx3d.WebGPUBinding{Binding: 2, Kind: gfx3d.GpuBindingSampler, Visibility: gfx3d.WebGPUFragment})
	}
	if len(options.ORMTextures) != 0 {
		prog.Modules |= gfx3d.ModORMTexture
		materialBindings[1].SampleFormat = gfx3d.GpuFormatRGBA8SRGB
		materialBindings = append(materialBindings, gfx3d.WebGPUBinding{
			Binding: 3, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment, SampleFormat: gfx3d.GpuFormatRGBA8,
		})
	}
	strides := []uint32{32}
	layouts := []gfx3d.WebGPUVertexLayout{{Attributes: []gfx3d.WebGPUVertexAttribute{
		{Location: 0, Offset: 0, Format: "float32x3"},
		{Location: 1, Offset: 12, Format: "float32x3"},
		{Location: 2, Offset: 24, Format: "float32x2"},
	}}}
	if p.instanceStride != 0 {
		prog.Modules |= gfx3d.ModInstancing
		if p.instanceStride == InstanceStrideFloats {
			prog.Modules |= gfx3d.ModInstanceColor
		}
		strides = append(strides, uint32(p.instanceStride*4))
		layout := gfx3d.WebGPUVertexLayout{Instance: true}
		for i := range uint32(p.instanceStride / 4) {
			layout.Attributes = append(layout.Attributes, gfx3d.WebGPUVertexAttribute{
				Location: 3 + i, Offset: 16 * i, Format: "float32x4",
			})
		}
		layouts = append(layouts, layout)
	}
	bundle, err := gfx3d.CompileShader(prog, gfx3d.TargetWGSL)
	if err != nil {
		return nil, err
	}
	artifact := bundle.Artifacts[gfx3d.TargetWGSL]
	p.frameSize, p.materialSize = bundle.Layouts[0].Std140Size, bundle.Layouts[1].Std140Size
	if p.frameSize > uniformStrideV2 || p.materialSize > uniformStrideV2 {
		return nil, fmt.Errorf("scene3d: shader exceeds dynamic uniform stride")
	}
	sizes[0].Size = p.frameSize
	sizes = append(sizes, gfx3d.BindingSize{Group: 1, Binding: 0, Size: p.materialSize})
	p.shader = []byte(artifact.Source)
	if options.TextureStagingBytes != 0 && textured {
		p.staging = &textureStagingV2{budget: options.TextureStagingBytes}
	}
	if err := p.snapshotTextures(options.BaseColorTextures, options.ORMTextures, mipmaps); err != nil {
		return nil, err
	}
	if err := p.snapshotSkins(options.Skins); err != nil {
		return nil, err
	}

	g := gfx3d.NewFrameGraph("scene3d_browser_v2")
	var reads []string
	buffers := []gfx3d.BufferDesc{
		{Name: "vertices", SizeBytes: uint64(len(p.vertices)), External: true},
		{Name: "indices", SizeBytes: uint64(len(p.indices)), External: true},
		{Name: "instances", SizeBytes: uint64(len(p.instances)), External: true},
		{Name: "uniforms", SizeBytes: uint64(len(p.uniforms)), External: true},
		{Name: "materials", SizeBytes: uint64(len(p.materials)), External: true},
	}
	if s := p.skins; s != nil {
		buffers = append(buffers,
			gfx3d.BufferDesc{Name: "skin_influences", SizeBytes: uint64(len(s.influences)), External: true},
			gfx3d.BufferDesc{Name: "skin_palette", SizeBytes: uint64(len(s.palette)), External: true})
	}
	for _, b := range buffers {
		if b.SizeBytes == 0 {
			continue
		}
		if err = g.AddBuffer(b); err != nil {
			return nil, err
		}
		reads = append(reads, b.Name)
	}
	if err = g.AddBuffer(gfx3d.BufferDesc{Name: "surface", SizeBytes: pixels * 4, External: true}); err != nil {
		return nil, err
	}
	if err = g.AddPass(gfx3d.PassDesc{Name: "geometry", Kind: gfx3d.PassRender, Reads: reads, Writes: []string{"surface"}, Shader: artifact.SHA256}); err != nil {
		return nil, err
	}
	cg, err := g.Compile(false)
	if err != nil {
		return nil, err
	}
	manifest := gfx3d.ManifestOptions{
		Shaders: []gfx3d.ApprovedShaderArtifact{{ID: 1, SHA256: sha256.Sum256(p.shader)}},
		Pipelines: []gfx3d.PipelineDescriptor{{
			ID: 1, SampleCount: 1, VertexEntry: "vs_main", FragmentEntry: "fs_main", VertexStrides: strides,
			ColorFormats: []uint32{surface.SurfaceFormat}, DepthFormat: gfx3d.GpuFormatDepth24Plus,
			MinBindingSizes: sizes,
			WebGPU: &gfx3d.WebGPUState{
				VertexBuffers: layouts,
				BindGroups:    [][]gfx3d.WebGPUBinding{frameBindings, materialBindings},
				DepthCompare:  gfx3d.CompareLess, DepthWrite: true,
				Blend: []string{"alpha"}, CullMode: "none",
			},
		}},
	}
	if err = p.snapshotOverlay(options.Overlay, &manifest); err != nil {
		return nil, err
	}
	p.Manifest, err = cg.BuildManifest(manifest)
	if err != nil {
		return nil, err
	}
	if p.staging != nil {
		uploads := make([]gfx3d.TextureUploadV2, len(p.textures))
		var formats []uint32
		if p.orm != nil {
			formats = make([]uint32, len(uploads))
		}
		for i, tex := range p.textures {
			if formats != nil {
				formats[i] = p.textureFormat(i)
			}
			uploads[i] = gfx3d.TextureUploadV2{
				Handle: p.textureHandle(i), Width: tex.Width, Height: tex.Height, MipLevels: uint32(1 + len(p.mipmaps[i])),
			}
		}
		p.Manifest, err = p.Manifest.WithTextureUploadFormats(uploads, formats)
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

// SetTransform updates only the local transform. Frame propagates all pending
// edits to descendants in one traversal before packing uniforms.
func (p *BrowserPlanV2) SetTransform(id ObjectID, tr gfx3d.Transform) error {
	if id < 0 || int(id) >= len(p.state.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	node := &p.state.Graph.Nodes[p.state.Objects[id].NodeID]
	if node.Local != tr {
		node.Local = tr
		p.transformsDirty = true
	}
	return nil
}

// SetVisible toggles a draw without re-uploading the mesh.
func (p *BrowserPlanV2) SetVisible(id ObjectID, visible bool) error {
	if id < 0 || int(id) >= len(p.state.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	p.state.Objects[id].Visible = visible
	return nil
}

// SetMaterial replaces the snapshot's PBR material, leaving geometry untouched.
func (p *BrowserPlanV2) SetMaterial(id ObjectID, material Material) error {
	if id < 0 || int(id) >= len(p.state.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	if p.state.Objects[id].Material.PBR != material.PBR {
		p.state.Objects[id].Material = material
		p.materialsDirty = true
	}
	return nil
}

// A handle packs a nonzero generation in the upper half and slot in the lower
// half. Only the surface view is automatically retired by Replay after a frame.
const (
	verticesV2 uint32 = 1<<16 + iota + 1
	indicesV2
	uniformsV2
	materialsV2
	shaderV2
	pipelineV2
	frameGroupV2
	materialGroupV2
	depthV2
	depthViewV2
	instancesV2
	firstSurfaceV2
)

// Reserve consecutive slots in snapshot order. The transient surface
// starts after textures, skin storage and the overlay pipeline.
func (p *BrowserPlanV2) nextSlot() uint32 {
	switch {
	case p.overlay != nil:
		return p.overlay.nextSlot()
	case p.skins != nil:
		return p.skins.first + 2
	case p.orm != nil:
		return p.textureHandle(len(p.textures)) + uint32(len(p.orm.pairs))
	case len(p.textures) > 0:
		return textureHandleV2(len(p.textures))
	}
	return firstSurfaceV2
}

func nextSurfaceV2(previous uint32) (uint32, error) {
	if previous == 0 {
		return firstSurfaceV2, nil
	}
	if previous == math.MaxUint32 {
		return 0, fmt.Errorf("scene3d: surface handles exhausted, advance the epoch")
	}
	if previous>>16 == math.MaxUint16 {
		return 1<<16 + uint32(uint16(previous)) + 1, nil
	}
	return previous + (1 << 16), nil
}

// Frame encodes a single KGPU v2 submission. Send results to the same player
// in order, retrying the exact bytes after a failed submission. Increasing the
// epoch re-creates all resources. Frame IDs must increase across epochs too.
// Staged plans require PrepareTextures before the first Frame of each epoch.
func (p *BrowserPlanV2) Frame(frameID uint64, epoch uint32) ([]byte, error) {
	if p == nil || p.Manifest == nil {
		return nil, fmt.Errorf("scene3d: uninitialized browser plan")
	}
	first := p.surfaceHandle == 0
	if s := p.staging; s != nil && (s.busy || s.done != len(s.ends) || epoch != p.epoch) {
		return nil, fmt.Errorf("scene3d: call PrepareTextures before Frame for epoch %d", epoch)
	}
	if (!first || p.staging != nil) && (frameID <= p.lastID || epoch < p.epoch) {
		return nil, fmt.Errorf("scene3d: stale frame or epoch")
	}
	setup := first || epoch != p.epoch
	flags := uint32(gfx3d.GpuFrameSurface)
	previous := p.surfaceHandle
	if setup && !first {
		flags |= gfx3d.GpuFrameResourceReset
		previous = 0
	}
	surface, err := nextSurfaceV2(previous)
	if err != nil {
		return nil, err
	}
	var e gfx3d.GPUCommandEncoderV2
	if setup {
		surface = p.nextSlot()
		p.createResources(&e)
		if p.overlay != nil {
			p.createOverlayResources(&e)
		}
	} else if p.verticesDirty || p.instanceStride != 0 {
		for _, r := range p.ranges {
			if r.vertexDirtyEnd != 0 {
				start, end := r.vertexDirtyStart, r.vertexDirtyEnd
				e.Record(gfx3d.GpuOpWriteBuffer, verticesV2, uint32(start), e.Bulk(p.vertices[start:end]), uint32(end-start))
			}
			if r.dirtyEnd != 0 {
				start, end := r.dirtyStart, r.dirtyEnd
				e.Record(gfx3d.GpuOpWriteBuffer, instancesV2, uint32(start), e.Bulk(p.instances[start:end]), uint32(end-start))
			}
		}
	}
	if !setup && p.skins != nil {
		p.skins.uploadChanges(&e)
	}
	if first || p.transformsDirty {
		p.state.Graph.UpdateWorldMatrices()
	}
	if setup || p.transformsDirty || p.materialsDirty || p.lastCamera != p.Camera {
		vp, _ := p.Camera.ViewProjection(float32(p.surface.SurfaceWidth) / float32(p.surface.SurfaceHeight))
		for i, obj := range p.state.Objects {
			slab := p.state.buildFrameUniform(obj, vp)
			slab.MaterialParams.Z = 1 // base_color already carries material opacity
			copy(p.uniforms[i*uniformStrideV2:], uniformSlabToBytes(slab))
			if _, ok := p.fresnel[obj.ID]; ok {
				off := i*uniformStrideV2 + int(p.frameSize) - 80
				if err := putFresnelFrame(p.uniforms[off:], p.state.Graph.Nodes[obj.NodeID].World, p.Camera.Eye); err != nil {
					return nil, err
				}
			}
		}
		uploadV2(&e, uniformsV2, p.uniforms)
	}
	if setup || p.materialsDirty {
		for i, obj := range p.state.Objects {
			copy(p.materials[i*uniformStrideV2:], materialPBRToBytes(obj.Material.PBR))
		}
		uploadV2(&e, materialsV2, p.materials)
	} else if p.fresnelEnd != 0 {
		start, end := p.fresnelStart, p.fresnelEnd
		e.Record(gfx3d.GpuOpWriteBuffer, materialsV2, uint32(start), e.Bulk(p.materials[start:end]), uint32(end-start))
	}
	e.Record(gfx3d.GpuResSurfaceView, surface)
	color := [8]uint32{surface, 0, gfx3d.GpuLoadClear, gfx3d.GpuStoreStore}
	for i, v := range p.ClearColor {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, fmt.Errorf("scene3d: non-finite clear color")
		}
		color[4+i] = math.Float32bits(v)
	}
	depth := [8]uint32{depthViewV2, 1, gfx3d.GpuLoadClear, gfx3d.GpuStoreDiscard, math.Float32bits(1)}
	e.Record(gfx3d.GpuOpBeginRenderPass, 1, 1, e.BulkWords(color[:]...), e.BulkWords(depth[:]...), 1)
	e.Record(gfx3d.GpuOpSetPipeline, pipelineV2)
	if p.instanceStride != 0 {
		e.Record(gfx3d.GpuOpSetVertexBuffer, 1, instancesV2, 0, uint32(len(p.instances)))
	}
	frameGroup := frameGroupV2
	for draw := range p.ranges {
		i := draw
		if o := p.overlay; o != nil {
			i = o.order[draw]
			if draw == o.first {
				e.Record(gfx3d.GpuOpSetPipeline, o.pipeline)
				frameGroup = o.pipeline + 1
			}
		}
		r := p.ranges[i]
		if !p.state.Objects[i].Visible || r.activeCount == 0 || r.instanceCount == 0 {
			continue
		}
		off := uint32(i) * uniformStrideV2
		e.Record(gfx3d.GpuOpSetBindGroup, 0, frameGroup, 1, e.BulkWords(off))
		e.Record(gfx3d.GpuOpSetBindGroup, 1, r.materialGroup, 1, e.BulkWords(off))
		e.Record(gfx3d.GpuOpSetVertexBuffer, 0, verticesV2, r.vertexOffset, r.vertexCount*32)
		if r.indexCount == 0 {
			e.Record(gfx3d.GpuOpDraw, r.activeCount, uint32(r.instanceCount), 0, uint32(r.firstInstance))
		} else {
			e.Record(gfx3d.GpuOpSetIndexBuffer, indicesV2, r.indexFormat, r.indexOffset, r.indexBytes())
			e.Record(gfx3d.GpuOpDrawIndexed, r.activeCount, uint32(r.instanceCount), 0, 0, uint32(r.firstInstance))
		}
	}
	e.Record(gfx3d.GpuOpEndPass)
	e.Record(gfx3d.GpuOpSubmit)
	// Count actual writes so static scenes need no per-mesh upload reservation.
	limits := gfx3d.DefaultDeviceLimits()
	if !setup && e.RecordCount() > limits.MaxRecords {
		return nil, fmt.Errorf("scene3d: too many GPU v2 frame records")
	}
	// Record defers encoding errors to Finalize. Standalone validation only
	// applies to full frames. Replay validates deltas against live resources.
	frame, err := e.Finalize(p.Manifest, frameID, epoch, flags)
	if err != nil {
		return nil, err
	}
	if setup {
		if _, err = gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, limits); err != nil {
			return nil, err
		}
	} else if len(frame) > int(limits.MaxFrameBytes) {
		return nil, fmt.Errorf("scene3d: GPU v2 frame too large")
	}
	if p.verticesDirty || p.instanceStride != 0 {
		for i := range p.ranges {
			p.ranges[i].vertexDirtyEnd = 0
			p.ranges[i].dirtyEnd = 0
		}
		p.verticesDirty = false
	}
	p.surfaceHandle, p.epoch, p.lastID = surface, epoch, frameID
	p.fresnelEnd = 0
	if p.skins != nil {
		p.skins.commit()
	}
	p.lastCamera, p.transformsDirty, p.materialsDirty = p.Camera, false, false
	return frame, nil
}

func uploadV2(e *gfx3d.GPUCommandEncoderV2, handle uint32, data []byte) {
	e.Record(gfx3d.GpuOpWriteBuffer, handle, 0, e.Bulk(data), uint32(len(data)))
}

func (p *BrowserPlanV2) createResources(e *gfx3d.GPUCommandEncoderV2) {
	e.Record(gfx3d.GpuResBuffer, verticesV2, uint32(len(p.vertices)), gfx3d.GpuUsageVertex|gfx3d.GpuUsageCopyDst)
	uploadV2(e, verticesV2, p.vertices)
	if len(p.indices) > 0 {
		e.Record(gfx3d.GpuResBuffer, indicesV2, uint32(len(p.indices)), gfx3d.GpuUsageIndex|gfx3d.GpuUsageCopyDst)
		uploadV2(e, indicesV2, p.indices)
	}
	if p.instanceStride != 0 {
		e.Record(gfx3d.GpuResBuffer, instancesV2, uint32(len(p.instances)), gfx3d.GpuUsageVertex|gfx3d.GpuUsageCopyDst)
		uploadV2(e, instancesV2, p.instances)
	}
	e.Record(gfx3d.GpuResShader, shaderV2, 1, e.Bulk(p.shader), uint32(len(p.shader)))
	e.Record(gfx3d.GpuResPipeline, pipelineV2, 0, shaderV2, 1)
	e.Record(gfx3d.GpuResBuffer, uniformsV2, uint32(len(p.uniforms)), gfx3d.GpuUsageUniform|gfx3d.GpuUsageCopyDst)
	if p.skins != nil {
		p.skins.createResources(e)
	}
	p.createFrameGroup(e, frameGroupV2, pipelineV2)
	e.Record(gfx3d.GpuResBuffer, materialsV2, uint32(len(p.materials)), gfx3d.GpuUsageUniform|gfx3d.GpuUsageCopyDst)
	if len(p.textures) != 0 {
		p.createTextureGroups(e)
	} else {
		entry := e.BulkWords(0, gfx3d.GpuBindingUniform, materialsV2, 0, p.materialSize, 1)
		e.Record(gfx3d.GpuResBindGroup, materialGroupV2, pipelineV2, 1, 1, entry)
	}
	e.Record(gfx3d.GpuResTexture, depthV2, p.surface.SurfaceWidth, p.surface.SurfaceHeight, 1, gfx3d.GpuFormatDepth24Plus, gfx3d.GpuTextureAttachment, 1, 1)
	e.Record(gfx3d.GpuResTextureView, depthViewV2, depthV2, gfx3d.GpuView2D, gfx3d.GpuFormatDepth24Plus, 0, 1, 0, 1)
}
