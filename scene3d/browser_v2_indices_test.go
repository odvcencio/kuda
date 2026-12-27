package scene3d

import (
	"math"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserPlanV2ActiveIndexBounds(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:2]
	s.Objects[0].Mesh.Vertices = s.Objects[0].Mesh.Vertices[:4]
	s.Objects[1].Mesh.Vertices = s.Objects[1].Mesh.Vertices[:3]
	if err := s.SetInstances(0, slices.Concat(instanceRow(1, .5), instanceRow(2, 1))); err != nil {
		t.Fatal(err)
	}
	skin := testSkinV2(4, 1)
	for i := range skin.Influences {
		skin.Influences[i].Weights[0] = 1
	}
	p, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), BrowserPlanOptionsV2{
		Indices: map[ObjectID][]int{0: {3, 2, 0, 0, 1, 2}},
		Skins:   map[ObjectID]BrowserSkinV2{0: skin},
		Overlay: BrowserDepthOverlayV2{Objects: []ObjectID{0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(100, func() {
		for _, count := range [...]int{6, 0, 3} {
			if err := p.SetActiveIndexCount(0, count); err != nil {
				t.Fatal(err)
			}
		}
	}); n != 0 {
		t.Fatalf("index count allocated %g objects", n)
	}
	before := slices.Clone(p.ranges)
	for _, err := range []error{
		(*BrowserPlanV2)(nil).SetActiveIndexCount(0, 0),
		p.SetActiveIndexCount(-1, 0), p.SetActiveIndexCount(2, 0),
		p.SetActiveIndexCount(1, 0), p.SetActiveIndexCount(1, 3),
		p.SetActiveIndexCount(0, -3), p.SetActiveIndexCount(0, 4),
		p.SetActiveIndexCount(0, 9), p.SetActiveIndexCount(0, math.MaxInt-math.MaxInt%3),
		p.SetActiveVertexCount(0, 3),
	} {
		if err == nil || !slices.Equal(before, p.ranges) {
			t.Fatal("invalid edit accepted or changed a draw")
		}
	}
	// The overlay still draws last. Its first triangle uses the last vertex
	// on both instances, even after an epoch change.
	for i, count := range []uint32{3, 0, 6} {
		if i != 0 {
			if err := p.SetActiveIndexCount(0, int(count)); err != nil {
				t.Fatal(err)
			}
		}
		frame, err := p.Frame(uint64(i+1), uint32(i+1))
		if err != nil {
			t.Fatal(err)
		}
		f, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DefaultDeviceLimits())
		if err != nil {
			t.Fatal(err)
		}
		var draws [][]uint32
		for _, r := range f.Records {
			if r.Opcode == gfx3d.GpuOpDraw || r.Opcode == gfx3d.GpuOpDrawIndexed {
				draws = append(draws, r.Words)
			}
		}
		want := [][]uint32{{3, 1, 0, 0}}
		if count > 0 {
			want = append(want, []uint32{count, 2, 0, 0, 1})
		}
		if !slices.EqualFunc(draws, want, slices.Equal[[]uint32]) {
			t.Fatalf("active count %d: draws %v, want %v", count, draws, want)
		}
	}
}

func TestBrowserPlanV2ActiveIndexReplay(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:2]
	s.Objects[1].Mesh.Vertices = make([]Vertex, 65537)
	caps := indexedTestSurface()
	p, err := BuildBrowserPlanV2(s, caps, map[ObjectID][]int{0: {0, 1, 2}, 1: {65536, 0, 1, 2, 3, 4}})
	check(err)
	d := &indexedDevice{t: t}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
	defer player.Close()
	var id uint64
	submit := func(epoch uint32, uploaded uint64, want ...string) {
		t.Helper()
		id++
		d.draws, d.ranges = nil, nil
		frame, err := p.Frame(id, epoch)
		check(err)
		r, err := player.Replay(frame)
		check(err)
		if !slices.Equal(d.draws, want) || r.UploadedBytes != uploaded {
			t.Fatalf("frame %d: draws %v and %d uploaded bytes, want %v and %d", id, d.draws, r.UploadedBytes, want, uploaded)
		}
		if len(want) == 2 && d.ranges[len(d.ranges)-1] != [3]uint32{gfx3d.GpuIndexUint32, 8, 24} {
			t.Fatalf("truncated index binding %v", d.ranges)
		}
	}
	full := uint64(len(p.vertices) + len(p.indices) + len(p.uniforms) + len(p.materials))
	submit(1, full, "indexed 3", "indexed 6")
	check(p.SetActiveIndexCount(1, 3))
	submit(1, 0, "indexed 3", "indexed 3")
	check(p.SetActiveIndexCount(1, 0))
	check(p.SetVisible(1, true))
	submit(1, 0, "indexed 3")
	check(p.SetVisible(1, false))
	check(p.SetActiveIndexCount(1, 3))
	submit(1, 0, "indexed 3")
	check(p.SetVisible(1, true))
	p.ClearColor[0] = float32(math.NaN())
	if _, err := p.Frame(id+1, 2); err == nil {
		t.Fatal("invalid reset accepted")
	}
	p.ClearColor[0] = 0
	submit(2, full, "indexed 3", "indexed 3")
	check(p.SetActiveIndexCount(1, 6))
	submit(2, 0, "indexed 3", "indexed 6")
}
