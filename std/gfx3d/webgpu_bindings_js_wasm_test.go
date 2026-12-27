package gfx3d

import (
	"syscall/js"
	"testing"
)

func TestBrowserWGPUTextureBindings(t *testing.T) {
	m := boundManifest(t, boundPipeline())
	s := fakeBrowserDevice(t)
	p, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DeviceLimits{})
	gpuCheck(t, err)
	defer p.Close()

	// A valid sampler object can still contradict the sealed comparison type.
	bad := boundFrame(t, m, 1)
	f, err := DecodeAndValidateGPUFrameV2(bad, m, DeviceLimits{})
	gpuCheck(t, err)
	for _, r := range f.Records {
		if r.Opcode == GpuResSampler {
			leGPU.PutUint32(bad[r.Offset+8+7*4:], CompareDisabled)
			break
		}
	}
	resealGPU(bad)
	if _, err := p.Replay(bad); err == nil || s.count("createShaderModule") != 0 || s.count("createTexture") != 0 {
		t.Fatalf("inconsistent bindings reached WebGPU: %v", err)
	}
	for id := uint64(1); id <= 2; id++ {
		r, err := p.Replay(boundFrame(t, m, id))
		gpuCheck(t, err)
		if r.Dispatches != 1 || r.UploadedBytes != 16 || s.count("submit") != int(id) {
			t.Fatalf("bad dispatch: %+v", r)
		}
	}
	if s.count("createBindGroupLayout") != 1 || s.count("createBindGroup") != 1 || s.count("createTexture") != 5 || s.count("createSampler") != 3 {
		t.Fatal("failed to reuse texture bindings")
	}
	entries := s.args("createBindGroupLayout")[0].Get("entries")
	if entries.Length() != 9 {
		t.Fatalf("binding count %d", entries.Length())
	}
	keys := func(v js.Value) int { return js.Global().Get("Object").Call("keys", v).Length() }
	check := func(slot int, kind string, fields map[string]any) {
		t.Helper()
		e := entries.Index(slot)
		if e.Get("binding").Int() != slot || e.Get("visibility").Int() != int(WebGPUCompute) || keys(e) != 3 {
			t.Fatalf("wrong layout at binding %d", slot)
		}
		d := e.Get(kind)
		if d.Type() != js.TypeObject || keys(d) != len(fields) {
			t.Fatalf("wrong %s descriptor at binding %d", kind, slot)
		}
		for name, want := range fields {
			if got := d.Get(name); !got.Equal(js.ValueOf(want)) {
				t.Errorf("binding %d %s.%s = %v, want %v", slot, kind, name, got, want)
			}
		}
	}
	check(0, "buffer", map[string]any{"type": "uniform", "minBindingSize": 16, "hasDynamicOffset": true})
	check(1, "texture", map[string]any{"sampleType": "depth", "viewDimension": "2d"})
	check(2, "sampler", map[string]any{"type": "comparison"})
	check(3, "texture", map[string]any{"sampleType": "float", "viewDimension": "cube"})
	check(4, "sampler", map[string]any{"type": "filtering"})
	check(5, "texture", map[string]any{"sampleType": "unfilterable-float", "viewDimension": "cube-array"})
	check(6, "texture", map[string]any{"sampleType": "uint"})
	check(7, "storageTexture", map[string]any{"format": "rgba8unorm", "access": "write-only", "viewDimension": "2d-array"})
	check(8, "sampler", map[string]any{"type": "non-filtering"})
	if s.args("createSampler")[0].Get("compare").String() != "less-equal" ||
		s.calls["createView"][2][0].Get("dimension").String() != "cube-array" ||
		s.args("setBindGroup")[2].Index(0).Int() != 256 {
		t.Fatal("wrong comparison sampler, array view or dynamic offset")
	}
}
