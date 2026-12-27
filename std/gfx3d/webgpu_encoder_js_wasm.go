package gfx3d

import (
	"fmt"
	"syscall/js"
)

type webEncoder struct{ value js.Value }
type webPass struct{ value js.Value }

func (d *browserGPU) CreateCommandEncoder() (ReplayCommandEncoder, error) {
	v, err := webObject(d.device, "createCommandEncoder")
	return webEncoder{v}, err
}

func (e webEncoder) BeginRenderPass(colors []ReplayColor, depth *ReplayDepth, _ uint32) (ReplayRenderPass, error) {
	load := [...]string{"clear", "load"}
	store := [...]string{"store", "discard"}
	attachments := make([]any, len(colors))
	for i, c := range colors {
		a := map[string]any{
			"view": webValue(c.View), "loadOp": load[c.Load], "storeOp": store[c.Store],
		}
		if c.Load == GpuLoadClear {
			a["clearValue"] = []any{c.Clear[0], c.Clear[1], c.Clear[2], c.Clear[3]}
		}
		if c.Resolve != nil {
			a["resolveTarget"] = webValue(c.Resolve)
		}
		attachments[i] = a
	}
	desc := map[string]any{"colorAttachments": attachments}
	if depth != nil {
		// Aspects bits 0..1 select depth/stencil, bits 2..3 make the
		// corresponding aspect read only. WebGPU forbids load/store on those.
		a := map[string]any{"view": webValue(depth.View)}
		if depth.Aspects&5 == 1 {
			a["depthLoadOp"], a["depthStoreOp"] = load[depth.DepthLoad], store[depth.DepthStore]
			if depth.DepthLoad == GpuLoadClear {
				a["depthClearValue"] = depth.DepthClear
			}
		} else {
			a["depthReadOnly"] = true
		}
		if depth.View.(*webResource).format == GpuFormatDepth24PlusStencil8 {
			if depth.Aspects&10 == 2 {
				a["stencilLoadOp"], a["stencilStoreOp"] = load[depth.StencilLoad], store[depth.StencilStore]
				if depth.StencilLoad == GpuLoadClear {
					a["stencilClearValue"] = depth.StencilClear
				}
			} else {
				a["stencilReadOnly"] = true
			}
		}
		desc["depthStencilAttachment"] = a
	}
	v, err := webObject(e.value, "beginRenderPass", desc)
	return webPass{v}, err
}

func (e webEncoder) BeginComputePass() (ReplayComputePass, error) {
	v, err := webObject(e.value, "beginComputePass")
	return webPass{v}, err
}

// WebGPU tracks resource transitions between passes on a single encoder.
// The v2 validator has already matched these edges against the manifest.
func (e webEncoder) Barrier(src, dst uint32, edges []ReplayEdge) error { return nil }

func (e webEncoder) CopyTextureToBuffer(texture ReplayResource, mip, layer uint32, buffer ReplayResource, offset, rowBytes, rows, width, height uint32) error {
	if isDepthFormat(texture.(*webResource).format) {
		return fmt.Errorf("unsupported WebGPU depth readback")
	}
	return webCommand(e.value, "copyTextureToBuffer", textureCopy(texture, mip, layer),
		map[string]any{"buffer": webValue(buffer), "offset": offset, "bytesPerRow": rowBytes, "rowsPerImage": rows}, []any{width, height, 1})
}

func (p webPass) SetPipeline(r ReplayResource) error {
	return webCommand(p.value, "setPipeline", webValue(r))
}
func (p webPass) SetBindGroupDynamic(group uint32, bg ReplayResource, offsets []uint32) error {
	if len(offsets) == 0 {
		return webCommand(p.value, "setBindGroup", group, webValue(bg))
	}
	dynamic := make([]any, len(offsets))
	for i, v := range offsets {
		dynamic[i] = v
	}
	return webCommand(p.value, "setBindGroup", group, webValue(bg), dynamic)
}
func (p webPass) End() error { return webCommand(p.value, "end") }
func (p webPass) SetVertexBufferRange(slot uint32, buffer ReplayResource, offset, size uint32) error {
	return webCommand(p.value, "setVertexBuffer", slot, webValue(buffer), offset, size)
}
func (p webPass) SetIndexBufferRange(buffer ReplayResource, format, offset, size uint32) error {
	kind := [...]string{"uint16", "uint32"}
	return webCommand(p.value, "setIndexBuffer", webValue(buffer), kind[format], offset, size)
}
func (p webPass) Draw(vertices, instances, firstVertex, firstInstance uint32) error {
	return webCommand(p.value, "draw", vertices, instances, firstVertex, firstInstance)
}
func (p webPass) DrawIndexed(indices, instances, firstIndex uint32, baseVertex int32, firstInstance uint32) error {
	return webCommand(p.value, "drawIndexed", indices, instances, firstIndex, baseVertex, firstInstance)
}
func (p webPass) DrawIndirect(buffer ReplayResource, offset uint32) error {
	return webCommand(p.value, "drawIndirect", webValue(buffer), offset)
}
func (p webPass) DrawIndexedIndirect(buffer ReplayResource, offset uint32) error {
	return webCommand(p.value, "drawIndexedIndirect", webValue(buffer), offset)
}
func (p webPass) SetViewport(x, y, width, height, minDepth, maxDepth float32) error {
	return webCommand(p.value, "setViewport", x, y, width, height, minDepth, maxDepth)
}
func (p webPass) SetScissorRect(x, y, width, height uint32) error {
	return webCommand(p.value, "setScissorRect", x, y, width, height)
}
func (p webPass) SetStencilReference(reference uint32) error {
	return webCommand(p.value, "setStencilReference", reference)
}
func (p webPass) Dispatch(x, y, z uint32) error {
	return webCommand(p.value, "dispatchWorkgroups", x, y, z)
}
func (p webPass) DispatchIndirect(buffer ReplayResource, offset uint32) error {
	return webCommand(p.value, "dispatchWorkgroupsIndirect", webValue(buffer), offset)
}
