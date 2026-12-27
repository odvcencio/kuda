package gfx3d

import (
	"errors"
	"syscall/js"
	"testing"
)

// Use JavaScript objects backed by Go methods under go_js_wasm_exec.
type browserDeviceSpy struct {
	device, context, pass, queue, encoder js.Value
	lost, onError                         js.Value
	calls                                 map[string][][]js.Value
	functions                             []js.Func
}

func (s *browserDeviceSpy) method(receiver js.Value, name string, result js.Value) {
	f := js.FuncOf(func(this js.Value, args []js.Value) any {
		// Like the real queue, capture the bytes before the next upload
		// reuses the staging array.
		if name == "writeBuffer" {
			start := args[3].Int()
			args[2] = args[2].Call("slice", start, start+args[4].Int())
		}
		s.calls[name] = append(s.calls[name], args)
		switch name {
		case "createView":
			// Distinct views let integration tests check binding identity.
			return js.Global().Get("Object").New()
		case "addEventListener":
			s.onError = args[1]
		case "removeEventListener":
			s.onError = js.Undefined()
		}
		return result
	})
	s.functions = append(s.functions, f)
	receiver.Set(name, f)
}

func (s *browserDeviceSpy) count(name string) int       { return len(s.calls[name]) }
func (s *browserDeviceSpy) args(name string) []js.Value { return s.calls[name][0] }

// BrowserTestDevice shares the recording device with external integration
// tests that import a producer built on top of gfx3d.
func BrowserTestDevice(t *testing.T) (js.Value, js.Value, map[string][][]js.Value) {
	s := fakeBrowserDevice(t)
	return s.device, s.context, s.calls
}

func fakeBrowserDevice(t *testing.T) *browserDeviceSpy {
	t.Helper()
	object := func() js.Value { return js.Global().Get("Object").New() }
	s := &browserDeviceSpy{device: object(), context: object(), queue: object(), pass: object(), encoder: object(), calls: map[string][][]js.Value{}}
	t.Cleanup(func() {
		for _, f := range s.functions {
			f.Release()
		}
	})
	s.device.Set("queue", s.queue)
	s.device.Set("limits", map[string]any{"minUniformBufferOffsetAlignment": 256, "minStorageBufferOffsetAlignment": 256, "maxUniformBufferBindingSize": 65536, "maxComputeWorkgroupsPerDimension": 65535})
	initLost := js.FuncOf(func(_ js.Value, args []js.Value) any { s.lost = args[0]; return nil })
	s.device.Set("lost", js.Global().Get("Promise").New(initLost))
	initLost.Release()
	s.context.Set("canvas", map[string]any{"width": 16, "height": 16})
	texture, buffer, module, layout, pipeline, surface := object(), object(), object(), object(), object(), object()
	for name, v := range map[string]js.Value{
		"addEventListener": js.Undefined(), "removeEventListener": js.Undefined(),
		"createBuffer": buffer, "createTexture": texture, "createSampler": object(), "createShaderModule": module,
		"createBindGroupLayout": layout, "createPipelineLayout": object(), "createRenderPipeline": pipeline,
		"createComputePipeline": pipeline, "createBindGroup": object(), "createCommandEncoder": s.encoder,
	} {
		s.method(s.device, name, v)
	}
	s.method(texture, "destroy", js.Undefined())
	s.method(buffer, "destroy", js.Undefined())
	s.method(texture, "createView", object())
	s.method(surface, "createView", object())
	s.method(pipeline, "getBindGroupLayout", layout)
	s.method(s.context, "configure", js.Undefined())
	s.method(s.context, "unconfigure", js.Undefined())
	s.method(s.context, "getCurrentTexture", surface)
	for _, name := range []string{"writeBuffer", "writeTexture", "submit"} {
		s.method(s.queue, name, js.Undefined())
	}
	s.method(s.encoder, "beginRenderPass", s.pass)
	s.method(s.encoder, "beginComputePass", s.pass)
	s.method(s.encoder, "finish", object())
	s.method(s.encoder, "copyTextureToBuffer", js.Undefined())
	for _, name := range []string{"setPipeline", "setBindGroup", "setVertexBuffer", "setIndexBuffer", "draw", "drawIndexed", "drawIndirect", "drawIndexedIndirect", "setViewport", "setScissorRect", "setStencilReference", "dispatchWorkgroups", "dispatchWorkgroupsIndirect", "end"} {
		s.method(s.pass, name, js.Undefined())
	}
	return s
}

func browserMesh(t *testing.T) (*browserDeviceSpy, *BrowserWGPUPlayer, *GraphManifest) {
	t.Helper()
	s := fakeBrowserDevice(t)
	m, err := meshManifest(meshPipeline())
	gpuCheck(t, err)
	p, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DeviceLimits{})
	gpuCheck(t, err)
	t.Cleanup(p.Close)
	return s, p, m
}

func TestBrowserWGPUMesh(t *testing.T) {
	s, p, m := browserMesh(t)
	if _, err := p.Replay(meshFrame(t, m, 1, true, true, 3, 1)); err == nil || s.count("getCurrentTexture") != 0 {
		t.Fatalf("invalid instance range reached WebGPU: %v", err)
	}
	r, err := p.Replay(meshFrame(t, m, 1, true, true, 2, 1))
	gpuCheck(t, err)
	if r.Draws != 1 || r.UploadedBytes != 76 || s.count("submit") != 1 || s.count("destroy") != 0 {
		t.Fatalf("first submission: %+v", r)
	}
	cfg := s.args("configure")[0]
	desc := s.args("createRenderPipeline")[0]
	streams := desc.Get("vertex").Get("buffers")
	if cfg.Get("format").String() != "bgra8unorm" || !cfg.Get("device").Equal(s.device) || streams.Length() != 2 || streams.Index(1).Get("stepMode").String() != "instance" || streams.Index(0).Get("attributes").Index(0).Get("format").String() != "float32x3" {
		t.Fatal("invalid surface or vertex layout")
	}
	depth := desc.Get("depthStencil")
	blend := desc.Get("fragment").Get("targets").Index(0).Get("blend")
	if depth.Get("depthCompare").String() != "less" || !depth.Get("depthWriteEnabled").Bool() || blend.Get("color").Get("srcFactor").String() != "src-alpha" || blend.Get("alpha").Get("srcFactor").String() != "one" {
		t.Fatal("invalid depth or alpha state")
	}
	binding := s.args("createBindGroupLayout")[0].Get("entries").Index(0).Get("buffer")
	if !binding.Get("hasDynamicOffset").Bool() || binding.Get("minBindingSize").Int() != 16 || s.args("setBindGroup")[2].Index(0).Int() != 256 {
		t.Fatal("dynamic uniform")
	}
	if s.args("setIndexBuffer")[1].String() != "uint16" || s.args("drawIndexed")[1].Int() != 2 || s.args("beginRenderPass")[0].Get("depthStencilAttachment").Get("depthClearValue").Float() != 1 {
		t.Fatal("indexed draw")
	}
	r, err = p.Replay(meshFrame(t, m, 2, true, false, 2, 1))
	gpuCheck(t, err)
	if r.UploadedBytes != 32 || s.count("getCurrentTexture") != 2 || s.count("createBuffer") != 4 || s.count("createRenderPipeline") != 1 || s.count("draw") != 1 || s.count("writeBuffer") != 6 {
		t.Fatal("resource retention or dynamic upload")
	}
	gpuCheck(t, p.Reset(2))
	p.Close()
	if s.count("destroy") != 5 || s.count("unconfigure") != 1 || !s.onError.IsUndefined() {
		t.Fatal("resource cleanup")
	}
}

func TestBrowserWGPURollback(t *testing.T) {
	s, p, m := browserMesh(t)
	f := meshFrame(t, m, 1, true, true, 1, 1)
	draw := s.pass.Get("drawIndexed")
	s.pass.Set("drawIndexed", js.Undefined())
	_, err := p.Replay(f)
	var replay *ReplayError
	if !errors.As(err, &replay) || replay.Opcode != GpuOpDrawIndexed || s.count("destroy") != 5 || s.count("submit") != 0 {
		t.Fatalf("rollback: %v", err)
	}
	s.pass.Set("drawIndexed", draw)
	_, err = p.Replay(f)
	gpuCheck(t, err)
	s.context.Get("canvas").Set("width", 32)
	if _, err = p.Replay(meshFrame(t, m, 2, true, true, 1, 1)); err == nil || s.count("submit") != 1 {
		t.Fatal("stale depth texture after resize")
	}
	s.onError.Invoke(map[string]any{"error": map[string]any{"message": "validation failed"}})
	if p.Err() == nil || s.count("destroy") != 10 {
		t.Fatal("uncaptured GPU error did not retire resources")
	}
}

func TestBrowserWGPUDeviceLost(t *testing.T) {
	s, p, m := browserMesh(t)
	_, err := p.Replay(meshFrame(t, m, 1, true, true, 1, 1))
	gpuCheck(t, err)
	s.lost.Invoke(map[string]any{"message": "lost"})
	// Err latches before the nested destroy callbacks finish. Wait for the
	// loss promise reaction to return before checking its cleanup.
	flushWebGPUPromises(t)
	loss, destroys, reset := p.Err(), s.count("destroy"), p.Reset(2)
	if loss == nil || loss.Error() != "WebGPU device lost: lost" || destroys != 5 || reset != loss {
		t.Fatalf("device loss: err=%v destroys=%d reset=%v", loss, destroys, reset)
	}
}

func TestBrowserWGPUBridge(t *testing.T) {
	s, p, m := browserMesh(t)
	bridge := p.Bridge()
	frame := meshFrame(t, m, 1, true, true, 2, 1)
	data := js.Global().Get("Uint8Array").New(len(frame)+5).Call("subarray", 5)
	js.CopyBytesToJS(data, frame)
	if bridge.Call("replay", js.Null()).Int() != -22 || bridge.Call("replay", data).Int() != len(frame) || s.count("submit") != 1 {
		t.Fatal("bridge did not consume one complete frame")
	}
	if bridge.Call("replay", data).Int() >= 0 || bridge.Call("reset", 2).Int() != 0 || bridge.Call("reset", 2).Int() >= 0 {
		t.Fatal("bridge failed to propagate replay or reset errors")
	}
	p.Close()
	if !bridge.Get("replay").IsUndefined() || !bridge.Get("reset").IsUndefined() {
		t.Fatal("retained callbacks")
	}
}

func TestBrowserWGPUV2Passes(t *testing.T) {
	s := fakeBrowserDevice(t)
	s.context.Get("canvas").Set("width", 4)
	s.context.Get("canvas").Set("height", 4)
	cg, original := testGraph(t)
	if _, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatRGBA8, original, DeviceLimits{}); err == nil || s.count("configure") != 0 {
		t.Fatal("accepted a stride without attributes")
	}
	render := original.pipelines[10].clone()
	render.WebGPU = &WebGPUState{
		VertexBuffers: []WebGPUVertexLayout{{Attributes: []WebGPUVertexAttribute{{Format: "float32"}}}},
		DepthCompare:  CompareLess, DepthWrite: true,
		BindGroups: [][]WebGPUBinding{{
			{Binding: 0, Kind: GpuBindingUniform, Dynamic: true, Visibility: WebGPUVertex},
			{Binding: 1, Kind: GpuBindingView, Visibility: WebGPUFragment},
			{Binding: 2, Kind: GpuBindingSampler, Visibility: WebGPUFragment},
		}},
	}
	m, err := cg.BuildManifest(ManifestOptions{Shaders: []ApprovedShaderArtifact{{7, original.shaders[7]}}, Pipelines: []PipelineDescriptor{render, original.pipelines[11]}})
	gpuCheck(t, err)
	p, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatRGBA8, m, DeviceLimits{})
	gpuCheck(t, err)
	defer p.Close()
	r, err := p.Replay(goldenGPU(t, m))
	gpuCheck(t, err)
	if r.Passes != 2 || r.Draws != 4 || r.Dispatches != 2 || s.count("end") != 2 || s.count("destroy") != 4 || s.count("submit") != 1 {
		t.Fatalf("pass sequence: %+v", r)
	}
	if s.args("drawIndexed")[3].Int() != -2 || s.args("dispatchWorkgroupsIndirect")[1].Int() != 64 || s.args("writeTexture")[2].Get("bytesPerRow").Int() != 16 || s.args("copyTextureToBuffer")[1].Get("bytesPerRow").Int() != 256 {
		t.Fatal("signed base vertex, indirect dispatch, or texture pitch mismatch")
	}
	pass := s.args("beginRenderPass")[0]
	if pass.Get("colorAttachments").Index(0).Get("resolveTarget").IsUndefined() || pass.Get("depthStencilAttachment").Get("stencilLoadOp").String() != "clear" {
		t.Fatal("missing multisample resolve or stencil load")
	}
}
