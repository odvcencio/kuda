package gfx3d

import (
	"errors"
	"fmt"
	"math"
	"syscall/js"
)

// BrowserWGPUPlayer replays KGPU v2 synchronously on the browser event loop.
// The caller owns the device. The player owns the canvas configuration until
// Close. Submit one frame per presentation. Serialize player operations
// except for WaitForSubmittedWork, which may remain pending independently.
type BrowserWGPUPlayer struct {
	player        *WGPUPlayer
	gpu           *browserGPU
	err           error
	closed        bool
	stopped       chan struct{} // closed once on the first terminal error or Close
	onError       js.Func
	cancelLoss    js.Value
	bridge        js.Value
	replay, reset js.Func
	frame         []byte
}

// NewBrowserWGPUPlayer takes a GPUDevice, a GPUCanvasContext and the surface
// view format sealed in the manifest. GpuFormatRGBA8SRGB and GpuFormatBGRA8SRGB
// select an sRGB view of the corresponding unorm canvas for linear RGB output.
// The canvas backing dimensions (in pixels) are sampled before every replay.
// Pass DeviceLimits{} for defaults or customize a copy of DefaultDeviceLimits.
func NewBrowserWGPUPlayer(device, context js.Value, format uint32, manifest *GraphManifest, limits DeviceLimits) (*BrowserWGPUPlayer, error) {
	if !manifest.valid() {
		return nil, errors.New("WebGPU requires a sealed manifest")
	}
	// WebGPU accepts sRGB only as an alternate view of a canvas texture.
	canvasFormat := format
	switch format {
	case GpuFormatRGBA8, GpuFormatBGRA8, GpuFormatRGBA16Float:
	case GpuFormatRGBA8SRGB:
		canvasFormat = GpuFormatRGBA8
	case GpuFormatBGRA8SRGB:
		canvasFormat = GpuFormatBGRA8
	default:
		return nil, errors.New("unsupported WebGPU canvas format")
	}
	queue := webProperty(device, "queue")
	if device.Type() != js.TypeObject || context.Type() != js.TypeObject || queue.Type() != js.TypeObject ||
		device.Get("lost").Type() != js.TypeObject || device.Get("limits").Type() != js.TypeObject ||
		context.Get("canvas").Type() != js.TypeObject || context.Get("getCurrentTexture").Type() != js.TypeFunction ||
		context.Get("unconfigure").Type() != js.TypeFunction || device.Get("removeEventListener").Type() != js.TypeFunction {
		return nil, errors.New("WebGPU device or canvas context unavailable")
	}
	for _, d := range manifest.pipelines {
		if len(d.VertexStrides) > 0 && d.WebGPU == nil {
			return nil, fmt.Errorf("pipeline %d needs explicit WebGPU vertex attributes", d.ID)
		}
	}
	if limits == (DeviceLimits{}) {
		limits = DefaultDeviceLimits()
	}
	l := device.Get("limits")
	alignment := webUint(l.Get("minUniformBufferOffsetAlignment"))
	storage := webUint(l.Get("minStorageBufferOffsetAlignment"))
	uniform := webUint(l.Get("maxUniformBufferBindingSize"))
	groups := webUint(l.Get("maxComputeWorkgroupsPerDimension"))
	if alignment == 0 || storage == 0 || uniform == 0 || groups == 0 || limits.MinUniformBufferOffsetAlignment == 0 {
		return nil, errors.New("invalid WebGPU device limits")
	}
	limits.MinUniformBufferOffsetAlignment = max(limits.MinUniformBufferOffsetAlignment, alignment)
	if limits.MinUniformBufferOffsetAlignment%alignment != 0 {
		return nil, errors.New("incompatible WebGPU uniform alignment")
	}
	limits.MaxUniformBufferBindingSize = min(limits.MaxUniformBufferBindingSize, uniform)
	limits.MaxWorkgroupsX = min(limits.MaxWorkgroupsX, groups)
	limits.MaxWorkgroupsY = min(limits.MaxWorkgroupsY, groups)
	limits.MaxWorkgroupsZ = min(limits.MaxWorkgroupsZ, groups)

	d := &browserGPU{device: device, queue: queue, context: context, storageAlignment: storage}
	p := &BrowserWGPUPlayer{
		gpu: d, stopped: make(chan struct{}),
		player: NewWGPUPlayer(d, d, manifest, limits, ReplayCapabilities{SurfaceFormat: format, DistinctCompareAlways: true}),
	}
	config := map[string]any{"device": device, "format": webFormats[canvasFormat]}
	if canvasFormat != format {
		d.surfaceViewFormat = webFormats[format]
		config["viewFormats"] = []any{d.surfaceViewFormat}
	}
	if err := webCommand(context, "configure", config); err != nil {
		return nil, err
	}
	p.onError = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !p.closed && p.err == nil {
			p.fail(fmt.Errorf("WebGPU uncaptured error: %s", webErrorMessage(args, true)))
		}
		return nil
	})
	if err := webCommand(device, "addEventListener", "uncapturederror", p.onError); err != nil {
		p.Close()
		return nil, err
	}
	p.watchLoss(device.Get("lost"))
	return p, nil
}

// Error events wrap the error, while loss promises may resolve or reject
// with any value. Reflect.get via webCall also catches a throwing getter.
func webErrorMessage(args []js.Value, event bool) string {
	const fallback = "no message"
	if len(args) == 0 || args[0].Type() != js.TypeObject {
		return fallback
	}
	v := args[0]
	reflect := js.Global().Get("Reflect")
	if event {
		v, _ = webCall(reflect, "get", v, "error")
		if v.Type() != js.TypeObject {
			return fallback
		}
	}
	message, _ := webCall(reflect, "get", v, "message")
	if message.Type() != js.TypeString || message.String() == "" {
		return fallback
	}
	return message.String()
}

func webUint(v js.Value) uint32 {
	if v.Type() != js.TypeNumber {
		return 0
	}
	f := v.Float()
	if f < 0 || f > math.MaxUint32 || f != math.Trunc(f) {
		return 0
	}
	return uint32(f)
}

// Attach Go callbacks only to the race. Calling cancel settles it even if
// the original promise never completes, leaving only native JS handlers.
func webCancelable(work js.Value) (race, cancel js.Value) {
	promise := js.Global().Get("Promise")
	executor := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeFunction {
			cancel = args[0]
		}
		return nil
	})
	stopped := promise.New(executor)
	executor.Release()
	return promise.Call("race", []any{work, stopped}), cancel
}

// A GPUDevice can outlive many canvas sessions.
func (p *BrowserWGPUPlayer) watchLoss(lost js.Value) {
	race, cancel := webCancelable(lost)
	p.cancelLoss = cancel
	var done js.Func
	done = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer done.Release()
		p.cancelLoss = js.Undefined()
		if !p.closed && p.err == nil {
			p.fail(fmt.Errorf("WebGPU device lost: %s", webErrorMessage(args, false)))
		}
		return nil
	})
	race.Call("then", done, done)
}

func (p *BrowserWGPUPlayer) fail(err error) {
	if p.err == nil && !p.closed {
		p.err = err
		close(p.stopped)
		p.player.HandleDeviceLost()
	}
}

// Err reports terminal asynchronous WebGPU errors. Command and stream errors
// are reported directly by Replay and can be retried.
func (p *BrowserWGPUPlayer) Err() error { return p.err }

func (p *BrowserWGPUPlayer) Replay(frame []byte) (FrameReceipt, error) {
	if p.err != nil {
		return FrameReceipt{}, p.err
	}
	if p.closed {
		return FrameReceipt{}, errors.New("closed WebGPU player")
	}
	canvas := p.gpu.context.Get("canvas")
	p.player.caps.SurfaceWidth = webUint(canvas.Get("width"))
	p.player.caps.SurfaceHeight = webUint(canvas.Get("height"))
	return p.player.Replay(frame)
}

func (p *BrowserWGPUPlayer) Reset(epoch uint32) error {
	if p.err != nil {
		return p.err
	}
	err := p.player.Reset(epoch)
	if p.err != nil {
		return p.err // a terminal event interrupted resource destruction
	}
	return err
}

// Bridge returns the cfg.gpuPlayer object for the generated /gpu capability
// bridge. Direct Go users can call Replay without this extra slab copy.
func (p *BrowserWGPUPlayer) Bridge() js.Value {
	if p.closed {
		return js.Undefined()
	}
	if !p.bridge.IsUndefined() {
		return p.bridge
	}
	p.replay = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || !args[0].InstanceOf(js.Global().Get("Uint8Array")) {
			return -22
		}
		n := args[0].Length()
		if n < 96 || uint64(n) > uint64(p.player.limits.MaxFrameBytes) {
			return -22
		}
		if cap(p.frame) < n {
			p.frame = make([]byte, n)
		}
		p.frame = p.frame[:n]
		if js.CopyBytesToGo(p.frame, args[0]) != n {
			return -14
		}
		if _, err := p.Replay(p.frame); err != nil {
			return -5
		}
		return n
	})
	p.reset = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].Type() != js.TypeNumber || float64(webUint(args[0])) != args[0].Float() {
			return -22
		}
		if p.Reset(webUint(args[0])) != nil {
			return -5
		}
		return 0
	})
	p.bridge = js.ValueOf(map[string]any{"replay": p.replay, "reset": p.reset})
	return p.bridge
}

func (p *BrowserWGPUPlayer) Close() {
	if p.closed {
		return
	}
	p.closed = true
	if p.err == nil {
		close(p.stopped)
	}
	p.player.Close()
	if !p.bridge.IsUndefined() {
		p.bridge.Delete("replay")
		p.bridge.Delete("reset")
		p.replay.Release()
		p.reset.Release()
		p.frame = nil
	}
	if !p.cancelLoss.IsUndefined() {
		p.cancelLoss.Invoke()
		p.cancelLoss = js.Undefined()
	}
	webCommand(p.gpu.device, "removeEventListener", "uncapturederror", p.onError)
	p.onError.Release()
	webCommand(p.gpu.context, "unconfigure")
	*p.gpu = browserGPU{}
}
