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
	if len(config.Objects) == 0 && len(p.fresnel) == 0 {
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
	// A translucent Fresnel object uses the same depth-tested, non-writing
	// pipeline. Explicitly naming it in Objects does not add a second draw.
	count := len(config.Objects)
	for id := range p.fresnel {
		if !selected[id] {
			count++
			selected[id] = true
		}
	}
	o := &depthOverlayV2{pipeline: p.nextSlot(), first: len(selected) - count, order: make([]int, len(selected))}
	// Count hidden objects and empty streams too. Each overlay needs a
	// group for its pipeline, but can reuse the original view and sampler.
	groups := make(map[uint32]uint32)
	ordinary, overlay := 0, o.first
	for i := range p.ranges {
		r := &p.ranges[i]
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
	p.overlay = o
	if err := p.checkSetupLimits("overlay"); err != nil {
		return err
	}
	d := manifest.Pipelines[0]
	state := *d.WebGPU
	state.DepthCompare, state.DepthWrite, state.DepthBias = gfx3d.CompareLessEqual, false, config.Bias
	d.ID, d.WebGPU = 2, &state
	manifest.Pipelines = append(manifest.Pipelines, d)
	return nil
}

func (p *BrowserPlanV2) createOverlayResources(e *gfx3d.GPUCommandEncoderV2) {
	o := p.overlay
	e.Record(gfx3d.GpuResPipeline, o.pipeline, 0, shaderV2, 2)
	p.createFrameGroup(e, o.pipeline+1, o.pipeline)
	for i, view := range o.views {
		entries := []uint32{0, gfx3d.GpuBindingUniform, materialsV2, 0, p.materialSize, 1}
		if view != 0 {
			entries = append(entries,
				1, gfx3d.GpuBindingView, view, 0, 0, 0,
				2, gfx3d.GpuBindingSampler, baseColorSamplerV2, 0, 0, 0)
		}
		e.Record(gfx3d.GpuResBindGroup, o.pipeline+2+uint32(i), o.pipeline, 1, uint32(len(entries)/6), e.BulkWords(entries...))
	}
}
