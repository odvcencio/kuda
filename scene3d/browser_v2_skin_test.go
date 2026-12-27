package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func testSkinV2(vertices, joints int) BrowserSkinV2 {
	s := BrowserSkinV2{Influences: make([]SkinVertex, vertices), Palette: make([]gfx3d.Mat4f, joints)}
	for i := range s.Palette {
		s.Palette[i] = gfx3d.IdentityMat4()
		s.Palette[i][12] = float32(i)
	}
	return s
}

func TestBrowserPlanV2SkinValidation(t *testing.T) {
	scene := BuildDefaultDemoScene()
	n := len(scene.Objects[0].Mesh.Vertices)
	build := func(id ObjectID, s BrowserSkinV2) (*BrowserPlanV2, error) {
		return BuildBrowserPlanV2WithOptions(scene, indexedTestSurface(), BrowserPlanOptionsV2{Skins: map[ObjectID]BrowserSkinV2{id: s}})
	}
	bad := func(id ObjectID, s BrowserSkinV2, why string) {
		t.Helper()
		if p, err := build(id, s); p != nil || err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("expected %q, got %v", why, err)
		}
	}
	bad(-1, BrowserSkinV2{}, "unknown object")
	bad(ObjectID(len(scene.Objects)), BrowserSkinV2{}, "unknown object")
	bad(0, testSkinV2(n-1, 2), "one skin row")
	bad(0, testSkinV2(n+1, 2), "one skin row")
	bad(0, testSkinV2(n, 0), "joints")
	bad(0, BrowserSkinV2{Influences: make([]SkinVertex, n), Palette: make([]gfx3d.Mat4f, 65537)}, "joints")
	scene.Objects[2].Mesh.Vertices = nil
	bad(2, testSkinV2(0, 1), "nonempty")
	s := testSkinV2(n, 2)
	for _, weight := range []float32{-1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		s.Influences[1].Weights[3] = weight
		bad(0, s, "vertex 1")
	}
	s.Influences[1] = SkinVertex{Joints: [4]uint16{0, 1, 2}, Weights: [4]float32{1, 1, 1}}
	bad(0, s, "joint 2")
	// Weights are normalized in f64 so even extreme finite sums are safe.
	s.Influences[1].Weights = [4]float32{math.MaxFloat32, math.MaxFloat32}
	s.Palette[1][3] = .5
	bad(0, s, "affine")
	s.Palette[1][3] = 0
	p, err := build(0, s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Frame(1, 1); err != nil {
		t.Fatal(err)
	}
	if got := testing.AllocsPerRun(100, func() {
		s.Palette[0][12]++
		if err := p.SetSkinPalette(0, s.Palette); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Fatalf("pose change allocated %g objects", got)
	}
	before := bytes.Clone(p.skins.palette)
	s.Palette[0][12] = -20
	for _, err := range []error{
		(*BrowserPlanV2)(nil).SetSkinPalette(0, s.Palette),
		(&BrowserPlanV2{}).SetSkinPalette(0, s.Palette),
		p.SetSkinPalette(-1, s.Palette),
		p.SetSkinPalette(1, s.Palette),
		p.SetSkinPalette(ObjectID(len(scene.Objects)), s.Palette),
		p.SetSkinPalette(0, nil),
		p.SetSkinPalette(0, s.Palette[:1]),
		p.SetSkinPalette(0, append(s.Palette, s.Palette[0])),
	} {
		if err == nil {
			t.Fatal("invalid palette update accepted")
		}
	}
	for _, tc := range []struct {
		i     int
		value float32
	}{
		{3, 1}, {7, 1}, {11, math.SmallestNonzeroFloat32}, {15, 0},
		{0, float32(math.NaN())}, {13, float32(math.Inf(1))},
	} {
		s.Palette[1] = gfx3d.IdentityMat4()
		s.Palette[1][tc.i] = tc.value
		if err := p.SetSkinPalette(0, s.Palette); err == nil {
			t.Fatalf("invalid matrix accepted: %v", tc)
		}
	}
	if !bytes.Equal(before, p.skins.palette) || !p.skins.ranges[0].dirty {
		t.Fatal("rejected edit changed the pending pose")
	}
}

func TestBrowserPlanV2SkinSetupLimits(t *testing.T) {
	// A shared 4 MiB input palette would fill the 64 MiB budget if
	// copied to 16 independently animated objects, even before geometry.
	shared := testSkinV2(3, 1<<16)
	for _, tc := range []struct {
		n      int
		reason string
	}{
		{16, "frame size"},
		{int((gfx3d.DefaultDeviceLimits().MaxRecords - 19) / 4), "record limits"},
	} {
		p := &BrowserPlanV2{ranges: make([]meshRangeV2, tc.n), uniforms: make([]byte, tc.n*uniformStrideV2)}
		input := map[ObjectID]BrowserSkinV2{0: shared}
		for i := range p.ranges {
			p.ranges[i].vertexCount = 3
			if tc.n == 16 {
				input[ObjectID(i)] = shared
			}
		}
		if err := p.snapshotSkins(input); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("expected %q before skin allocations, got %v", tc.reason, err)
		}
		if p.skins != nil && (p.skins.influences != nil || p.skins.palette != nil) {
			t.Fatal("allocated oversized snapshot")
		}
	}
}

func TestBrowserPlanV2SkinTexturesAndOverlay(t *testing.T) {
	scene := BuildDefaultDemoScene()
	if err := scene.SetInstances(1, instanceRow(3, .75)); err != nil {
		t.Fatal(err)
	}
	image := mipImage(2, 2, 15)
	a, b := testSkinV2(len(scene.Objects[0].Mesh.Vertices), 2), testSkinV2(len(scene.Objects[1].Mesh.Vertices), 3)
	b.Influences[0].Weights[0] = 1
	opts := BrowserPlanOptionsV2{
		BaseColorTextures: map[ObjectID]*RGBA8Texture{0: &image, 1: &image},
		Overlay:           BrowserDepthOverlayV2{Objects: []ObjectID{1, 3}},
	}
	var first []byte
	for _, skins := range []map[ObjectID]BrowserSkinV2{{0: a, 1: b}, {1: b, 0: a}} {
		opts.Skins = skins
		p, err := BuildBrowserPlanV2WithMipmaps(scene, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{&image: {mipImage(1, 1, 75)}})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := p.Frame(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if first != nil && !bytes.Equal(frame, first) {
			t.Fatal("setup depends on skin map iteration order")
		}
		first = frame
		f, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DefaultDeviceLimits())
		if err != nil {
			t.Fatal(err)
		}
		var textureWrites, storageBuffers, passes int
		for _, r := range f.Records {
			switch r.Opcode {
			case gfx3d.GpuResBuffer:
				if r.Words[2] == gfx3d.GpuUsageStorage|gfx3d.GpuUsageCopyDst {
					storageBuffers++
				}
			case gfx3d.GpuOpWriteTexture:
				textureWrites++
			case gfx3d.GpuOpBeginRenderPass:
				passes++
			}
		}
		if f.Draws != 4 || storageBuffers != 2 || textureWrites != 3 || passes != 1 {
			t.Fatalf("draws=%d storage=%d texture writes=%d passes=%d", f.Draws, storageBuffers, textureWrites, passes)
		}
	}
}

type skinDeviceV2 struct {
	*vertexDeviceV2
	groups [][]gfx3d.ReplayBinding
}

func (d *skinDeviceV2) CreatePipeline(shader gfx3d.ReplayResource, p gfx3d.PipelineDescriptor) (gfx3d.ReplayResource, error) {
	want := []gfx3d.BindingSize{
		{Group: 0, Binding: 0, Size: 144}, {Group: 0, Binding: 1, Size: 24},
		{Group: 0, Binding: 2, Size: 64}, {Group: 1, Binding: 0, Size: 64},
	}
	if !slices.Equal(p.MinBindingSizes, want) {
		d.t.Fatalf("wrong skin layout %v", p.MinBindingSizes)
	}
	for _, b := range p.WebGPU.BindGroups[0][1:] {
		if b.Visibility != gfx3d.WebGPUVertex || b.Kind != gfx3d.GpuBindingReadStorage || b.Dynamic {
			d.t.Fatalf("invalid skin binding %+v", b)
		}
	}
	return d.vertexDeviceV2.CreatePipeline(shader, p)
}

func (d *skinDeviceV2) CreateBindGroup(p gfx3d.ReplayResource, index uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if index != 0 {
		return d.indexedDevice.CreateBindGroup(p, index, b)
	}
	if len(b) != 3 || b[0].Size != 144 || !b[0].Dynamic || b[1].Size != 7*24 || b[2].Size != 33*64 {
		d.t.Fatalf("wrong frame group %+v", b)
	}
	d.groups = append(d.groups, slices.Clone(b))
	return d.resource()
}

func TestBrowserPlanV2SkinReplay(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	scene := BuildDefaultDemoScene()
	scene.Objects = scene.Objects[:3]
	for i, n := range []int{3, 4, 3} {
		scene.Objects[i].Mesh.Vertices = scene.Objects[i].Mesh.Vertices[:n]
	}
	check(scene.SetInstanceTransforms(1, slices.Concat(identityInstance[:16], identityInstance[:16])))
	scene.Objects[1].Mesh.Vertices[2].UV = [2]float32{.375, .625}
	mesh := slices.Concat(scene.Objects[0].Mesh.Vertices, scene.Objects[1].Mesh.Vertices, scene.Objects[2].Mesh.Vertices)
	a, b := testSkinV2(4, 4), testSkinV2(3, 29)
	a.Influences[0] = SkinVertex{[4]uint16{2, 3, 0, 1}, [4]float32{1, 2, 3, 2}}
	a.Influences[1].Joints = [4]uint16{65535, 65535, 65535, 65535}
	b.Influences[0] = SkinVertex{[4]uint16{65535, 28}, [4]float32{0, .125}}
	a.Palette[2][0], a.Palette[2][5] = -2, 3 // reflection and non-uniform scale
	opts := BrowserPlanOptionsV2{
		Indices: map[ObjectID][]int{1: {0, 1, 2, 2, 3, 0}},
		Skins:   map[ObjectID]BrowserSkinV2{2: b, 1: a},
		Overlay: BrowserDepthOverlayV2{Objects: []ObjectID{1}},
	}
	p, err := BuildBrowserPlanV2WithOptions(scene, indexedTestSurface(), opts)
	check(err)
	pose := slices.Clone(b.Palette)
	clear(opts.Skins)
	clear(a.Influences)
	clear(b.Influences)
	clear(b.Palette)
	clear(scene.Objects[1].Mesh.Vertices)
	d := &skinDeviceV2{vertexDeviceV2: &vertexDeviceV2{indexedDevice: &indexedDevice{t: t}}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	submit := func(id uint64, epoch, draws uint32, writes int) uint64 {
		t.Helper()
		d.groups, d.uploads = nil, nil
		frame, err := p.Frame(id, epoch)
		check(err)
		r, err := player.Replay(frame)
		check(err)
		if r.Draws != draws || len(d.uploads) != writes {
			t.Fatalf("frame %d: %d draws and %d writes, want %d and %d", id, r.Draws, len(d.uploads), draws, writes)
		}
		return r.UploadedBytes
	}
	full := submit(1, 1, 3, 7)
	rows, palette := d.uploads[3], d.uploads[4]
	if len(d.groups) != 2 || !bytes.Equal(d.uploads[0].data, verticesToBytes(mesh)) {
		t.Fatal("missing pipeline or bind mesh changed")
	}
	for _, g := range d.groups {
		if g[1].Resource != rows.buffer || g[2].Resource != palette.buffer {
			t.Fatal("pipelines did not share the skin buffers")
		}
	}
	f32 := func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	if !bytes.Equal(rows.data[:8], []byte{2, 0, 3, 0, 0, 0, 1, 0}) ||
		f32(rows.data[8:]) != .125 || f32(rows.data[12:]) != .25 || f32(rows.data[16:]) != .375 || f32(rows.data[20:]) != .25 ||
		!bytes.Equal(rows.data[24:48], make([]byte, 24)) ||
		!bytes.Equal(rows.data[96:104], []byte{0, 0, 28, 0, 0, 0, 0, 0}) || f32(rows.data[108:]) != 1 {
		t.Fatalf("wrong skin rows %x", rows.data)
	}
	if f32(palette.data[2*64:]) != -2 || f32(palette.data[2*64+20:]) != 3 || f32(palette.data[32*64+48:]) != 28 {
		t.Fatal("mesh-space joint matrices lost")
	}
	for i, want := range [][3]uint32{{0, 0, 0}, {0, 0, 4}, {4, 4, 3}} {
		u := d.uploads[5].data[i*256+128:]
		if got := [3]uint32{binary.LittleEndian.Uint32(u), binary.LittleEndian.Uint32(u[4:]), binary.LittleEndian.Uint32(u[8:])}; got != want {
			t.Fatalf("object %d: first vertex, first joint, count = %v, want %v", i, got, want)
		}
	}
	check(p.SetVisible(2, false))
	pose[7][13] = 6
	check(p.SetSkinPalette(2, pose))
	pose[7][13] = 10
	p.ClearColor[0] = float32(math.NaN())
	if _, err := p.Frame(2, 1); err == nil {
		t.Fatal("invalid frame accepted")
	}
	p.ClearColor[0] = 0
	if submit(2, 1, 2, 1) != 64 || d.uploads[0].buffer != palette.buffer || d.uploads[0].offset != 11*64 || f32(d.uploads[0].data[52:]) != 6 {
		t.Fatal("pending hidden joint did not survive a failed encode and caller mutation")
	}
	check(p.SetVisible(2, true))
	check(p.SetSkinPalette(2, pose))
	pose[7][13] = 6
	check(p.SetSkinPalette(2, pose))
	check(p.SetSkinPalette(1, a.Palette))
	if submit(3, 1, 3, 0) != 0 {
		t.Fatal("unchanged or reverted pose uploaded")
	}
	pose[2][14], pose[16][14] = -3, 1
	check(p.SetSkinPalette(2, pose))
	if submit(4, 1, 3, 1) != 15*64 || d.uploads[0].offset != 6*64 {
		t.Fatal("noncontiguous changes were not coalesced")
	}
	mesh[5].Pos[2] = -2
	check(p.UpdateVertices(1, 2, mesh[5:6]))
	if submit(5, 1, 3, 1) != 32 || !bytes.Equal(d.uploads[0].data, verticesToBytes(mesh[5:6])) {
		t.Fatal("bind-pose edit should only update the vertex buffer")
	}
	pose[0][13] = -12
	check(p.SetSkinPalette(2, pose))
	p.Camera.Eye.X++
	if submit(6, 2, 3, 7) != full || !bytes.Equal(d.uploads[0].data, verticesToBytes(mesh)) || !bytes.Equal(d.uploads[3].data, rows.data) ||
		f32(d.uploads[4].data[4*64+52:]) != -12 || f32(d.uploads[4].data[11*64+52:]) != 6 ||
		binary.LittleEndian.Uint32(d.uploads[5].data[512+132:]) != 4 {
		t.Fatal("epoch reset lost skin resources or current pose")
	}
	submit(7, 2, 3, 0)
	player.Close()
	if d.live != 0 {
		t.Fatalf("%d resources leaked", d.live)
	}
}
