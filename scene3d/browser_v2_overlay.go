package scene3d

import (
	"fmt"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// BrowserDepthOverlayV2 draws the selected meshes after the rest of the
// scene, preserving scene order within both groups. Overlays test less-or-equal
// and never write depth. A small negative bias can help coplanar decals.
type BrowserDepthOverlayV2 struct {
	Objects []ObjectID
	Bias    gfx3d.WebGPUDepthBias
}

type depthOverlayV2 struct {
	order    []int
	first    int
	pipeline uint32
	views    []uint32 // one per material group, zero for an untextured plan
}

// The extra pipeline, frame group and material groups occupy consecutive
// slots after the ordinary resources. The transient surface follows them.
func (o *depthOverlayV2) nextSlot() uint32 { return o.pipeline + 2 + uint32(len(o.views)) }

func (p *BrowserPlanV2) snapshotOverlay(config BrowserDepthOverlayV2, manifest *gfx3d.ManifestOptions) error {
	if len(config.Objects) == 0 {
		if config.Bias != (gfx3d.WebGPUDepthBias{}) {
			return fmt.Errorf("scene3d: depth bias requires overlay objects")
		}
		return nil
	}
	selected := make([]bool, len(p.ranges))
	for _, id := range config.Objects {
		if id < 0 || int(id) >= len(selected) || selected[id] {
			return fmt.Errorf("scene3d: invalid or duplicate overlay object %d", id)
		}
		selected[id] = true
	}
	o := &depthOverlayV2{pipeline: firstSurfaceV2, first: len(selected) - len(config.Objects), order: make([]int, len(selected))}
	if len(p.textures) != 0 {
		o.pipeline = textureHandleV2(len(p.textures))
	}
	// Count hidden objects and empty streams too. Each overlay needs a
	// group for its pipeline, but can reuse the original view and sampler.
	groups := make(map[uint32]uint32)
	ordinary, overlay := 0, o.first
	draws, streams := uint64(4*len(p.ranges)), uint64(0)
	for i := range p.ranges {
		r := &p.ranges[i]
		if r.indexCount != 0 {
			draws++
		}
		if r.capacity != 0 {
			streams++
		}
		if !selected[i] {
			o.order[ordinary] = i
			ordinary++
			continue
		}
		o.order[overlay] = i
		overlay++
		var view uint32
		if len(p.textures) != 0 {
			view = r.materialGroup - 1 // texture, view, material group
		}
		group, found := groups[view]
		if !found {
			group = o.nextSlot()
			groups[view] = group
			o.views = append(o.views, view)
		}
		r.materialGroup = group
	}
	// Setup adds a pipeline, frame group, material groups and one switch.
	setup := uint64(19+3+len(o.views)) + p.textureRecordCount()
	if p.instanceStride != 0 {
		setup += 3
	}
	limits := gfx3d.DefaultDeviceLimits()
	if draws+max(setup, 9+streams) > uint64(limits.MaxRecords) || o.nextSlot()-(1<<16) > limits.MaxLiveResources {
		return fmt.Errorf("scene3d: overlay exceeds GPU v2 limits")
	}
	if p.setupBytes(draws+setup, len(o.views)) > uint64(limits.MaxFrameBytes) {
		return fmt.Errorf("scene3d: overlay exceeds GPU v2 frame size")
	}
	d := manifest.Pipelines[0]
	state := *d.WebGPU
	state.DepthCompare, state.DepthWrite, state.DepthBias = gfx3d.CompareLessEqual, false, config.Bias
	d.ID, d.WebGPU = 2, &state
	manifest.Pipelines = append(manifest.Pipelines, d)
	p.overlay = o
	return nil
}

func (o *depthOverlayV2) createResources(e *gfx3d.GPUCommandEncoderV2) {
	e.Record(gfx3d.GpuResPipeline, o.pipeline, 0, shaderV2, 2)
	frame := e.BulkWords(0, gfx3d.GpuBindingUniform, uniformsV2, 0, 128, 1)
	e.Record(gfx3d.GpuResBindGroup, o.pipeline+1, o.pipeline, 0, 1, frame)
	for i, view := range o.views {
		entries := []uint32{0, gfx3d.GpuBindingUniform, materialsV2, 0, 64, 1}
		if view != 0 {
			entries = append(entries,
				1, gfx3d.GpuBindingView, view, 0, 0, 0,
				2, gfx3d.GpuBindingSampler, baseColorSamplerV2, 0, 0, 0)
		}
		e.Record(gfx3d.GpuResBindGroup, o.pipeline+2+uint32(i), o.pipeline, 1, uint32(len(entries)/6), e.BulkWords(entries...))
	}
}
