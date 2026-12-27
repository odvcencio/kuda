package scene3d

import (
	"fmt"
	"slices"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// RGBA8Texture holds tightly packed rows of sRGB color with straight, linear
// alpha. UV (0, 0) is the top left. The browser plan samples one mip level
// with linear filtering and clamps both axes to the edge.
type RGBA8Texture struct {
	Width, Height uint32
	Pixels        []byte
}

// A textured plan uses the old surface slot for one shared sampler. Each
// image then owns three consecutive slots: texture, view and material group.
const baseColorSamplerV2 = firstSurfaceV2

func textureHandleV2(i int) uint32 { return baseColorSamplerV2 + 1 + 3*uint32(i) }

func (p *BrowserPlanV2) snapshotTextures(src map[ObjectID]*RGBA8Texture) error {
	if len(src) == 0 {
		return nil
	}
	for id, tex := range src {
		if id < 0 || int(id) >= len(p.ranges) {
			return fmt.Errorf("scene3d: texture supplied for unknown object %d", id)
		}
		// Bound each axis by WebGPU's default 2D limit before multiplying.
		if tex == nil || tex.Width == 0 || tex.Height == 0 || tex.Width > 8192 || tex.Height > 8192 ||
			uint64(len(tex.Pixels)) != 4*uint64(tex.Width)*uint64(tex.Height) {
			return fmt.Errorf("scene3d: invalid RGBA8 texture for object %d", id)
		}
	}

	// Assign handles in draw order, including currently hidden draws. Only a
	// mixed scene needs a white texel for untextured material colors.
	white := RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{255, 255, 255, 255}}
	groups := make(map[*RGBA8Texture]uint32)
	var pixels uint64
	for i := range p.ranges {
		tex := src[ObjectID(i)]
		if tex == nil {
			tex = &white
		}
		group, ok := groups[tex]
		if !ok {
			group = textureHandleV2(len(p.textures)) + 2
			groups[tex] = group
			p.textures = append(p.textures, *tex)
			pixels += (uint64(len(tex.Pixels)) + 15) &^ 15
		}
		p.ranges[i].materialGroup = group
	}

	// Reserve the full setup frame before copying any images. The sampler
	// replaces the old material group. Each image adds four commands and
	// three six-word bindings. Count hidden and initially empty draws too.
	limits := gfx3d.DefaultDeviceLimits()
	records := uint64(19 + 4*len(p.ranges) + 4*len(p.textures))
	if p.instanceStride != 0 {
		records += 3
	}
	for _, r := range p.ranges {
		if r.indexCount != 0 {
			records++
		}
	}
	if records > uint64(limits.MaxRecords) || textureHandleV2(len(p.textures))-(1<<16) > limits.MaxLiveResources {
		return fmt.Errorf("scene3d: textures exceed GPU v2 resource or record limits")
	}
	// The largest command is 48 bytes. Include aligned uploads, two
	// dynamic offsets per draw, the frame group and both attachments.
	size := 96 + 48*records + pixels + uint64(32*len(p.ranges)+80*len(p.textures)+32+64)
	for _, data := range [][]byte{p.vertices, p.indices, p.instances, p.shader, p.uniforms, p.materials} {
		size += (uint64(len(data)) + 15) &^ 15
	}
	if size > uint64(limits.MaxFrameBytes) {
		return fmt.Errorf("scene3d: textures exceed GPU v2 frame size")
	}
	for i := range p.textures {
		p.textures[i].Pixels = slices.Clone(p.textures[i].Pixels)
	}
	return nil
}

func (p *BrowserPlanV2) createTextureGroups(e *gfx3d.GPUCommandEncoderV2) {
	e.Record(gfx3d.GpuResSampler, baseColorSamplerV2, gfx3d.GpuFilterLinear, gfx3d.GpuFilterLinear, gfx3d.GpuFilterNearest,
		gfx3d.GpuAddressClamp, gfx3d.GpuAddressClamp, gfx3d.GpuAddressClamp, gfx3d.CompareDisabled, 1)
	const format = gfx3d.GpuFormatRGBA8SRGB
	for i, tex := range p.textures {
		h := textureHandleV2(i)
		e.Record(gfx3d.GpuResTexture, h, tex.Width, tex.Height, 1, format, gfx3d.GpuTextureBinding|gfx3d.GpuTextureCopyDst, 1, 1)
		e.Record(gfx3d.GpuOpWriteTexture, h, 0, 0, tex.Width, tex.Height, 4*tex.Width, tex.Height, e.Bulk(tex.Pixels), uint32(len(tex.Pixels)))
		e.Record(gfx3d.GpuResTextureView, h+1, h, gfx3d.GpuView2D, format, 0, 1, 0, 1)
		entries := e.BulkWords(
			0, gfx3d.GpuBindingUniform, materialsV2, 0, 64, 1,
			1, gfx3d.GpuBindingView, h+1, 0, 0, 0,
			2, gfx3d.GpuBindingSampler, baseColorSamplerV2, 0, 0, 0)
		e.Record(gfx3d.GpuResBindGroup, h+2, pipelineV2, 1, 3, entries)
	}
}
