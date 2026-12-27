package gfx3d

import (
	"fmt"
	"syscall/js"
)

func (d *browserGPU) layout(p PipelineDescriptor) (any, error) {
	if p.WebGPU == nil || len(p.WebGPU.BindGroups) == 0 {
		return "auto", nil
	}
	sizes := map[[2]uint32]uint32{}
	for _, s := range p.MinBindingSizes {
		sizes[[2]uint32{s.Group, s.Binding}] = s.Size
	}
	groups := make([]any, len(p.WebGPU.BindGroups))
	for i, group := range p.WebGPU.BindGroups {
		entries := make([]any, len(group))
		for j, e := range group {
			entry := map[string]any{"binding": e.Binding, "visibility": e.Visibility}
			switch e.Kind {
			case GpuBindingView:
				view := map[string]any{}
				if e.ViewDimension != 0 {
					view["viewDimension"] = [...]string{"", "2d", "2d-array", "cube", "cube-array"}[e.ViewDimension]
				}
				if e.StorageFormat != 0 {
					view["format"] = webFormats[e.StorageFormat]
					view["access"] = e.StorageAccess
					entry["storageTexture"] = view
				} else {
					if e.SampleType != "" {
						view["sampleType"] = e.SampleType
					}
					entry["texture"] = view
				}
			case GpuBindingSampler:
				sampler := map[string]any{}
				if e.SamplerType != "" {
					sampler["type"] = e.SamplerType
				}
				entry["sampler"] = sampler
			default:
				kind := [...]string{"", "uniform", "read-only-storage", "storage"}
				entry["buffer"] = map[string]any{
					"type": kind[e.Kind], "hasDynamicOffset": e.Dynamic, "minBindingSize": sizes[[2]uint32{uint32(i), e.Binding}],
				}
			}
			entries[j] = entry
		}
		l, err := webObject(d.device, "createBindGroupLayout", map[string]any{"entries": entries})
		if err != nil {
			return nil, err
		}
		groups[i] = l
	}
	return webObject(d.device, "createPipelineLayout", map[string]any{"bindGroupLayouts": groups})
}

func webBlend(mode string) map[string]any {
	src, dst := "one", "one-minus-src-alpha"
	switch mode {
	case "alpha":
		src = "src-alpha"
	case "additive":
		dst = "one"
	}
	return map[string]any{
		"color": map[string]any{"srcFactor": src, "dstFactor": dst},
		"alpha": map[string]any{"srcFactor": "one", "dstFactor": dst},
	}
}

func webRenderState(module js.Value, p PipelineDescriptor, desc map[string]any) {
	s := p.WebGPU
	if s == nil {
		s = &WebGPUState{}
	}
	buffers := make([]any, len(s.VertexBuffers))
	for i, v := range s.VertexBuffers {
		mode := "vertex"
		if v.Instance {
			mode = "instance"
		}
		attrs := make([]any, len(v.Attributes))
		for j, a := range v.Attributes {
			attrs[j] = map[string]any{"shaderLocation": a.Location, "offset": a.Offset, "format": a.Format}
		}
		buffers[i] = map[string]any{"arrayStride": p.VertexStrides[i], "stepMode": mode, "attributes": attrs}
	}
	desc["vertex"] = map[string]any{"module": module, "entryPoint": p.VertexEntry, "buffers": buffers}
	if p.FragmentEntry != "" {
		targets := make([]any, len(p.ColorFormats))
		for i, format := range p.ColorFormats {
			target := map[string]any{"format": webFormats[format]}
			if len(s.Blend) != 0 && s.Blend[i] != "" {
				target["blend"] = webBlend(s.Blend[i])
			}
			targets[i] = target
		}
		desc["fragment"] = map[string]any{"module": module, "entryPoint": p.FragmentEntry, "targets": targets}
	}
	if s.CullMode != "" {
		desc["primitive"] = map[string]any{"cullMode": s.CullMode}
	}
	if p.DepthFormat != 0 {
		depth := map[string]any{
			"format": webFormats[p.DepthFormat], "depthWriteEnabled": s.DepthWrite, "depthCompare": webCompares[s.DepthCompare],
		}
		if b := s.DepthBias; b != (WebGPUDepthBias{}) {
			depth["depthBias"] = b.Constant
			depth["depthBiasSlopeScale"] = b.SlopeScale
			depth["depthBiasClamp"] = b.Clamp
		}
		desc["depthStencil"] = depth
	}
	desc["multisample"] = map[string]any{"count": p.SampleCount}
}

func (d *browserGPU) CreatePipeline(shader ReplayResource, p PipelineDescriptor) (ReplayResource, error) {
	layout, err := d.layout(p)
	if err != nil {
		return nil, err
	}
	desc := map[string]any{"layout": layout}
	create := "createRenderPipeline"
	if p.Kind == 1 {
		create = "createComputePipeline"
		desc["compute"] = map[string]any{"module": webValue(shader), "entryPoint": p.ComputeEntry}
	} else {
		webRenderState(webValue(shader), p, desc)
	}
	r, err := webCreate(d.device, create, desc)
	if err == nil {
		r.(*webResource).autoLayout = layout == "auto"
	}
	return r, err
}

func (d *browserGPU) CreateBindGroup(pipeline ReplayResource, group uint32, bindings []ReplayBinding) (ReplayResource, error) {
	entries := make([]any, len(bindings))
	for i, b := range bindings {
		if b.Dynamic && pipeline.(*webResource).autoLayout {
			return nil, fmt.Errorf("dynamic uniform requires an explicit bind group layout")
		}
		if (b.Kind == GpuBindingReadStorage || b.Kind == GpuBindingStorage) && b.Offset%d.storageAlignment != 0 {
			return nil, fmt.Errorf("misaligned WebGPU storage buffer")
		}
		var r any = webValue(b.Resource)
		if b.Kind <= GpuBindingStorage {
			r = map[string]any{"buffer": r, "offset": b.Offset, "size": b.Size}
		}
		entries[i] = map[string]any{"binding": b.Binding, "resource": r}
	}
	layout, err := webObject(webValue(pipeline), "getBindGroupLayout", group)
	if err != nil {
		return nil, err
	}
	return webCreate(d.device, "createBindGroup", map[string]any{"layout": layout, "entries": entries})
}
