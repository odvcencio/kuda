package gfx3d

import (
	"strings"
	"syscall/js"
	"testing"
)

type webGPUAcquisition struct {
	*browserDeviceSpy
	gpu, adapter, canvas js.Value
}

func fakeWebGPUAcquisition(t *testing.T, format string) *webGPUAcquisition {
	t.Helper()
	global := js.Global()
	object, promise := global.Get("Object"), global.Get("Promise")
	s := &webGPUAcquisition{browserDeviceSpy: fakeBrowserDevice(t), gpu: object.New(), adapter: object.New()}
	s.canvas = s.context.Get("canvas")
	s.method(s.gpu, "getPreferredCanvasFormat", js.ValueOf(format))
	s.method(s.gpu, "requestAdapter", promise.Call("resolve", s.adapter))
	s.method(s.adapter, "requestDevice", promise.Call("resolve", s.device))
	s.method(s.canvas, "getContext", s.context)
	s.method(s.device, "destroyDevice", js.Undefined())
	s.device.Set("destroy", s.device.Get("destroyDevice"))
	old := object.Call("getOwnPropertyDescriptor", global, "navigator")
	object.Call("defineProperty", global, "navigator", map[string]any{
		"value": map[string]any{"gpu": s.gpu}, "configurable": true,
	})
	t.Cleanup(func() {
		if old.IsUndefined() {
			global.Delete("navigator")
		} else {
			object.Call("defineProperty", global, "navigator", old)
		}
	})
	return s
}

func TestAcquireBrowserWGPU(t *testing.T) {
	for _, tc := range []struct {
		name string
		want uint32
	}{{"bgra8unorm", GpuFormatBGRA8}, {"rgba8unorm", GpuFormatRGBA8}} {
		name, want := tc.name, tc.want
		t.Run(name, func(t *testing.T) {
			s := fakeWebGPUAcquisition(t, name)
			device, ctx, format, err := AcquireBrowserWGPU(s.canvas)
			gpuCheck(t, err)
			if !device.Equal(s.device) || !ctx.Equal(s.context) || format != want {
				t.Fatalf("unexpected acquisition: %v %v %d", device, ctx, format)
			}
			if s.count("requestAdapter") != 1 || s.count("requestDevice") != 1 ||
				s.count("getContext") != 1 || s.args("getContext")[0].String() != "webgpu" || s.count("configure") != 0 {
				t.Fatalf("unexpected acquisition calls: %v", s.calls)
			}
			pipeline := meshPipeline()
			pipeline.ColorFormats[0] = format
			manifest, err := meshManifest(pipeline)
			gpuCheck(t, err)
			player, err := NewBrowserWGPUPlayer(device, ctx, format, manifest, DeviceLimits{})
			gpuCheck(t, err)
			_, err = player.Replay(meshFrame(t, manifest, 1, true, true, 1, 1))
			player.Close()
			gpuCheck(t, err)
			if s.args("configure")[0].Get("format").String() != name || s.count("submit") != 1 ||
				s.count("unconfigure") != 1 || s.count("destroyDevice") != 0 {
				t.Fatal("player did not configure, submit and retire just its own resources")
			}
			device.Call("destroy")
			if s.count("destroyDevice") != 1 {
				t.Fatal("caller did not retain device ownership")
			}
		})
	}
}

func TestAcquireBrowserWGPUFailures(t *testing.T) {
	promise := js.Global().Get("Promise")
	// Invoking Map.clear on a non-Map throws a synchronous TypeError.
	throws := js.Global().Get("Map").Get("prototype").Get("clear")
	for _, tc := range []struct {
		name, want string
		destroys   int
		change     func(*webGPUAcquisition)
	}{
		{"no-navigator", "navigator.gpu", 0, func(s *webGPUAcquisition) { js.Global().Delete("navigator") }},
		{"no-gpu", "navigator.gpu", 0, func(s *webGPUAcquisition) { js.Global().Get("navigator").Set("gpu", nil) }},
		{"no-canvas", "canvas", 0, func(s *webGPUAcquisition) { s.canvas = js.Null() }},
		{"bad-format", "format", 0, func(s *webGPUAcquisition) {
			s.method(s.gpu, "getPreferredCanvasFormat", js.ValueOf("rgba16float"))
		}},
		{"throwing-format", "getPreferredCanvasFormat", 0, func(s *webGPUAcquisition) {
			s.gpu.Set("getPreferredCanvasFormat", throws)
		}},
		{"missing-method", "requestAdapter", 0, func(s *webGPUAcquisition) { s.gpu.Delete("requestAdapter") }},
		{"bad-promise", "requestAdapter", 0, func(s *webGPUAcquisition) {
			s.method(s.gpu, "requestAdapter", js.ValueOf(map[string]any{"then": js.Global().Get("Object")}))
		}},
		{"no-adapter", "requestAdapter", 0, func(s *webGPUAcquisition) {
			s.method(s.gpu, "requestAdapter", promise.Call("resolve", nil))
		}},
		{"adapter-rejected", "denied", 0, func(s *webGPUAcquisition) {
			s.method(s.gpu, "requestAdapter", promise.Call("reject", js.Global().Get("Error").New("denied")))
		}},
		{"device-threw", "requestDevice", 0, func(s *webGPUAcquisition) { s.adapter.Set("requestDevice", throws) }},
		{"device-rejected", "requestDevice", 0, func(s *webGPUAcquisition) {
			s.adapter.Set("requestDevice", promise.Get("reject").Call("bind", promise, js.Null()))
		}},
		{"no-device", "requestDevice", 0, func(s *webGPUAcquisition) {
			s.method(s.adapter, "requestDevice", promise.Call("resolve", nil))
		}},
		{"malformed-device", "device", 1, func(s *webGPUAcquisition) { s.device.Delete("queue") }},
		{"malformed-loss", "device.lost", 1, func(s *webGPUAcquisition) {
			s.device.Set("lost", map[string]any{"then": js.Global().Get("Object")})
		}},
		{"rejected-loss", "offline", 1, func(s *webGPUAcquisition) {
			s.device.Set("lost", promise.Call("reject", js.Global().Get("Error").New("offline")))
		}},
		{"already-lost", "offline", 1, func(s *webGPUAcquisition) { s.lost.Invoke(map[string]any{"message": "offline"}) }},
		{"no-context", "getContext", 1, func(s *webGPUAcquisition) { s.method(s.canvas, "getContext", js.Null()) }},
		{"throwing-context", "getContext", 1, func(s *webGPUAcquisition) { s.canvas.Set("getContext", throws) }},
		{"invalid-context", "context", 1, func(s *webGPUAcquisition) { s.context.Delete("configure") }},
		{"wrong-canvas", "context", 1, func(s *webGPUAcquisition) { s.context.Set("canvas", map[string]any{}) }},
		{"throwing-getter", "context", 1, func(s *webGPUAcquisition) {
			js.Global().Get("Object").Call("defineProperty", s.context, "canvas", map[string]any{"get": throws})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeWebGPUAcquisition(t, "rgba8unorm")
			tc.change(s)
			device, ctx, format, err := AcquireBrowserWGPU(s.canvas)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !device.IsUndefined() || !ctx.IsUndefined() || format != 0 {
				t.Fatalf("got %v %v %d %v, want error containing %q and no handles", device, ctx, format, err, tc.want)
			}
			if s.count("destroyDevice") != tc.destroys || s.count("configure") != 0 || s.count("unconfigure") != 0 {
				t.Fatalf("unexpected failure cleanup: %v", s.calls)
			}
		})
	}
}
