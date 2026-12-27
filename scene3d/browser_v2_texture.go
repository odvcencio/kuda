package scene3d

import (
	"fmt"
	"slices"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// RGBA8Texture holds tightly packed RGBA bytes. Base color uses sRGB with
// straight linear alpha. ORM uses linear channels. UV (0, 0) is the top left.
// The browser plan uses linear filtering and clamps both axes to the edge.
// Each mip level has its own descriptor.
type RGBA8Texture struct {
	Width, Height uint32
	Pixels        []byte
}

// A textured plan uses the old surface slot for one shared sampler. Each
// color-only image owns three slots: texture, view and material group.
// With ORM, each image gets a texture and a view. Shared pairs of views
// get separate group slots after all images, in first-use order.
const baseColorSamplerV2 = firstSurfaceV2

func textureHandleV2(i int) uint32 { return baseColorSamplerV2 + 1 + 3*uint32(i) }

type materialViewsV2 struct{ color, orm uint32 }
type ormBindingsV2 struct {
	firstLinear int
	pairs       []materialViewsV2
}

func (p *BrowserPlanV2) textureHandle(i int) uint32 {
	if p.orm == nil {
		return textureHandleV2(i)
	}
	return baseColorSamplerV2 + 1 + 2*uint32(i)
}

func (p *BrowserPlanV2) textureFormat(i int) uint32 {
	if p.orm != nil && i >= p.orm.firstLinear {
		return gfx3d.GpuFormatRGBA8
	}
	return gfx3d.GpuFormatRGBA8SRGB
}

func uploadSizeV2(data []byte) uint64 { return (uint64(len(data)) + 15) &^ 15 }

func validateTextureV2(id ObjectID, base *RGBA8Texture, levels []RGBA8Texture) error {
	// Bound each axis by WebGPU's default 2D limit before multiplying.
	if base == nil || base.Width == 0 || base.Height == 0 || base.Width > 8192 || base.Height > 8192 ||
		uint64(len(base.Pixels)) != 4*uint64(base.Width)*uint64(base.Height) {
		return fmt.Errorf("scene3d: invalid RGBA8 texture for object %d", id)
	}
	w, h := base.Width, base.Height
	for i, level := range levels {
		if w == 1 && h == 1 {
			return fmt.Errorf("scene3d: object %d mip level %d follows 1x1", id, i+1)
		}
		w, h = max(1, w/2), max(1, h/2)
		n := 4 * uint64(w) * uint64(h)
		if level.Width != w || level.Height != h || uint64(len(level.Pixels)) != n {
			return fmt.Errorf("scene3d: object %d mip level %d: got %dx%d and %d bytes, want %dx%d and %d bytes", id, i+1, level.Width, level.Height, len(level.Pixels), w, h, n)
		}
	}
	return nil
}

// The shared sampler replaces the original material group in the setup
// budget. Staged images need only the views and groups at setup.
func (p *BrowserPlanV2) textureRecordCount() uint64 {
	groups := len(p.textures)
	if p.orm != nil {
		groups = len(p.orm.pairs)
	}
	n := uint64(len(p.textures) + groups)
	if p.staging != nil {
		return n
	}
	n += 2 * uint64(len(p.textures))
	for _, levels := range p.mipmaps {
		n += uint64(len(levels))
	}
	return n
}

// Reserve setup and delta records for all draws, including hidden objects
// and empty streams. Each extra pipeline has a separate set of groups.
func (p *BrowserPlanV2) checkSetupLimits(feature string) error {
	limits := gfx3d.DefaultDeviceLimits()
	setup, delta := 19+p.textureRecordCount(), uint64(8)
	if p.instanceStride != 0 {
		setup += 3
	}
	if p.skins != nil {
		setup += 4 // create and upload both storage buffers
	}
	groups := 0
	if p.overlay != nil {
		groups = len(p.overlay.views)
		setup += uint64(3 + groups)
		delta++
	}
	draws := uint64(4 * len(p.ranges))
	for i, r := range p.ranges {
		if r.indexCount != 0 {
			draws++
		}
		if r.capacity != 0 {
			delta++
		}
		if p.skins != nil && p.skins.ranges[i].end != 0 {
			delta++
		}
	}
	if draws+max(setup, delta) > uint64(limits.MaxRecords) || p.nextSlot()-(1<<16) > limits.MaxLiveResources {
		return fmt.Errorf("scene3d: %s exceeds GPU v2 resource or record limits", feature)
	}
	if p.setupBytes(draws+setup, groups) > uint64(limits.MaxFrameBytes) {
		return fmt.Errorf("scene3d: %s exceeds GPU v2 frame size", feature)
	}
	return nil
}

// Reserve 48 bytes per command, two aligned offsets per draw and two
// attachments. Each pipeline has a frame group and its own material groups.
// Groups use 24 bytes per binding rounded up to 16 bytes for the whole group.
func (p *BrowserPlanV2) setupBytes(records uint64, overlayGroups int) uint64 {
	size := 96 + 48*records + uint64(32*len(p.ranges)+64+32)
	if overlayGroups != 0 {
		size += 32
	}
	if s := p.skins; s != nil {
		size += s.storageBytes + 48 // frame group grows from 32 to 80
		if overlayGroups != 0 {
			size += 48
		}
	}
	if p.orm != nil {
		size += 96 * uint64(len(p.orm.pairs)+overlayGroups)
	} else if len(p.textures) == 0 {
		size += 32 * uint64(1+overlayGroups)
	} else {
		size += 80 * uint64(len(p.textures)+overlayGroups)
	}
	for _, data := range [][]byte{p.vertices, p.indices, p.instances, p.shader, p.uniforms, p.materials} {
		size += uploadSizeV2(data)
	}
	if p.staging != nil {
		return size
	}
	for i, image := range p.textures {
		size += uploadSizeV2(image.Pixels)
		for _, level := range p.mipmaps[i] {
			size += uploadSizeV2(level.Pixels)
		}
	}
	return size
}

// Assign one view per distinct image in draw order, including hidden objects.
// A missing image gets an identity texel. An explicitly nil image is invalid.
func (p *BrowserPlanV2) snapshotViews(src map[ObjectID]*RGBA8Texture, mipmaps map[*RGBA8Texture][]RGBA8Texture) (map[*RGBA8Texture]uint32, error) {
	for id, tex := range src {
		if id < 0 || int(id) >= len(p.ranges) || tex == nil {
			return nil, fmt.Errorf("scene3d: invalid texture or object %d", id)
		}
	}
	views := make(map[*RGBA8Texture]uint32)
	for i := range p.ranges {
		key := src[ObjectID(i)]
		if _, ok := views[key]; ok {
			continue
		}
		tex := key
		if tex == nil {
			tex = &RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{255, 255, 255, 255}}
		}
		levels := mipmaps[tex]
		if err := validateTextureV2(ObjectID(i), tex, levels); err != nil {
			return nil, err
		}
		index := len(p.textures)
		if len(levels) != 0 {
			if p.mipmaps == nil {
				p.mipmaps = make(map[int][]RGBA8Texture)
			}
			p.mipmaps[index] = levels
		}
		views[key] = p.textureHandle(index) + 1
		p.textures = append(p.textures, *tex)
	}
	return views, nil
}

func (p *BrowserPlanV2) snapshotTextures(src, orm map[ObjectID]*RGBA8Texture, mipmaps map[*RGBA8Texture][]RGBA8Texture) error {
	if len(src) == 0 && len(orm) == 0 && len(mipmaps) == 0 {
		return nil
	}
	if len(orm) != 0 {
		p.orm = &ormBindingsV2{}
	}
	colors, err := p.snapshotViews(src, mipmaps)
	if err != nil {
		return err
	}
	var linear map[*RGBA8Texture]uint32
	if p.orm != nil {
		p.orm.firstLinear = len(p.textures)
		linear, err = p.snapshotViews(orm, mipmaps)
		if err != nil {
			return err
		}
	}
	for key := range mipmaps {
		if key == nil || colors[key] == 0 && linear[key] == 0 {
			return fmt.Errorf("scene3d: mipmaps supplied for unknown texture")
		}
	}
	groups := make(map[materialViewsV2]uint32)
	for i := range p.ranges {
		id := ObjectID(i)
		color := colors[src[id]]
		if p.orm == nil {
			p.ranges[i].materialGroup = color + 1
			continue
		}
		pair := materialViewsV2{color, linear[orm[id]]}
		group, ok := groups[pair]
		if !ok {
			group = p.textureHandle(len(p.textures)) + uint32(len(p.orm.pairs))
			groups[pair] = group
			p.orm.pairs = append(p.orm.pairs, pair)
		}
		p.ranges[i].materialGroup = group
	}

	// Reserve the full setup frame before copying any images. Count hidden
	// and initially empty draws too.
	if err := p.checkSetupLimits("texture setup"); err != nil {
		return err
	}
	if p.staging != nil {
		if err := p.partitionTextures(gfx3d.DefaultDeviceLimits()); err != nil {
			return err
		}
	}
	for i := range p.textures {
		p.textures[i].Pixels = slices.Clone(p.textures[i].Pixels)
	}
	for i, levels := range p.mipmaps {
		chain := slices.Clone(levels)
		for j := range chain {
			chain[j].Pixels = slices.Clone(chain[j].Pixels)
		}
		p.mipmaps[i] = chain
	}
	return nil
}

func (p *BrowserPlanV2) uploadTexture(e *gfx3d.GPUCommandEncoderV2, i int) {
	h := p.textureHandle(i)
	tex, levels := p.textures[i], p.mipmaps[i]
	count := uint32(1 + len(levels))
	e.Record(gfx3d.GpuResTexture, h, tex.Width, tex.Height, 1, p.textureFormat(i), gfx3d.GpuTextureBinding|gfx3d.GpuTextureCopyDst, count, 1)
	for level := range count {
		if level != 0 {
			tex = levels[level-1]
		}
		e.Record(gfx3d.GpuOpWriteTexture, h, level, 0, tex.Width, tex.Height, 4*tex.Width, tex.Height, e.Bulk(tex.Pixels), uint32(len(tex.Pixels)))
	}
}

func (p *BrowserPlanV2) createTextureGroups(e *gfx3d.GPUCommandEncoderV2) {
	filter := uint32(gfx3d.GpuFilterNearest)
	if len(p.mipmaps) != 0 {
		filter = gfx3d.GpuFilterLinear
	}
	e.Record(gfx3d.GpuResSampler, baseColorSamplerV2, gfx3d.GpuFilterLinear, gfx3d.GpuFilterLinear, filter,
		gfx3d.GpuAddressClamp, gfx3d.GpuAddressClamp, gfx3d.GpuAddressClamp, gfx3d.CompareDisabled, 1)
	for i := range p.textures {
		h := p.textureHandle(i)
		count := uint32(1 + len(p.mipmaps[i]))
		if p.staging == nil {
			p.uploadTexture(e, i)
		}
		e.Record(gfx3d.GpuResTextureView, h+1, h, gfx3d.GpuView2D, p.textureFormat(i), 0, count, 0, 1)
		if p.orm == nil {
			p.createMaterialGroup(e, h+2, pipelineV2, materialViewsV2{color: h + 1})
		}
	}
	if p.orm != nil {
		first := p.textureHandle(len(p.textures))
		for i, pair := range p.orm.pairs {
			p.createMaterialGroup(e, first+uint32(i), pipelineV2, pair)
		}
	}
}

func (p *BrowserPlanV2) createMaterialGroup(e *gfx3d.GPUCommandEncoderV2, handle, pipeline uint32, views materialViewsV2) {
	entries := [24]uint32{
		0, gfx3d.GpuBindingUniform, materialsV2, 0, p.materialSize, 1,
		1, gfx3d.GpuBindingView, views.color, 0, 0, 0,
		2, gfx3d.GpuBindingSampler, baseColorSamplerV2, 0, 0, 0,
		3, gfx3d.GpuBindingView, views.orm, 0, 0, 0,
	}
	count := 1
	if views.orm != 0 {
		count = 4
	} else if views.color != 0 {
		count = 3
	}
	e.Record(gfx3d.GpuResBindGroup, handle, pipeline, 1, uint32(count), e.BulkWords(entries[:6*count]...))
}
