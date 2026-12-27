package gfx3d

import "testing"

func TestBrowserWGPUDepthBias(t *testing.T) {
	plain, err := meshManifest(meshPipeline())
	gpuCheck(t, err)
	p := meshPipeline()
	p.WebGPU.DepthBias = WebGPUDepthBias{Constant: -2, SlopeScale: -.5, Clamp: -.125}
	p.WebGPU.DepthWrite = false
	m, err := meshManifest(p)
	gpuCheck(t, err)
	s := fakeBrowserDevice(t)
	player, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DeviceLimits{})
	gpuCheck(t, err)
	t.Cleanup(player.Close)
	if _, err := player.Replay(meshFrame(t, plain, 1, true, true, 2, 1)); err == nil || s.count("createRenderPipeline") != 0 || s.count("getCurrentTexture") != 0 {
		t.Fatal("a frame for the unbiased manifest reached WebGPU")
	}
	for id := uint32(1); id <= 2; id++ {
		_, err := player.Replay(meshFrame(t, m, id, true, true, 2, 1))
		gpuCheck(t, err)
	}
	if s.count("createRenderPipeline") != 1 || s.count("drawIndexed") != 2 {
		t.Fatal("biased pipeline was not reused")
	}
	d := s.args("createRenderPipeline")[0].Get("depthStencil")
	if d.Get("depthBias").Int() != -2 || d.Get("depthBiasSlopeScale").Float() != -.5 || d.Get("depthBiasClamp").Float() != -.125 ||
		d.Get("depthCompare").String() != "less" || d.Get("depthWriteEnabled").Bool() {
		t.Fatal("wrong depth state on biased render pipeline")
	}
}
