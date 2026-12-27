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

func TestBrowserWGPUSceneSurfaceFormats(t *testing.T) {
	for _, tc := range []struct {
		format     uint32
		base, view string
	}{
		{gfx3d.GpuFormatRGBA8, "rgba8unorm", ""},
		{gfx3d.GpuFormatBGRA8, "bgra8unorm", ""},
		{gfx3d.GpuFormatRGBA8SRGB, "rgba8unorm", "rgba8unorm-srgb"},
		{gfx3d.GpuFormatBGRA8SRGB, "bgra8unorm", "bgra8unorm-srgb"},
	} {
		target := tc.view
		if target == "" {
			target = tc.base
		}
		t.Run(target, func(t *testing.T) {
			s := scene3d.BuildDefaultDemoScene()
			s.ClearColor = [4]float32{.125, .25, .5, .75}
			caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: tc.format}
			plan, err := scene3d.BuildBrowserPlanV2(s, caps, nil)
			if err != nil {
				t.Fatal(err)
			}
			device, ctx, calls := gfx3d.BrowserTestDevice(t)
			p, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, tc.format, plan.Manifest, gfx3d.DeviceLimits{})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			cfg := calls["configure"][0][0]
			views := cfg.Get("viewFormats")
			if cfg.Get("format").String() != tc.base || !cfg.Get("alphaMode").IsUndefined() {
				t.Fatal("changed native canvas format or alpha mode")
			}
			if tc.view == "" {
				if !views.IsUndefined() {
					t.Fatal("extra views enabled on a default canvas")
				}
			} else if views.IsUndefined() || views.Length() != 1 || views.Index(0).String() != tc.view {
				t.Fatal("missing compatible sRGB view format")
			}
			for i := range 2 {
				if i == 1 {
					if err := p.Reset(2); err != nil {
						t.Fatal(err)
					}
				}
				frame, err := plan.Frame(uint64(i+1), uint32(i+1))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.Replay(frame); err != nil {
					t.Fatal(err)
				}
				// Depth view is created at setup, then the current canvas view.
				view := calls["createView"][2*i+1][0].Get("format")
				if (tc.view == "" && !view.IsUndefined()) || (tc.view != "" && view.String() != tc.view) {
					t.Fatalf("unexpected surface view %v", view)
				}
				desc := calls["createRenderPipeline"][i][0].Get("fragment").Get("targets").Index(0)
				if desc.Get("format").String() != target || desc.Get("blend").Get("color").Get("srcFactor").String() != "src-alpha" {
					t.Fatal("incorrect color attachment or blend mode")
				}
				clear := calls["beginRenderPass"][i][0].Get("colorAttachments").Index(0).Get("clearValue")
				for j, v := range s.ClearColor {
					if clear.Index(j).Float() != float64(v) {
						t.Fatal("altered linear clear value")
					}
				}
			}
		})
	}
}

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

func TestBrowserWGPUSceneTextures(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := scene3d.BuildDefaultDemoScene()
	row := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 1, 2, 3, 1, 1, .5, .25, .5}
	check(s.SetInstances(0, row))
	palette := &scene3d.RGBA8Texture{Width: 3, Height: 2, Pixels: bytes.Repeat([]byte{128, 64, 32, 170}, 6)}
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: gfx3d.GpuFormatRGBA8}
	plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
		Indices:           map[scene3d.ObjectID][]int{0: {0, 1, 2}},
		InstanceCapacity:  map[scene3d.ObjectID]int{0: 2},
		BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{0: palette, 2: palette},
	})
	check(err)
	device, ctx, calls := gfx3d.BrowserTestDevice(t)
	player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, caps.SurfaceFormat, plan.Manifest, gfx3d.DeviceLimits{})
	check(err)
	t.Cleanup(player.Close)
	play := func(id uint64, epoch, draws uint32, upload uint64) {
		t.Helper()
		frame, err := plan.Frame(id, epoch)
		check(err)
		r, err := player.Replay(frame)
		check(err)
		if r.Draws != draws || r.UploadedBytes != upload {
			t.Fatalf("frame %d: %+v, want %d draws and %d bytes", id, r, draws, upload)
		}
		// Two sampled images (one shared palette and white), one depth
		// attachment, one sampler, one frame group and two material groups.
		n := int(epoch)
		if len(calls["writeTexture"]) != 2*n || len(calls["createTexture"]) != 3*n ||
			len(calls["createSampler"]) != n || len(calls["createBindGroup"]) != 3*n ||
			len(calls["createRenderPipeline"]) != n {
			t.Fatalf("frame %d: wrong lifetime for sampled resources", id)
		}
	}
	full := uint64(4*512 + 8 + 3*80 + len(palette.Pixels) + 4)
	for _, obj := range s.Objects {
		full += uint64(len(obj.Mesh.Vertices) * 32)
	}
	play(1, 1, 4, full)
	if len(calls["drawIndexed"]) != 1 || len(calls["draw"]) != 3 {
		t.Fatal("mixed scene did not submit indexed instances and ordinary meshes")
	}
	tex := calls["createTexture"][0][0]
	write := calls["writeTexture"][0]
	if tex.Get("format").String() != "rgba8unorm-srgb" || tex.Get("mipLevelCount").Int() != 1 ||
		write[2].Get("bytesPerRow").Int() != 12 || write[2].Get("rowsPerImage").Int() != 2 ||
		write[1].Length() != len(palette.Pixels) || calls["writeTexture"][1][1].Length() != 4 {
		t.Fatal("wrong texture encoding, row pitch or fallback size")
	}
	sampler := calls["createSampler"][0][0]
	if sampler.Get("minFilter").String() != "linear" || sampler.Get("magFilter").String() != "linear" ||
		sampler.Get("addressModeU").String() != "clamp-to-edge" || sampler.Get("addressModeV").String() != "clamp-to-edge" {
		t.Fatal("wrong base color sampling")
	}
	layout := calls["createBindGroupLayout"][1][0].Get("entries")
	if layout.Length() != 3 || !layout.Index(0).Get("buffer").Get("hasDynamicOffset").Bool() ||
		layout.Index(1).Get("texture").IsUndefined() || layout.Index(2).Get("sampler").IsUndefined() {
		t.Fatal("missing dynamic material, view or sampler binding")
	}
	check(plan.SetVisible(2, false))
	play(2, 1, 3, 0)
	row[19] = .75
	check(plan.UpdateInstances(0, 0, row))
	play(3, 1, 3, 80)
	check(plan.UpdateInstances(0, 0, row))
	play(4, 1, 3, 0)
	check(plan.SetMaterial(0, scene3d.MatteMaterial("new", .2, .5, .1, .8)))
	play(5, 1, 3, 4*512)
	check(plan.SetVisible(2, true))
	check(player.Reset(2))
	play(6, 2, 4, full)
	if len(calls["destroy"]) != 8 {
		t.Fatal("reset should retire five buffers and three textures")
	}
	player.Close()
	if len(calls["destroy"]) != 16 {
		t.Fatal("close leaked resources")
	}
}

// A shared linear map must survive pose edits and epoch replacement without
// changing any sRGB albedo or making the draw wait for a separate queue.
func TestBrowserWGPUSceneORM(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := scene3d.BuildDefaultDemoScene()
	row := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	check(s.SetInstanceTransforms(0, row))
	palette := []gfx3d.Mat4f{gfx3d.IdentityMat4()}
	skin := scene3d.BrowserSkinV2{Influences: make([]scene3d.SkinVertex, len(s.Objects[0].Mesh.Vertices)), Palette: palette}
	for i := range skin.Influences {
		skin.Influences[i].Weights[0] = 1
	}
	cloth := &scene3d.RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{2, 86, 95, 255}}
	trim := &scene3d.RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{242, 179, 61, 255}}
	finish := &scene3d.RGBA8Texture{Width: 2, Height: 1, Pixels: []byte{255, 230, 0, 0, 255, 36, 10, 0}}
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: gfx3d.GpuFormatBGRA8SRGB}
	opts := scene3d.BrowserPlanOptionsV2{
		BaseColorTextures:   map[scene3d.ObjectID]*scene3d.RGBA8Texture{0: cloth, 1: trim, 2: cloth, 3: trim},
		ORMTextures:         map[scene3d.ObjectID]*scene3d.RGBA8Texture{0: finish, 1: finish, 2: finish, 3: finish},
		Skins:               map[scene3d.ObjectID]scene3d.BrowserSkinV2{0: skin},
		Overlay:             scene3d.BrowserDepthOverlayV2{Objects: []scene3d.ObjectID{3}},
		TextureStagingBytes: 16,
	}
	plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, opts)
	check(err)
	device, ctx, calls := gfx3d.BrowserTestDevice(t)
	player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, caps.SurfaceFormat, plan.Manifest, gfx3d.DeviceLimits{})
	check(err)
	t.Cleanup(player.Close)
	id := uint64(1)
	for epoch := uint32(1); epoch <= 2; epoch++ {
		id, err = plan.PrepareTextures(id, epoch, player.Replay)
		check(err)
		n := int(epoch)
		if len(calls["writeTexture"]) != 3*n {
			t.Fatal("missing staged textures")
		}
		// Read the final transfer before the queue reuses its staging array.
		transferred := make([]byte, 8)
		js.CopyBytesToGo(transferred, calls["writeTexture"][3*n-1][1])
		if !bytes.Equal(transferred, finish.Pixels) {
			t.Fatalf("changed ORM bytes %v", transferred)
		}
		draw := func() uint64 {
			t.Helper()
			wire, err := plan.Frame(id, epoch)
			check(err)
			receipt, err := player.Replay(wire)
			check(err)
			id++
			if receipt.Draws != 4 {
				t.Fatalf("missing draw: %+v", receipt)
			}
			return receipt.UploadedBytes
		}
		if draw() == 0 {
			t.Fatal("missing setup")
		}
		palette[0][12] += 1
		check(plan.SetSkinPalette(0, palette))
		if draw() != 64 || draw() != 0 {
			t.Fatal("pose edit should upload only one matrix")
		}

		if len(calls["writeTexture"]) != 3*n || len(calls["createTexture"]) != 4*n || len(calls["createSampler"]) != n {
			t.Fatal("expected one copy per texture and epoch")
		}
		for i, format := range []string{"rgba8unorm-srgb", "rgba8unorm-srgb", "rgba8unorm"} {
			if got := calls["createTexture"][4*(n-1)+i][0].Get("format").String(); got != format {
				t.Fatalf("texture %d: got %q, want %q", i, got, format)
			}
		}
		layout := calls["createBindGroupLayout"][4*n-3][0].Get("entries")
		if layout.Length() != 4 || layout.Index(3).Get("binding").Int() != 3 || layout.Index(3).Get("texture").IsUndefined() {
			t.Fatal("missing ORM view layout")
		}
		// Both main bind groups and the overlay refer to the same live view.
		var first js.Value
		groups := 0
		for _, call := range calls["createBindGroup"][5*(n-1):] {
			entries := call[0].Get("entries")
			if entries.Length() != 4 {
				continue
			}
			view := entries.Index(3).Get("resource")
			if groups == 0 {
				first = view
			}
			if view.IsUndefined() || !first.Equal(view) || view.Equal(entries.Index(1).Get("resource")) {
				t.Fatal("incorrect image sharing")
			}
			groups++
		}
		if groups != 3 {
			t.Fatalf("got %d material groups", groups)
		}
	}
}

func TestBrowserWGPUSceneInstances(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stride int
	}{{"transforms", 64}, {"mixed", 80}} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			s := scene3d.BuildDefaultDemoScene()
			row := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 4, 5, 6, 1}
			check(s.SetInstanceTransforms(0, append(row, row...)))
			if tc.stride == 80 {
				check(s.SetInstances(1, append(row, 1, .5, .25, .5)))
				s.Objects[1].Visible = false
			} else {
				check(s.SetInstanceTransforms(1, row))
			}
			check(s.SetInstanceTransforms(2, nil))
			caps := gfx3d.ReplayCapabilities{SurfaceWidth: 16, SurfaceHeight: 16, SurfaceFormat: gfx3d.GpuFormatRGBA8}
			plan, err := scene3d.BuildBrowserPlanV2WithInstanceCapacity(s, caps,
				map[scene3d.ObjectID][]int{0: {0, 1, 2}}, map[scene3d.ObjectID]int{2: 2})
			check(err)
			device, ctx, calls := gfx3d.BrowserTestDevice(t)
			player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, caps.SurfaceFormat, plan.Manifest, gfx3d.DeviceLimits{})
			check(err)
			t.Cleanup(player.Close)
			play := func(id uint64, epoch, draws uint32, bytes uint64) {
				t.Helper()
				frame, err := plan.Frame(id, epoch)
				check(err)
				receipt, err := player.Replay(frame)
				check(err)
				if receipt.Draws != draws || receipt.UploadedBytes != bytes {
					t.Fatalf("frame %d: %+v, want %d draws and %d bytes", id, receipt, draws, bytes)
				}
			}
			firstDraws := uint32(3)
			if tc.stride == 80 {
				firstDraws--
			}
			full := uint64(4*512 + 8 + 6*tc.stride)
			for _, obj := range s.Objects {
				full += uint64(len(obj.Mesh.Vertices) * 32)
			}
			play(1, 1, firstDraws, full)
			slot := calls["setVertexBuffer"][0]
			if slot[0].Int() != 1 || slot[2].Int() != 0 || slot[3].Int() != 6*tc.stride {
				t.Fatal("expected a shared slot 1 buffer covering all reserved rows")
			}
			layout := calls["createRenderPipeline"][0][0].Get("vertex").Get("buffers").Index(1)
			attrs := layout.Get("attributes")
			if layout.Get("arrayStride").Int() != tc.stride || layout.Get("stepMode").String() != "instance" || attrs.Length() != tc.stride/16 {
				t.Fatal("wrong instance layout")
			}
			for i := 0; i < attrs.Length(); i++ {
				a := attrs.Index(i)
				if a.Get("offset").Int() != 16*i || a.Get("shaderLocation").Int() != i+3 || a.Get("format").String() != "float32x4" {
					t.Fatalf("wrong instance attribute %d", i)
				}
			}
			indexed := calls["drawIndexed"][0]
			if indexed[0].Int() != 3 || indexed[1].Int() != 2 || indexed[4].Int() != 1 {
				t.Fatal("wrong indexed instance range")
			}
			check(plan.SetVisible(1, true))
			check(plan.SetInstanceTransforms(2, append(row, row...)))
			play(2, 1, 4, uint64(2*tc.stride))
			draws := calls["draw"]
			batch, ordinary := draws[len(draws)-2], draws[len(draws)-1]
			if batch[1].Int() != 2 || batch[3].Int() != 4 || ordinary[1].Int() != 1 || ordinary[3].Int() != 0 {
				t.Fatal("wrong nonindexed instance range or missing identity")
			}
			row[12] = 9
			check(plan.UpdateInstanceTransforms(0, 1, row))
			plan.ClearColor[0] = float32(math.NaN())
			if _, err := plan.Frame(3, 1); err == nil {
				t.Fatal("invalid color accepted")
			}
			plan.ClearColor[0] = 0
			play(3, 1, 4, uint64(tc.stride))
			writes := calls["writeBuffer"]
			delta := writes[len(writes)-1]
			read := func(v js.Value, offset int) float32 {
				var data [4]byte
				if js.CopyBytesToGo(data[:], v.Call("subarray", offset, offset+4)) != len(data) {
					t.Fatal("short instance upload")
				}
				return math.Float32frombits(binary.LittleEndian.Uint32(data[:]))
			}
			if delta[1].Int() != 2*tc.stride || delta[2].Length() != tc.stride || read(delta[2], 12*4) != row[12] {
				t.Fatal("retry lost updated translation or wrote outside the changed row")
			}
			check(plan.UpdateInstanceTransforms(0, 1, row))
			check(plan.SetInstanceTransforms(2, row[:0]))
			play(4, 1, 3, 0)
			if tc.stride == 80 {
				check(plan.UpdateInstances(1, 0, append(row, 1, .5, .25, .75)))
			}
			check(player.Reset(2))
			play(5, 2, 3, full)
			writes = calls["writeBuffer"]
			if len(writes) != 12 || len(calls["createBuffer"]) != 10 || len(calls["createRenderPipeline"]) != 2 {
				t.Fatal("expected one set of resources per epoch")
			}
			restored := writes[len(writes)-3][2]
			if restored.Length() != 6*tc.stride || read(restored, 2*tc.stride+12*4) != row[12] ||
				tc.stride == 80 && read(restored, 3*tc.stride+19*4) != .75 {
				t.Fatal("epoch reset did not restore current transforms and pending tint")
			}
		})
	}
}
