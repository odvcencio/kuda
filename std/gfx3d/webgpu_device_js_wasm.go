package gfx3d

import (
	"fmt"
	"syscall/js"
	"unicode/utf8"
)

// WGPUPlayer validates all handles, ranges and wire enums before calling the
// adapter. KGPU usage bits match WebGPU's buffer and texture usage flags.
type browserGPU struct {
	device, context, queue, upload js.Value
	storageAlignment               uint32
	surfaceViewFormat              string
}

type webResource struct {
	value      js.Value
	owned      bool
	format     uint32
	autoLayout bool
}

func (r *webResource) Destroy() {
	if r.owned && !r.value.IsUndefined() {
		webCommand(r.value, "destroy")
	}
	// Shader modules, pipelines, views, samplers and bind groups are collected
	// by the browser. Never destroy the canvas's current texture.
	r.value = js.Undefined()
}

func webValue(r ReplayResource) js.Value { return r.(*webResource).value }

// syscall/js reports synchronous Web IDL exceptions as panics. Return them
// at the exact replay opcode so WGPUPlayer can unwind the current frame.
func webCall(receiver js.Value, name string, args ...any) (v js.Value, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("WebGPU %s: %v", name, x)
		}
	}()
	return receiver.Call(name, args...), nil
}

func webCommand(receiver js.Value, name string, args ...any) error {
	_, err := webCall(receiver, name, args...)
	return err
}

func webObject(receiver js.Value, name string, args ...any) (js.Value, error) {
	obj, err := webCall(receiver, name, args...)
	if err == nil && obj.Type() != js.TypeObject {
		err = fmt.Errorf("WebGPU %s returned no object", name)
	}
	return obj, err
}

func webCreate(receiver js.Value, name string, desc map[string]any) (ReplayResource, error) {
	obj, err := webObject(receiver, name, desc)
	if err != nil {
		return nil, err
	}
	return &webResource{value: obj, owned: name == "createBuffer" || name == "createTexture"}, nil
}

var webFormats = [...]string{"", "rgba8unorm", "bgra8unorm", "rgba16float", "r32uint", "depth24plus", "depth24plus-stencil8", "depth32float", "rgba8unorm-srgb", "bgra8unorm-srgb"}
var webCompares = [...]string{"always", "never", "less", "less-equal", "equal", "greater", "greater-equal", "not-equal", "always"}

func (d *browserGPU) CreateBuffer(size, usage uint32) (ReplayResource, error) {
	if usage&GpuUsageMapRead != 0 && usage&^(GpuUsageMapRead|GpuUsageCopyDst) != 0 ||
		usage&GpuUsageMapWrite != 0 && usage&^(GpuUsageMapWrite|GpuUsageCopySrc) != 0 {
		return nil, fmt.Errorf("invalid WebGPU map usage")
	}
	return webCreate(d.device, "createBuffer", map[string]any{"size": size, "usage": usage})
}

func (d *browserGPU) CreateShaderModule(code []byte) (ReplayResource, error) {
	if !utf8.Valid(code) {
		return nil, fmt.Errorf("expected UTF-8 WGSL")
	}
	return webCreate(d.device, "createShaderModule", map[string]any{"code": string(code)})
}

func (d *browserGPU) CreateTexture(width, height, layers, format, usage, mips, samples uint32) (ReplayResource, error) {
	if samples > 1 && (usage&GpuTextureAttachment == 0 || usage&GpuTextureStorage != 0) {
		return nil, fmt.Errorf("invalid multisample usage")
	}
	r, err := webCreate(d.device, "createTexture", map[string]any{
		"size": []any{width, height, layers}, "format": webFormats[format], "usage": usage, "mipLevelCount": mips, "sampleCount": samples,
	})
	if err == nil {
		r.(*webResource).format = format
	}
	return r, err
}

func (d *browserGPU) CreateTextureView(texture ReplayResource, dimension, format, mip, mips, layer, layers uint32) (ReplayResource, error) {
	dim := [...]string{"", "2d", "2d-array", "cube", "cube-array"}
	r, err := webCreate(webValue(texture), "createView", map[string]any{
		"dimension": dim[dimension], "format": webFormats[format], "baseMipLevel": mip, "mipLevelCount": mips,
		"baseArrayLayer": layer, "arrayLayerCount": layers,
	})
	if err == nil {
		r.(*webResource).format = format
	}
	return r, err
}

func (d *browserGPU) CreateSampler(mag, min, mip, u, v, w, compare, anisotropy uint32) (ReplayResource, error) {
	if anisotropy > 1 && (mag == 0 || min == 0 || mip == 0) {
		return nil, fmt.Errorf("anisotropic sampling requires linear filters")
	}
	filter := [...]string{"nearest", "linear"}
	address := [...]string{"clamp-to-edge", "repeat", "mirror-repeat"}
	desc := map[string]any{
		"magFilter": filter[mag], "minFilter": filter[min], "mipmapFilter": filter[mip],
		"addressModeU": address[u], "addressModeV": address[v], "addressModeW": address[w], "maxAnisotropy": max(1, anisotropy),
	}
	if compare != CompareDisabled {
		desc["compare"] = webCompares[compare]
	}
	return webCreate(d.device, "createSampler", desc)
}

func (d *browserGPU) AcquireSurfaceView() (ReplayResource, error) {
	tex, err := webObject(d.context, "getCurrentTexture")
	if err != nil {
		return nil, err
	}
	view := map[string]any{}
	if d.surfaceViewFormat != "" {
		view["format"] = d.surfaceViewFormat
	}
	return webCreate(tex, "createView", view)
}

func (d *browserGPU) Queue() ReplayQueue { return d }

// writeBuffer and writeTexture synchronously copy the supplied bytes. Reuse
// one Uint8Array for successive bulk transfers, including subsequent frames.
func (d *browserGPU) stage(data []byte) (js.Value, error) {
	if d.upload.IsUndefined() || d.upload.Length() < len(data) {
		d.upload = js.Global().Get("Uint8Array").New(len(data))
	}
	if js.CopyBytesToJS(d.upload, data) != len(data) {
		return js.Value{}, fmt.Errorf("short WebGPU upload")
	}
	return d.upload, nil
}

func (d *browserGPU) WriteBuffer(buffer ReplayResource, offset uint32, data []byte) error {
	b, err := d.stage(data)
	if err != nil {
		return err
	}
	return webCommand(d.queue, "writeBuffer", webValue(buffer), offset, b, 0, len(data))
}

func textureCopy(texture ReplayResource, mip, layer uint32) map[string]any {
	return map[string]any{"texture": webValue(texture), "mipLevel": mip, "origin": []any{0, 0, layer}}
}

func (d *browserGPU) WriteTextureLevelLayer(texture ReplayResource, mip, layer, width, height, rowBytes, rows uint32, data []byte) error {
	if isDepthFormat(texture.(*webResource).format) {
		return fmt.Errorf("unsupported WebGPU depth upload")
	}
	b, err := d.stage(data)
	if err != nil {
		return err
	}
	return webCommand(d.queue, "writeTexture", textureCopy(texture, mip, layer), b.Call("subarray", 0, len(data)),
		map[string]any{"bytesPerRow": rowBytes, "rowsPerImage": rows}, []any{width, height, 1})
}

func (d *browserGPU) Submit(encoder ReplayCommandEncoder) error {
	cmd, err := webObject(encoder.(webEncoder).value, "finish")
	if err != nil {
		return err
	}
	return webCommand(d.queue, "submit", []any{cmd})
}
