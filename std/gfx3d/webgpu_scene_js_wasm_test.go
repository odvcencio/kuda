package gfx3d_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"syscall/js"
	"testing"

	"github.com/odvcencio/kuda/scene3d"
	"github.com/odvcencio/kuda/std/gfx3d"
)

// Exercise the production scene producer and browser player together. Only
// the device and canvas are replaced with the recording WebGPU objects.
func TestBrowserWGPUSceneIndexed(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := scene3d.NewScene()
	paint := scene3d.MatteMaterial("paint", 1, .2, 0, .8)
	paint.PBR.BaseColor.W = .25
	panel := scene3d.PlaneMesh("panel", 2, 1)
	panel.Vertices[3] = panel.Vertices[5]
	panel.Vertices = panel.Vertices[:4]
	tr := gfx3d.IdentityTransform()
	indexed, err := s.AddMesh("panel", -1, tr, panel, paint)
	check(err)
	ordinary, err := s.AddMesh("box", -1, tr, scene3d.CubeMesh("box", 1, 1, 1), paint)
	check(err)
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: gfx3d.GpuFormatRGBA8}
	plan, err := scene3d.BuildBrowserPlanV2(s, caps, map[scene3d.ObjectID][]int{indexed: {0, 1, 2, 0, 2, 3}})
	check(err)
	device, ctx, calls := gfx3d.BrowserTestDevice(t)
	player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, caps.SurfaceFormat, plan.Manifest, gfx3d.DeviceLimits{})
	check(err)
	t.Cleanup(player.Close)
	replay := func(id uint64, epoch, draws uint32) uint64 {
		t.Helper()
		frame, err := plan.Frame(id, epoch)
		check(err)
		r, err := player.Replay(frame)
		check(err)
		if r.Draws != draws || r.Epoch != epoch || len(calls["submit"]) != int(id) {
			t.Fatalf("submission %d: %+v", id, r)
		}
		return r.UploadedBytes
	}
	upload := func(i int) []byte {
		t.Helper()
		data := calls["writeBuffer"][i][2]
		b := make([]byte, data.Length())
		if js.CopyBytesToGo(b, data) != len(b) {
			t.Fatal("short queue upload")
		}
		return b
	}

	full := replay(1, 1, 2)
	if full != (4+36)*32+12+2*512 || len(calls["writeBuffer"]) != 4 || len(calls["createBuffer"]) != 4 {
		t.Fatal("expected one vertex, index, frame and material buffer")
	}
	desc := calls["createRenderPipeline"][0][0]
	vertex := desc.Get("vertex").Get("buffers").Index(0)
	attrs := vertex.Get("attributes")
	if vertex.Get("arrayStride").Int() != 32 || vertex.Get("stepMode").String() != "vertex" || attrs.Length() != 3 {
		t.Fatal("wrong interleaved vertex layout")
	}
	for i, format := range []string{"float32x3", "float32x3", "float32x2"} {
		a := attrs.Index(i)
		if a.Get("shaderLocation").Int() != i || a.Get("offset").Int() != i*12 || a.Get("format").String() != format {
			t.Fatalf("attribute %d must match the scene WGSL", i)
		}
	}
	target := desc.Get("fragment").Get("targets").Index(0)
	depth := desc.Get("depthStencil")
	if target.Get("format").String() != "rgba8unorm" || target.Get("blend").Get("color").Get("srcFactor").String() != "src-alpha" ||
		desc.Get("multisample").Get("count").Int() != 1 || depth.Get("format").String() != "depth24plus" ||
		depth.Get("depthCompare").String() != "less" || !depth.Get("depthWriteEnabled").Bool() {
		t.Fatal("incorrect scene surface, depth or alpha state")
	}
	for i, visibility := range []uint32{gfx3d.WebGPUVertex | gfx3d.WebGPUFragment, gfx3d.WebGPUFragment} {
		entry := calls["createBindGroupLayout"][i][0].Get("entries").Index(0)
		buf := entry.Get("buffer")
		if entry.Get("binding").Int() != 0 || entry.Get("visibility").Int() != int(visibility) ||
			!buf.Get("hasDynamicOffset").Bool() || buf.Get("minBindingSize").Int() != 128>>i {
			t.Fatalf("incorrect dynamic binding in group %d", i)
		}
		for object := range 2 {
			bind := calls["setBindGroup"][2*object+i]
			if bind[0].Int() != i || bind[2].Index(0).Int() != 256*object {
				t.Fatalf("object %d group %d: wrong dynamic offset", object, i)
			}
		}
	}
	if calls["setIndexBuffer"][0][1].String() != "uint16" || calls["setIndexBuffer"][0][3].Int() != 12 ||
		calls["drawIndexed"][0][0].Int() != 6 || calls["drawIndexed"][0][1].Int() != 1 ||
		calls["setVertexBuffer"][1][2].Int() != 128 || calls["draw"][0][0].Int() != 36 {
		t.Fatal("incorrect indexed or ordinary mesh range")
	}
	if !bytes.Equal(upload(1), []byte{0, 0, 1, 0, 2, 0, 0, 0, 2, 0, 3, 0}) {
		t.Fatal("indices changed winding")
	}
	uniforms := upload(2)
	if binary.LittleEndian.Uint32(uniforms[120:]) != math.Float32bits(1) || binary.LittleEndian.Uint32(upload(3)[12:]) != math.Float32bits(.25) {
		t.Fatal("the fragment shader must apply opacity exactly once")
	}

	tr.Translation.X = 3
	check(plan.SetTransform(indexed, tr))
	check(plan.SetVisible(ordinary, false))
	if replay(2, 1, 1) != 512 || len(calls["writeBuffer"]) != 5 || len(calls["draw"]) != 1 || len(calls["drawIndexed"]) != 2 {
		t.Fatal("transform update re-uploaded static buffers or drew the hidden box")
	}
	moved := upload(4)
	if bytes.Equal(uniforms[:64], moved[:64]) || !bytes.Equal(uniforms[256:], moved[256:]) {
		t.Fatal("transform changed the wrong object's matrix")
	}
	check(plan.SetVisible(ordinary, true))
	check(plan.SetVisible(indexed, false))
	if replay(3, 1, 1) != 0 || len(calls["draw"]) != 2 || len(calls["drawIndexed"]) != 2 || len(calls["createRenderPipeline"]) != 1 {
		t.Fatal("visibility changed static resources or drew the hidden panel")
	}
	check(plan.SetVisible(indexed, true))
	check(player.Reset(2))
	if replay(4, 2, 2) != full || len(calls["destroy"]) != 5 || len(calls["createRenderPipeline"]) != 2 ||
		!bytes.Equal(upload(5), upload(0)) || !bytes.Equal(upload(6), upload(1)) || !bytes.Equal(upload(7), moved) {
		t.Fatal("reset did not restore original meshes and current transforms")
	}
}
