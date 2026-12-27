package gfx3d

import (
	"bytes"
	"syscall/js"
	"testing"
	"time"
)

func TestBrowserWGPUTextureUploadLength(t *testing.T) {
	s, p, _ := browserMesh(t)
	texture, err := p.gpu.CreateTexture(4, 4, 1, GpuFormatRGBA8, GpuTextureCopyDst, 2, 1)
	gpuCheck(t, err)
	defer texture.Destroy()
	gpuCheck(t, p.gpu.WriteTextureLevelLayer(texture, 0, 0, 4, 4, 16, 4, bytes.Repeat([]byte{9}, 64)))
	data := bytes.Repeat([]byte{7}, 16)
	gpuCheck(t, p.gpu.WriteTextureLevelLayer(texture, 1, 0, 2, 2, 8, 2, data))
	first := s.calls["writeTexture"][0][1]
	second := s.calls["writeTexture"][1][1]
	if first.Length() != 64 || second.Length() != len(data) || !first.Get("buffer").Equal(second.Get("buffer")) {
		t.Fatalf("expected 64 and 16 byte views into the same upload buffer, got %d and %d", first.Length(), second.Length())
	}
	got := make([]byte, second.Length())
	if js.CopyBytesToGo(got, second) != len(data) || !bytes.Equal(got, data) {
		t.Fatalf("smaller mip upload = %v", got)
	}
}

func TestBrowserWGPULoadOperations(t *testing.T) {
	s, p, _ := browserMesh(t)
	encoder, err := p.gpu.CreateCommandEncoder()
	gpuCheck(t, err)
	view, err := p.gpu.AcquireSurfaceView()
	gpuCheck(t, err)
	depth := &webResource{value: js.Global().Get("Object").New(), format: GpuFormatDepth24PlusStencil8}
	for _, tc := range []struct {
		aspects, color, depth, stencil uint32
	}{
		{3, GpuLoadClear, GpuLoadLoad, GpuLoadClear},
		{3, GpuLoadLoad, GpuLoadClear, GpuLoadLoad},
		{15, GpuLoadLoad, GpuLoadClear, GpuLoadClear},
	} {
		c := ReplayColor{View: view, Load: tc.color, Clear: [4]float32{.25, .5, .75, 1}}
		d := ReplayDepth{View: depth, Aspects: tc.aspects, DepthLoad: tc.depth, DepthClear: .75, StencilLoad: tc.stencil, StencilClear: 13}
		pass, err := encoder.BeginRenderPass([]ReplayColor{c}, &d, 1)
		gpuCheck(t, err)
		gpuCheck(t, pass.End())
		desc := s.calls["beginRenderPass"][s.count("beginRenderPass")-1][0]
		color := desc.Get("colorAttachments").Index(0)
		ds := desc.Get("depthStencilAttachment")
		if tc.color == GpuLoadLoad {
			if color.Get("loadOp").String() != "load" || !color.Get("clearValue").IsUndefined() {
				t.Error("loading color must omit clearValue")
			}
		} else if color.Get("loadOp").String() != "clear" || color.Get("clearValue").Index(2).Float() != .75 {
			t.Error("lost color clear value")
		}
		for _, a := range []struct {
			name string
			load uint32
			want float64
		}{{"depth", tc.depth, .75}, {"stencil", tc.stencil, 13}} {
			load, store, clear := ds.Get(a.name+"LoadOp"), ds.Get(a.name+"StoreOp"), ds.Get(a.name+"ClearValue")
			switch {
			case tc.aspects == 15:
				if !ds.Get(a.name+"ReadOnly").Bool() || !load.IsUndefined() || !store.IsUndefined() || !clear.IsUndefined() {
					t.Errorf("read-only %s must omit load, store and clear", a.name)
				}
			case a.load == GpuLoadLoad:
				if load.String() != "load" || store.String() != "store" || !clear.IsUndefined() {
					t.Errorf("loading %s must omit its clear value", a.name)
				}
			case load.String() != "clear" || store.String() != "store" || clear.Float() != a.want:
				t.Errorf("lost %s clear value", a.name)
			}
		}
	}
}

// A timer task runs after the promise reactions already queued in this turn.
func flushWebGPUPromises(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	timer := js.FuncOf(func(js.Value, []js.Value) any { close(done); return nil })
	defer timer.Release()
	id := js.Global().Call("setTimeout", timer, 0)
	timeout := time.NewTimer(time.Second)
	defer timeout.Stop()
	select {
	case <-done:
	case <-timeout.C:
		js.Global().Call("clearTimeout", id)
		t.Fatal("WebGPU promise callback timed out")
	}
}

func TestBrowserWGPUErrorEvents(t *testing.T) {
	revoked := js.Global().Get("Proxy").Call("revocable", map[string]any{}, map[string]any{})
	revoked.Call("revoke")
	for _, tc := range []struct {
		name string
		args []any
	}{
		{"missing-message", []any{map[string]any{"error": map[string]any{}}}},
		{"empty-message", []any{map[string]any{"error": map[string]any{"message": ""}}}},
		{"unreadable-error", []any{map[string]any{"error": revoked.Get("proxy")}}},
		{"non-string-message", []any{map[string]any{"error": map[string]any{"message": 12}}}},
		{"missing-error", []any{map[string]any{}}},
		{"null-error", []any{map[string]any{"error": nil}}},
		{"primitive-error", []any{map[string]any{"error": false}}},
		{"no-arguments", nil},
		{"null", []any{nil}},
		{"primitive", []any{42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, _ := browserMesh(t)
			s.onError.Invoke(tc.args...)
			if err := p.Err(); err == nil || err.Error() != "WebGPU uncaptured error: no message" {
				t.Fatalf("unexpected fallback: %v", err)
			}
		})
	}
}

func TestBrowserWGPULossReasons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reject bool
		args   []any
		want   string
	}{
		{"missing-message", false, []any{map[string]any{}}, "no message"},
		{"null", false, []any{nil}, "no message"},
		{"undefined", false, nil, "no message"},
		{"primitive", false, []any{7}, "no message"},
		{"rejected", true, []any{js.Global().Get("Error").New("rejected")}, "rejected"},
		{"rejected-without-reason", true, nil, "no message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeBrowserDevice(t)
			m, err := meshManifest(meshPipeline())
			gpuCheck(t, err)
			if tc.reject {
				s.device.Set("lost", js.Global().Get("Promise").Call("reject", tc.args...))
			}
			p, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DefaultDeviceLimits())
			gpuCheck(t, err)
			defer p.Close()
			if !tc.reject {
				s.lost.Invoke(tc.args...)
			}
			flushWebGPUPromises(t)
			if err := p.Err(); err == nil || err.Error() != "WebGPU device lost: "+tc.want {
				t.Fatalf("unexpected loss reason: %v", err)
			}
		})
	}
}

func TestBrowserWGPUCallbackLifetime(t *testing.T) {
	s, p, m := browserMesh(t)
	_, err := p.Replay(meshFrame(t, m, 1, true, true, 1, 1))
	gpuCheck(t, err)
	s.onError.Invoke(map[string]any{"error": map[string]any{"message": "first"}})
	first := p.Err()
	s.onError.Invoke(map[string]any{"error": map[string]any{"message": "second"}})
	s.lost.Invoke(map[string]any{"message": "third"})
	flushWebGPUPromises(t)
	if first == nil || first.Error() != "WebGPU uncaptured error: first" || p.Err() != first || s.count("destroy") != 5 {
		t.Fatalf("terminal error %v, destroyed %d resources", p.Err(), s.count("destroy"))
	}
	s, p, _ = browserMesh(t)
	// Simulate a final event arriving during teardown, while the listener
	// is still registered. Never invoke a js.Func after Release.
	remove := s.device.Get("removeEventListener")
	detach := js.FuncOf(func(_ js.Value, args []js.Value) any {
		args[1].Invoke()
		remove.Invoke(args[0], args[1])
		return nil
	})
	defer detach.Release()
	s.device.Set("removeEventListener", detach)
	p.Close()
	s.lost.Invoke(js.Null())
	flushWebGPUPromises(t)
	p.Close()
	if p.Err() != nil || !s.onError.IsUndefined() || s.count("unconfigure") != 1 || s.count("removeEventListener") != 1 {
		t.Fatalf("late loss affected closed player: %v", p.Err())
	}
}

func TestBrowserWGPUReentrantTeardown(t *testing.T) {
	for _, action := range []string{"close-during-loss", "reset-during-close", "error-during-reset"} {
		t.Run(action, func(t *testing.T) {
			s, p, m := browserMesh(t)
			_, err := p.Replay(meshFrame(t, m, 1, true, true, 1, 1))
			gpuCheck(t, err)
			bridge := p.Bridge()
			// Reenter through the first real buffer destruction. All the spy's
			// buffers share this method, so forward every call and nest once.
			buffer := s.args("setVertexBuffer")[1]
			destroy := buffer.Get("destroy")
			nested := false
			var resetCode int
			hook := js.FuncOf(func(this js.Value, _ []js.Value) any {
				destroy.Call("call", this)
				if !nested {
					nested = true
					switch action {
					case "close-during-loss":
						p.Close()
					case "reset-during-close":
						resetCode = bridge.Call("reset", 2).Int()
					case "error-during-reset":
						s.onError.Invoke(map[string]any{"error": map[string]any{"message": "interrupted"}})
					}
				}
				return nil
			})
			defer hook.Release()
			buffer.Set("destroy", hook)
			switch action {
			case "close-during-loss":
				s.lost.Invoke(map[string]any{"message": "lost"})
				flushWebGPUPromises(t)
				if err := p.Err(); err == nil || err.Error() != "WebGPU device lost: lost" {
					t.Errorf("lost first error: %v", err)
				}
			case "reset-during-close":
				p.Close()
				if resetCode != -5 {
					t.Errorf("bridge reset during close returned %d, want -5", resetCode)
				}
			case "error-during-reset":
				err := p.Reset(2)
				if err == nil || err != p.Err() || err.Error() != "WebGPU uncaptured error: interrupted" {
					t.Errorf("reset returned %v, terminal error %v", err, p.Err())
				}
			}
			p.Close()
			if !nested || s.count("destroy") != 5 || s.count("removeEventListener") != 1 || s.count("unconfigure") != 1 {
				t.Errorf("nested=%t destroys=%d listener removals=%d unconfigures=%d", nested, s.count("destroy"), s.count("removeEventListener"), s.count("unconfigure"))
			}
			if !bridge.Get("replay").IsUndefined() || !bridge.Get("reset").IsUndefined() || p.Reset(3) == nil {
				t.Error("closed player retained bridge methods or accepted a reset")
			}
		})
	}
}

func TestBrowserWGPUCustomLimits(t *testing.T) {
	s := fakeBrowserDevice(t)
	m, err := meshManifest(meshPipeline())
	gpuCheck(t, err)
	if _, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DeviceLimits{MaxFrameBytes: 16 << 20}); err == nil || s.count("configure") != 0 {
		t.Fatal("accepted zero uniform alignment in a partial limit set")
	}
	limits := DefaultDeviceLimits()
	limits.MaxFrameBytes = 16 << 20
	p, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, limits)
	gpuCheck(t, err)
	defer p.Close()
	if p.player.limits != limits {
		t.Fatalf("got limits %+v, want %+v", p.player.limits, limits)
	}
}
