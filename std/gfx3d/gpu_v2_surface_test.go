package gfx3d

import "testing"

// The exact surface format is supplied by the player, never by an untrusted
// frame. A standalone frame may name its declared 1x surface directly.
func TestGPUV2DirectSurface(t *testing.T) {
	g := NewFrameGraph("direct")
	gpuCheck(t, g.AddPass(PassDesc{Name: "render", Kind: PassRender}))
	cg, err := g.Compile(false)
	gpuCheck(t, err)
	m, err := cg.BuildManifest(ManifestOptions{})
	gpuCheck(t, err)
	const view = 1<<16 | 1
	encode := func(samples, usage, format uint32) ([]byte, error) {
		e := new(GPUCommandEncoderV2)
		flags := uint32(GpuFrameSurface)
		if usage == 0 {
			e.Record(GpuResSurfaceView, view)
		} else {
			flags = 0
			e.Record(GpuResTexture, view+1, 4, 4, 1, format, usage, 1, 1)
			e.Record(GpuResTextureView, view, view+1, GpuView2D, format, 0, 1, 0, 1)
		}
		return cg.EncodeFrameV2(e, m, 1, 1, flags, []GraphPassOps{{Samples: samples, Colors: [][8]uint32{{view}}}})
	}
	_, err = encode(1, 0, 0)
	gpuCheck(t, err)
	if _, err = encode(4, 0, 0); err == nil {
		t.Error("multisampled surface accepted")
	}
	if _, err = encode(1, GpuTextureBinding, GpuFormatRGBA8); err == nil {
		t.Error("non-attachment texture accepted")
	}
	if _, err = encode(1, GpuTextureAttachment, GpuFormatDepth24Plus); err == nil {
		t.Error("depth as color accepted")
	}
}
