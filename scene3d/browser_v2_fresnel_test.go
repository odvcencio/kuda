package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func curvedTestLayer() BrowserFresnelV2 {
	return BrowserFresnelV2{
		Face:  gfx3d.Vec4f{X: .12, Y: .25, Z: .35, W: .15},
		Rim:   gfx3d.Vec4f{X: .25, Y: .55, Z: .85, W: .75},
		Power: 2.2, Glint: gfx3d.Vec4f{X: .3, Y: .4, Z: .5, W: .09}, GlintPower: 96,
		LightDirection: gfx3d.Vec3f{Y: 3, Z: 4},
	}
}

func TestBrowserPlanV2FresnelValidation(t *testing.T) {
	scene := BuildDefaultDemoScene()
	build := func(id ObjectID, f BrowserFresnelV2) (*BrowserPlanV2, error) {
		return BuildBrowserPlanV2WithOptions(scene, indexedTestSurface(), BrowserPlanOptionsV2{Fresnel: map[ObjectID]BrowserFresnelV2{id: f}})
	}
	good := curvedTestLayer()
	p, err := build(1, good)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := build(-1, good); err == nil {
		t.Fatal("accepted negative object ID")
	}
	if _, err := build(4, good); err == nil {
		t.Fatal("accepted missing object ID")
	}
	if p.SetFresnel(2, good) == nil || p.SetFresnel(4, good) == nil || (*BrowserPlanV2)(nil).SetFresnel(1, good) == nil {
		t.Fatal("accepted missing layer")
	}
	before := bytes.Clone(p.materials)
	for i, edit := range []func(*BrowserFresnelV2){
		func(f *BrowserFresnelV2) { f.Face.X = -1 },
		func(f *BrowserFresnelV2) { f.Rim.W = 1.01 },
		func(f *BrowserFresnelV2) { f.Rim.Y = float32(math.NaN()) },
		func(f *BrowserFresnelV2) { f.Power = 0 },
		func(f *BrowserFresnelV2) { f.Power = float32(math.Inf(1)) },
		func(f *BrowserFresnelV2) { f.Glint.Z = -1 },
		func(f *BrowserFresnelV2) { f.Glint.W = 2 },
		func(f *BrowserFresnelV2) { f.GlintPower = 0 },
		func(f *BrowserFresnelV2) { f.GlintPower = float32(math.NaN()) },
		func(f *BrowserFresnelV2) { f.LightDirection = gfx3d.Vec3f{} },
		func(f *BrowserFresnelV2) { f.LightDirection.X = float32(math.Inf(-1)) },
	} {
		bad := good
		edit(&bad)
		if _, err := build(1, bad); err == nil || p.SetFresnel(1, bad) == nil {
			t.Fatalf("accepted invalid layer %d", i)
		}
	}
	if p.fresnelEnd != 0 || !bytes.Equal(p.materials, before) {
		t.Fatal("bad edit affected the pending layer")
	}
	if n := testing.AllocsPerRun(100, func() {
		good.Power++
		if err := p.SetFresnel(1, good); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("changing Fresnel layer allocated %g objects", n)
	}
	p.Camera.Eye.Y = float32(math.NaN())
	if _, err := p.Frame(1, 1); err == nil {
		t.Fatal("accepted a non-finite eye")
	}
}

func TestBrowserPlanV2FresnelTextureAndHierarchy(t *testing.T) {
	scene := BuildDefaultDemoScene()
	f := curvedTestLayer()
	f.Glint, f.LightDirection, f.GlintPower = gfx3d.Vec4f{}, gfx3d.Vec3f{}, 0
	tex := mipImage(2, 2, 7)
	opts := BrowserPlanOptionsV2{
		Fresnel:           map[ObjectID]BrowserFresnelV2{0: f, 3: f},
		BaseColorTextures: map[ObjectID]*RGBA8Texture{0: &tex, 3: &tex},
		Overlay:           BrowserDepthOverlayV2{Objects: []ObjectID{2, 0}},
	}
	p, err := BuildBrowserPlanV2WithMipmaps(scene, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{&tex: {mipImage(1, 1, 10)}})
	if err != nil {
		t.Fatal(err)
	}
	tr := gfx3d.IdentityTransform()
	tr.Translation = gfx3d.Vec3f{X: 4, Y: -1, Z: 3}
	if err := p.SetTransform(1, tr); err != nil {
		t.Fatal(err)
	}
	raw, err := p.Frame(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(raw, p.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil {
		t.Fatal(err)
	}
	var order []uint32
	var textures, passes, frameGroups int
	for _, r := range decoded.Records {
		switch r.Opcode {
		case gfx3d.GpuOpWriteTexture:
			textures++
		case gfx3d.GpuOpBeginRenderPass:
			passes++
		case gfx3d.GpuOpSetBindGroup:
			if r.Words[0] == 0 {
				order = append(order, binary.LittleEndian.Uint32(r.Data)/256)
			}
		case gfx3d.GpuResBindGroup:
			size := binary.LittleEndian.Uint32(r.Data[16:])
			if r.Words[2] == 0 {
				frameGroups++
				if size != 208 {
					t.Fatalf("frame size %d", size)
				}
			} else if size != 144 || r.Words[3] != 3 {
				t.Fatalf("textured material binding size=%d count=%d", size, r.Words[3])
			}
		}
	}
	if decoded.Draws != 4 || passes != 1 || frameGroups != 2 || textures != 3 || !slices.Equal(order, []uint32{1, 0, 2, 3}) {
		t.Fatalf("draws=%d passes=%d frame groups=%d textures=%d order=%v", decoded.Draws, passes, frameGroups, textures, order)
	}
	// The child inherits the parent's translation. The frame's world
	// matrix must not include the camera projection.
	want := tr.ToMat4().Mul(scene.Graph.Nodes[scene.Objects[3].NodeID].Local.ToMat4())
	checkInstanceData(t, p.uniforms[3*256+128:3*256+192], want[:])
	if !bytes.Equal(p.materials[3*256+96:3*256+128], make([]byte, 32)) {
		t.Fatal("missing glint generated specular data")
	}
}

type curvedDeviceV2 struct{ *vertexDeviceV2 }

func (d *curvedDeviceV2) CreatePipeline(_ gfx3d.ReplayResource, p gfx3d.PipelineDescriptor) (gfx3d.ReplayResource, error) {
	s := p.WebGPU
	if !slices.Equal(p.VertexStrides, []uint32{32, 80}) || !slices.Equal(s.Blend, []string{"alpha"}) ||
		p.ID == 1 && (!s.DepthWrite || s.DepthCompare != gfx3d.CompareLess) ||
		p.ID == 2 && (s.DepthWrite || s.DepthCompare != gfx3d.CompareLessEqual) {
		d.t.Fatalf("unexpected layer pipeline %d: %+v", p.ID, s)
	}
	return d.resource()
}
func (d *curvedDeviceV2) CreateBindGroup(_ gfx3d.ReplayResource, group uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if !b[0].Dynamic || group == 0 && (b[0].Size != 224 || len(b) != 3) || group == 1 && (b[0].Size != 144 || len(b) != 1) {
		d.t.Fatalf("unexpected bindings %d: %+v", group, b)
	}
	return d.resource()
}

func TestBrowserPlanV2FresnelReplay(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	scene := BuildDefaultDemoScene()
	scene.Objects = scene.Objects[:3]
	scene.Objects[1].Mesh.Vertices = scene.Objects[1].Mesh.Vertices[:4]
	scene.Objects[1].Material.PBR.BaseColor.W = .6
	check(scene.SetInstances(1, slices.Concat(instanceRow(3, .5), instanceRow(4, .75))))
	skin := testSkinV2(4, 1)
	for i := range skin.Influences {
		skin.Influences[i].Weights[0] = 1
	}
	layer := curvedTestLayer()
	opts := BrowserPlanOptionsV2{
		Skins:   map[ObjectID]BrowserSkinV2{1: skin},
		Indices: map[ObjectID][]int{1: {0, 1, 2, 2, 3, 0}},
		Fresnel: map[ObjectID]BrowserFresnelV2{1: layer},
	}
	p, err := BuildBrowserPlanV2WithOptions(scene, indexedTestSurface(), opts)
	check(err)
	clear(opts.Fresnel)
	d := &curvedDeviceV2{&vertexDeviceV2{indexedDevice: &indexedDevice{t: t}}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	defer player.Close()
	submit := func(id uint64, epoch uint32, writes int) uint64 {
		t.Helper()
		d.uploads, d.bindings = nil, nil
		data, err := p.Frame(id, epoch)
		check(err)
		got, err := player.Replay(data)
		check(err)
		if got.Draws != 3 || len(d.uploads) != writes ||
			!slices.Equal(d.bindings, [][2]uint32{{0, 0}, {1, 0}, {0, 512}, {1, 512}, {0, 256}, {1, 256}}) {
			t.Fatalf("frame %d: %d draws, %d writes, order %v", id, got.Draws, len(d.uploads), d.bindings)
		}
		return got.UploadedBytes
	}
	full := submit(1, 1, 7)
	frame, material := d.uploads[5], d.uploads[6]
	u, m := frame.data[256:], material.data[256:]
	checkInstanceData(t, u[144:208], scene.Graph.Nodes[scene.Objects[1].NodeID].World[:])
	checkInstanceData(t, u[208:224], []float32{p.Camera.Eye.X, p.Camera.Eye.Y, p.Camera.Eye.Z, 1})
	checkInstanceData(t, u[120:124], []float32{1})
	if binary.LittleEndian.Uint32(u[136:]) != 4 || !bytes.Equal(material.data[64:144], make([]byte, 80)) {
		t.Fatal("layer overwrote skin or ordinary material")
	}
	checkInstanceData(t, m[12:16], []float32{.6})
	checkInstanceData(t, m[64:144], []float32{.12, .25, .35, .15, .25, .55, .85, .75, .3, .4, .5, .09, 0, .6, .8, 96, 2.2, 0, 0, 0})
	check(p.SetFresnel(1, layer))
	if submit(2, 1, 0) != 0 {
		t.Fatal("unchanged material uploaded")
	}
	layer.Rim.W = .85
	check(p.SetFresnel(1, layer))
	p.ClearColor[0] = float32(math.NaN())
	if _, err := p.Frame(3, 1); err == nil {
		t.Fatal("expected invalid frame")
	}
	p.ClearColor[0] = 0
	if submit(3, 1, 1) != 80 || d.uploads[0].buffer != material.buffer || d.uploads[0].offset != 320 {
		t.Fatal("layer edit lost or rewrote other attributes")
	}
	checkInstanceData(t, d.uploads[0].data[28:32], []float32{.85})
	skin.Palette[0][13] = 1.25
	check(p.SetSkinPalette(1, skin.Palette))
	if submit(4, 1, 1) != 64 {
		t.Fatal("rigid joint update rewrote static data")
	}
	p.Camera.Eye.X += 2
	if submit(5, 1, 1) != 3*256 || d.uploads[0].buffer != frame.buffer {
		t.Fatal("camera rewrote materials")
	}
	checkInstanceData(t, d.uploads[0].data[256+208:256+212], []float32{p.Camera.Eye.X})
	check(p.SetMaterial(1, MatteMaterial("blue", .1, .2, .4, .1)))
	submit(6, 1, 2)
	if submit(7, 2, 7) != full {
		t.Fatal("incomplete epoch reset")
	}
	checkInstanceData(t, d.uploads[6].data[256+92:256+96], []float32{.85})
	checkInstanceData(t, d.uploads[4].data[52:56], []float32{1.25})
	submit(8, 2, 0)
}
