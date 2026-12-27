package gfx3d_test

import (
	"testing"

	"github.com/odvcencio/kuda/scene3d"
	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserWGPUSceneOverlay(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := scene3d.BuildDefaultDemoScene()
	s.Objects[1].Material.PBR.BaseColor.W = .5
	row := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 1, 2, 3, 1, 1, .5, .25, .5}
	check(s.SetInstances(0, append(row, row...)))
	tex := &scene3d.RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{255, 0, 0, 128}}
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: gfx3d.GpuFormatRGBA8}
	p, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
		Indices:           map[scene3d.ObjectID][]int{0: {0, 1, 2}},
		BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{0: tex, 1: tex, 2: tex},
		Overlay: scene3d.BrowserDepthOverlayV2{
			Objects: []scene3d.ObjectID{2, 0},
			Bias:    gfx3d.WebGPUDepthBias{Constant: -1},
		},
	})
	check(err)
	d, ctx, calls := gfx3d.BrowserTestDevice(t)
	player, err := gfx3d.NewBrowserWGPUPlayer(d, ctx, caps.SurfaceFormat, p.Manifest, gfx3d.DeviceLimits{})
	check(err)
	t.Cleanup(player.Close)
	for i, order := range [][]int{{1, 3, 0, 2}, {1, 3, 2}, {1, 3, 0, 2}} {
		epoch := uint32(1)
		if i == 2 {
			epoch = 2
			check(player.Reset(epoch))
		}
		check(p.SetVisible(0, i != 1))
		frame, err := p.Frame(uint64(i+1), epoch)
		check(err)
		start := len(calls["setBindGroup"])
		r, err := player.Replay(frame)
		check(err)
		n := int(epoch)
		if int(r.Draws) != len(order) || i == 1 && r.UploadedBytes != 0 || len(calls["createRenderPipeline"]) != 2*n ||
			len(calls["writeTexture"]) != 2*n || len(calls["createSampler"]) != n || len(calls["createBindGroup"]) != 5*n {
			t.Fatalf("frame %d: unexpected draws, uploads or resource lifetime: %+v", i, r)
		}
		for j, id := range order {
			for group := range 2 {
				b := calls["setBindGroup"][start+2*j+group]
				if b[0].Int() != group || b[2].Index(0).Int() != 256*id {
					t.Fatalf("frame %d draw %d lost object %d group %d", i, j, id, group)
				}
			}
		}
	}
	if len(calls["drawIndexed"]) != 2 || calls["drawIndexed"][0][1].Int() != 2 {
		t.Fatal("lost indexed overlay instances")
	}
	for i, call := range calls["createRenderPipeline"] {
		desc := call[0]
		depth := desc.Get("depthStencil")
		if i%2 == 0 {
			if depth.Get("depthCompare").String() != "less" || !depth.Get("depthWriteEnabled").Bool() ||
				!depth.Get("depthBias").IsUndefined() || !depth.Get("depthBiasSlopeScale").IsUndefined() || !depth.Get("depthBiasClamp").IsUndefined() {
				t.Fatal("ordinary depth state changed")
			}
		} else if depth.Get("depthCompare").String() != "less-equal" || depth.Get("depthWriteEnabled").Bool() || depth.Get("depthBias").Int() != -1 {
			t.Fatal("overlay must test against existing depth without writing")
		}
		blend := desc.Get("fragment").Get("targets").Index(0).Get("blend")
		if blend.Get("color").Get("srcFactor").String() != "src-alpha" || blend.Get("alpha").Get("srcFactor").String() != "one" {
			t.Fatal("overlay selection changed straight alpha")
		}
	}
}
