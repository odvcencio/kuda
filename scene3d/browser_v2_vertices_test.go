package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserPlanV2ActiveVertexBounds(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:3]
	s.Objects[2].Mesh.Vertices = nil
	if err := s.SetInstanceTransforms(0, slices.Concat(identityInstance[:16], identityInstance[:16])); err != nil {
		t.Fatal(err)
	}
	p, err := BuildBrowserPlanV2(s, indexedTestSurface(), map[ObjectID][]int{1: {0, 1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetActiveVertexCount(2, 0); err != nil {
		t.Fatal(err)
	}
	if got := testing.AllocsPerRun(100, func() {
		for _, n := range [...]int{6, 0, 3} {
			if err := p.SetActiveVertexCount(0, n); err != nil {
				t.Fatal(err)
			}
		}
	}); got != 0 {
		t.Fatalf("changing the draw count allocated %g objects", got)
	}
	for _, err := range []error{
		(*BrowserPlanV2)(nil).SetActiveVertexCount(0, 0),
		p.SetActiveVertexCount(-1, 0),
		p.SetActiveVertexCount(3, 0),
		p.SetActiveVertexCount(0, -3),
		p.SetActiveVertexCount(0, 4),
		p.SetActiveVertexCount(0, 9),
		p.SetActiveVertexCount(0, math.MaxInt-math.MaxInt%3),
		p.SetActiveVertexCount(1, 0),
		p.SetActiveVertexCount(1, 3),
		p.SetActiveVertexCount(2, 3),
	} {
		if err == nil {
			t.Fatal("invalid draw count accepted")
		}
	}
	frame, err := p.Frame(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil {
		t.Fatal(err)
	}
	var draw, indexed []uint32
	for _, r := range decoded.Records {
		switch r.Opcode {
		case gfx3d.GpuOpDraw:
			draw = r.Words
		case gfx3d.GpuOpDrawIndexed:
			indexed = r.Words
		}
	}
	if decoded.Draws != 2 || !slices.Equal(draw, []uint32{3, 2, 0, 1}) || !slices.Equal(indexed, []uint32{3, 1, 0, 0, 0}) {
		t.Fatalf("unexpected draws %v and %v", draw, indexed)
	}
}

func TestBrowserPlanV2VertexBounds(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects[1].Mesh.Vertices = nil
	p, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
	if err != nil {
		t.Fatal(err)
	}
	n := len(s.Objects[0].Mesh.Vertices)
	if err := p.UpdateVertices(0, n, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.UpdateVertices(1, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Frame(1, 1); err != nil {
		t.Fatal(err)
	}
	row := []Vertex{{UV: [2]float32{.25, .75}}}
	if err := p.UpdateVertices(0, 1, row); err != nil {
		t.Fatal(err)
	}
	before, ranges := bytes.Clone(p.vertices), slices.Clone(p.ranges)
	for _, err := range []error{
		(*BrowserPlanV2)(nil).UpdateVertices(0, 0, nil),
		p.UpdateVertices(-1, 0, nil),
		p.UpdateVertices(ObjectID(len(s.Objects)), 0, row),
		p.UpdateVertices(0, -1, nil),
		p.UpdateVertices(0, n+1, nil),
		p.UpdateVertices(0, math.MaxInt, row),
		p.UpdateVertices(0, n, row),
		p.UpdateVertices(1, 0, row),
		p.UpdateVertices(0, n-1, []Vertex{{}, {}}),
	} {
		if err == nil {
			t.Fatal("invalid vertex range accepted")
		}
	}
	for _, bad := range []Vertex{
		{Pos: [3]float32{float32(math.NaN())}},
		{Normal: [3]float32{0, 0, float32(math.Inf(1))}},
		{UV: [2]float32{0, float32(math.Inf(-1))}},
	} {
		if p.UpdateVertices(0, 0, []Vertex{row[0], bad}) == nil {
			t.Fatal("non-finite vertex accepted")
		}
	}
	if !bytes.Equal(p.vertices, before) || !slices.Equal(p.ranges, ranges) {
		t.Fatal("invalid updates changed data or pending writes")
	}
	if got := testing.AllocsPerRun(100, func() {
		row[0].Pos[0]++
		if err := p.UpdateVertices(0, 0, row); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Fatalf("updating a vertex allocated %g objects", got)
	}
}

type vertexWriteV2 struct {
	buffer gfx3d.ReplayResource
	offset uint32
	data   []byte
}

// Extend the indexed replay spy to capture both the mesh and instance slots.
type vertexDeviceV2 struct {
	*indexedDevice
	uploads []vertexWriteV2
}

func (d *vertexDeviceV2) Queue() gfx3d.ReplayQueue { return d }
func (d *vertexDeviceV2) WriteBuffer(buffer gfx3d.ReplayResource, offset uint32, data []byte) error {
	d.uploads = append(d.uploads, vertexWriteV2{buffer, offset, bytes.Clone(data)})
	return nil
}
func (d *vertexDeviceV2) CreatePipeline(_ gfx3d.ReplayResource, p gfx3d.PipelineDescriptor) (gfx3d.ReplayResource, error) {
	if !slices.Equal(p.VertexStrides, []uint32{32, 64}) {
		d.t.Fatalf("unexpected strides %v", p.VertexStrides)
	}
	return d.resource()
}
func (d *vertexDeviceV2) CreateCommandEncoder() (gfx3d.ReplayCommandEncoder, error) { return d, nil }
func (d *vertexDeviceV2) BeginRenderPass([]gfx3d.ReplayColor, *gfx3d.ReplayDepth, uint32) (gfx3d.ReplayRenderPass, error) {
	return d, nil
}
func (d *vertexDeviceV2) SetVertexBufferRange(slot uint32, _ gfx3d.ReplayResource, off, size uint32) error {
	d.ranges = append(d.ranges, [3]uint32{slot, off, size})
	return nil
}
func (d *vertexDeviceV2) DrawIndexed(n, instances, first uint32, base int32, start uint32) error {
	if n != 6 || instances != 2 || first != 0 || base != 0 || start != 1 {
		d.t.Fatal("indexed draw changed topology or instance range")
	}
	return nil
}

func TestBrowserPlanV2VertexReplay(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:3]
	// Ordinary triangle, indexed panel with an idle instance slot, hidden triangle.
	s.Objects[0].Mesh.Vertices = s.Objects[0].Mesh.Vertices[:3]
	s.Objects[1].Mesh.Vertices = s.Objects[1].Mesh.Vertices[:4]
	s.Objects[2].Mesh.Vertices = s.Objects[2].Mesh.Vertices[:3]
	s.Objects[2].Visible = false
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.SetInstanceTransforms(1, nil))
	idx := map[ObjectID][]int{1: {0, 1, 2, 2, 3, 0}}
	p, err := BuildBrowserPlanV2WithInstanceCapacity(s, indexedTestSurface(), idx, map[ObjectID]int{1: 2})
	check(err)
	d := &vertexDeviceV2{indexedDevice: &indexedDevice{t: t}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	defer player.Close()
	submit := func(id uint64, epoch, draws uint32, writes int) uint64 {
		t.Helper()
		d.uploads = nil
		frame, err := p.Frame(id, epoch)
		check(err)
		got, err := player.Replay(frame)
		check(err)
		if got.Draws != draws || len(d.uploads) != writes {
			t.Fatalf("frame %d: draws=%d writes=%d, want %d and %d", id, got.Draws, len(d.uploads), draws, writes)
		}
		return got.UploadedBytes
	}

	want := slices.Concat(s.Objects[0].Mesh.Vertices, s.Objects[1].Mesh.Vertices, s.Objects[2].Mesh.Vertices)
	want[2].UV[0] = .625
	check(p.UpdateVertices(0, 2, want[2:3]))
	s.Objects[0].Mesh.Vertices[0].Pos[0] = 999
	full := submit(1, 1, 1, 5)
	vertexBuffer, indexBytes, instanceBuffer := d.uploads[0].buffer, d.uploads[1].data, d.uploads[2].buffer
	if !bytes.Equal(d.uploads[0].data, verticesToBytes(want)) {
		t.Fatal("setup lost a pre-frame update or read the caller's mesh")
	}

	// A full input slice with one change and an earlier disjoint edit
	// collapse to just the three rows between the two changed vertices.
	want[6].Pos[2] = 8
	panel := slices.Clone(want[3:7])
	check(p.UpdateVertices(1, 0, panel))
	panel[3].Pos[2] = 999
	want[4].Normal[0] = .875
	check(p.UpdateVertices(1, 1, want[4:5]))
	want[7].UV[1] = .375
	check(p.UpdateVertices(2, 0, want[7:8]))
	p.ClearColor[0] = float32(math.NaN())
	if _, err := p.Frame(2, 1); err == nil {
		t.Fatal("expected invalid frame")
	}
	p.ClearColor[0] = 0
	if got := submit(2, 1, 1, 2); got != 4*32 {
		t.Fatalf("partial uploads = %d bytes", got)
	}
	for i, span := range [][2]int{{4, 7}, {7, 8}} {
		u := d.uploads[i]
		if u.buffer != vertexBuffer || u.offset != uint32(span[0]*32) || !bytes.Equal(u.data, verticesToBytes(want[span[0]:span[1]])) {
			t.Fatalf("bad upload %d at %d: %x", i, u.offset, u.data)
		}
	}
	check(p.UpdateVertices(1, 0, want[3:7]))
	check(p.SetVisible(2, true))
	submit(3, 1, 2, 0)

	// Both changed buffers must be visible to the same draw.
	want[0].Pos[1] = -3
	check(p.UpdateVertices(0, 0, want[:1]))
	want[3].UV[0] = .125
	check(p.UpdateVertices(1, 0, want[3:4]))
	check(p.SetInstanceTransforms(1, slices.Concat(identityInstance[:16], identityInstance[:16])))
	if got := submit(4, 1, 3, 3); got != 2*32+128 || d.uploads[0].buffer != vertexBuffer ||
		d.uploads[1].buffer != vertexBuffer || d.uploads[1].offset != 3*32 ||
		d.uploads[2].buffer != instanceBuffer || d.uploads[2].offset != 64 {
		t.Fatal("vertex and instance uploads collided")
	}

	want[5].UV = [2]float32{.875, .625}
	check(p.UpdateVertices(1, 2, want[5:6]))
	if submit(5, 2, 3, 5) != full || !bytes.Equal(d.uploads[0].data, verticesToBytes(want)) || !bytes.Equal(d.uploads[1].data, indexBytes) {
		t.Fatal("epoch reset lost updated geometry or changed indices")
	}
	submit(6, 2, 3, 0)
}

func TestBrowserPlanV2ActiveVertexReplay(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := NewScene()
	s.Camera = ribbonCamera()
	caps := indexedTestSurface()
	var points [96]gfx3d.Vec3f
	for i := range points {
		points[i] = gfx3d.Vec3f{X: float32(i)/48 - 1, Z: -4}
	}
	dst := make([]Vertex, 6*(len(points)-1))
	n, err := s.Camera.WriteRibbon(dst, points[:], caps.SurfaceHeight, 3, 1)
	check(err)
	if n != len(dst) {
		t.Fatalf("full ribbon has %d vertices", n)
	}
	id, err := s.AddMesh("trail", -1, gfx3d.IdentityTransform(), Mesh{Vertices: dst}, Material{})
	check(err)
	check(s.SetInstanceTransforms(id, identityInstance[:16]))
	p, err := BuildBrowserPlanV2(s, caps, nil)
	check(err)
	d := &vertexDeviceV2{indexedDevice: &indexedDevice{t: t}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
	defer player.Close()
	var frameID uint64
	submit := func(epoch uint32, count int, uploaded uint64) {
		t.Helper()
		frameID++
		d.uploads, d.draws = nil, nil
		frame, err := p.Frame(frameID, epoch)
		check(err)
		got, err := player.Replay(frame)
		check(err)
		var want []string
		if count != 0 {
			want = []string{"draw " + strconv.Itoa(count)}
		}
		if !slices.Equal(d.draws, want) || got.UploadedBytes != uploaded {
			t.Fatalf("frame %d: draws %v, uploaded %d bytes, want %v and %d", frameID, d.draws, got.UploadedBytes, want, uploaded)
		}
	}
	full := uint64(len(dst)*32 + 64 + 2*uniformStrideV2)
	submit(1, len(dst), full)
	want := slices.Clone(dst)
	shorten := func() {
		t.Helper()
		n, err := p.Camera.WriteRibbon(dst, points[:2], caps.SurfaceHeight, 3, 1)
		check(err)
		if n != 6 {
			t.Fatalf("short ribbon has %d vertices", n)
		}
		check(p.UpdateVertices(id, 0, dst[:n]))
		check(p.SetActiveVertexCount(id, n))
	}
	shorten()
	copy(want[:6], dst[:6])
	// The first edge is unchanged. Only four vertices need new bytes.
	submit(1, 6, 4*32)
	if len(d.uploads) != 1 || d.uploads[0].offset != 2*32 || !bytes.Equal(d.uploads[0].data, verticesToBytes(want[2:6])) {
		t.Fatal("short ribbon sent the wrong span")
	}
	shorten()
	submit(1, 6, 0)

	check(p.SetActiveVertexCount(id, 0))
	check(p.SetVisible(id, true))
	submit(1, 0, 0)
	check(p.SetVisible(id, false))
	last := len(dst) - 1
	want[last].UV[0] = .875
	check(p.UpdateVertices(id, last, want[last:]))
	check(p.SetActiveVertexCount(id, len(dst)))
	submit(1, 0, 32)
	check(p.SetActiveVertexCount(id, 3))
	submit(1, 0, 0)
	check(p.SetVisible(id, true))
	submit(1, 3, 0)
	check(p.SetInstanceTransforms(id, nil))
	check(p.SetActiveVertexCount(id, 6))
	submit(1, 0, 0)
	check(p.SetInstanceTransforms(id, identityInstance[:16]))
	submit(1, 6, 0)

	// Reset restores the inactive tail too. Growing again is command-only.
	submit(2, 6, full)
	if !bytes.Equal(d.uploads[0].data, verticesToBytes(want)) {
		t.Fatal("reset lost retained vertices")
	}
	check(p.SetActiveVertexCount(id, len(dst)))
	submit(2, len(dst), 0)
}

func TestBrowserPlanV2VertexRecordLimit(t *testing.T) {
	// Each ordinary draw uses four records. A changed mesh adds a fifth.
	limit := int(gfx3d.DefaultDeviceLimits().MaxRecords)
	s := BuildDefaultDemoScene()
	triangle := Mesh{Vertices: make([]Vertex, 3)}
	s.Objects = make([]Object, (limit-5)/5+1)
	for i := range s.Objects {
		s.Objects[i] = Object{ID: ObjectID(i), Mesh: triangle, Visible: true}
	}
	p, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Frame(1, 1); err != nil {
		t.Fatal(err)
	}
	for i := range s.Objects {
		if err := p.UpdateVertices(ObjectID(i), 0, []Vertex{{Pos: [3]float32{1}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Frame(2, 1); err == nil {
		t.Fatal("accepted a delta above MaxRecords")
	}
	// The exact-limit retry must retain all uploads, including the hidden one.
	if err := p.SetVisible(0, false); err != nil {
		t.Fatal(err)
	}
	frame, err := p.Frame(2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(frame[28:]); int(got) != limit {
		t.Fatalf("retry has %d records, want %d", got, limit)
	}
}

func BenchmarkBrowserPlanV2UpdateVertices22(b *testing.B) {
	s := NewScene()
	vertices := make([]Vertex, 96)
	for range 22 {
		if _, err := s.AddMesh("cloth", -1, gfx3d.IdentityTransform(), Mesh{Vertices: vertices}, Material{}); err != nil {
			b.Fatal(err)
		}
	}
	p, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = p.Frame(1, 1); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(s.Objects) * len(vertices) * 32))
	id := uint64(1)
	for b.Loop() {
		id++
		for i := range vertices {
			vertices[i].Pos[2] = float32(id)
		}
		for i := range s.Objects {
			if err := p.UpdateVertices(ObjectID(i), 0, vertices); err != nil {
				b.Fatal(err)
			}
		}
		if _, err := p.Frame(id, 1); err != nil {
			b.Fatal(err)
		}
	}
}
