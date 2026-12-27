package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func indexedTestSurface() gfx3d.ReplayCapabilities {
	return gfx3d.ReplayCapabilities{SurfaceWidth: 800, SurfaceHeight: 600, SurfaceFormat: gfx3d.GpuFormatBGRA8}
}

func TestBrowserPlanV2RejectsInvalidMeshes(t *testing.T) {
	s := BuildDefaultDemoScene()
	for _, bad := range []map[ObjectID][]int{
		{-1: {0, 1, 2}}, {4: {0, 1, 2}}, {0: {-1, 1, 2}}, {0: {0, 1, 6}}, {0: {0, 1}}, {0: {}},
	} {
		if _, err := BuildBrowserPlanV2(s, indexedTestSurface(), bad); err == nil {
			t.Errorf("accepted indices %v", bad)
		}
	}
	s.Objects[0].Mesh.Vertices = s.Objects[0].Mesh.Vertices[:4]
	if _, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil); err == nil {
		t.Fatal("incomplete ordinary triangle accepted")
	}
}

func TestBrowserPlanV2Replay(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:3]
	s.Objects[0].Mesh.Vertices = s.Objects[0].Mesh.Vertices[:4]
	s.Objects[0].Mesh.Vertices[0].UV = [2]float32{.25, .75}
	s.Objects[2].Mesh.Vertices = make([]Vertex, 65537)
	idx := map[ObjectID][]int{0: {2, 1, 0}, 2: {0, 65535, 65536}}
	caps := indexedTestSurface()
	p, err := BuildBrowserPlanV2(s, caps, idx)
	if err != nil {
		t.Fatal(err)
	}
	// Replacing an object and mutating caller-owned slices cannot affect the snapshot.
	idx[0][0] = 65536
	s.Objects[0].Mesh.Vertices[0].UV = [2]float32{}
	s.Objects[1] = Object{}
	next := func(id uint64, epoch uint32) []byte {
		t.Helper()
		b, err := p.Frame(id, epoch)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := next(1, 1)
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(first, p.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil {
		t.Fatal(err)
	}
	var uploads [][]byte
	for _, rec := range decoded.Records {
		if rec.Opcode == gfx3d.GpuOpWriteBuffer {
			uploads = append(uploads, rec.Data)
		}
	}
	if len(uploads) != 4 || len(uploads[0]) != (4+36+65537)*32 {
		t.Fatal("mesh vertices expanded or uploads fragmented")
	}
	if binary.LittleEndian.Uint32(uploads[0][24:]) != math.Float32bits(.25) || binary.LittleEndian.Uint32(uploads[0][28:]) != math.Float32bits(.75) {
		t.Fatal("UV seam lost")
	}
	if !bytes.Equal(uploads[1], []byte{2, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 255, 0, 0, 0, 0, 1, 0}) {
		t.Fatalf("winding or padding: %x", uploads[1])
	}

	for _, wrong := range []gfx3d.ReplayCapabilities{
		{SurfaceWidth: 800, SurfaceHeight: 600, SurfaceFormat: gfx3d.GpuFormatRGBA8},
		{SurfaceWidth: 801, SurfaceHeight: 600, SurfaceFormat: caps.SurfaceFormat},
	} {
		dev := &indexedDevice{t: t}
		player := gfx3d.NewWGPUPlayer(dev, dev, p.Manifest, gfx3d.DefaultDeviceLimits(), wrong)
		if _, err = player.Replay(first); err == nil || dev.live != 0 || dev.writes != 0 {
			t.Fatal("host surface mismatch reached the GPU")
		}
		player.Close()
	}
	dev := &indexedDevice{t: t}
	player := gfx3d.NewWGPUPlayer(dev, dev, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
	replay := func(frame []byte, draws uint32, writes int) gfx3d.FrameReceipt {
		t.Helper()
		dev.writes = 0
		got, err := player.Replay(frame)
		if err != nil {
			t.Fatal(err)
		}
		if got.Draws != draws || dev.writes != writes {
			t.Fatalf("draws=%d, writes=%d", got.Draws, dev.writes)
		}
		return got
	}
	full := replay(first, 3, 4)
	if !slices.Equal(dev.draws, []string{"indexed 3", "draw 36", "indexed 3"}) ||
		!slices.Equal(dev.ranges, [][3]uint32{{32, 0, 128}, {gfx3d.GpuIndexUint16, 0, 6}, {32, 128, 1152}, {32, 1280, 65537 * 32}, {gfx3d.GpuIndexUint32, 8, 12}}) ||
		!slices.Equal(dev.bindings, [][2]uint32{{0, 0}, {1, 0}, {0, 256}, {1, 256}, {0, 512}, {1, 512}}) {
		t.Fatalf("incorrect draw ranges: %v %v %v", dev.draws, dev.ranges, dev.bindings)
	}
	if _, err = p.Frame(1, 1); err == nil {
		t.Fatal("duplicate frame accepted")
	}
	if _, err = p.Frame(2, 0); err == nil {
		t.Fatal("stale epoch accepted")
	}
	if err = p.SetVisible(1, false); err != nil {
		t.Fatal(err)
	}
	if got := replay(next(2, 1), 2, 0); got.UploadedBytes != 0 {
		t.Fatal("visibility re-uploaded geometry")
	}
	p.Camera.Eye.X++
	if got := replay(next(3, 1), 2, 1); got.UploadedBytes != 3*256 {
		t.Fatal("camera update uploaded static bytes")
	}
	if err = p.SetTransform(0, gfx3d.IdentityTransform()); err != nil {
		t.Fatal(err)
	}
	replay(next(4, 1), 2, 1)
	if err = p.SetMaterial(0, MatteMaterial("paint", 1, 0, 0, .5)); err != nil {
		t.Fatal(err)
	}
	replay(next(5, 1), 2, 2)
	if reset := replay(next(6, 2), 2, 4); reset.UploadedBytes != full.UploadedBytes {
		t.Fatal("epoch reset did not restore resources")
	}
	player.Close()
	if dev.live != 0 || dev.submits != 6 {
		t.Fatalf("live=%d submissions=%d", dev.live, dev.submits)
	}
}

// The real WGPUPlayer drives this recording device. Unexpected operations fail
// through the unimplemented embedded methods.
type indexedDevice struct {
	gfx3d.ReplayDevice
	gfx3d.ReplayQueue
	gfx3d.ReplayCommandEncoder
	gfx3d.ReplayRenderPass
	t                     *testing.T
	writes, submits, live int
	draws                 []string
	ranges                [][3]uint32
	bindings              [][2]uint32
}

type indexedResource struct{ dev *indexedDevice }

func (r *indexedResource) Destroy() { r.dev.live--; r.dev = nil }
func (d *indexedDevice) resource() (gfx3d.ReplayResource, error) {
	d.live++
	return &indexedResource{d}, nil
}
func (d *indexedDevice) AcquireSurfaceView() (gfx3d.ReplayResource, error) { return d.resource() }
func (d *indexedDevice) CreateBuffer(uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.resource()
}
func (d *indexedDevice) CreateTexture(uint32, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.resource()
}
func (d *indexedDevice) CreateTextureView(gfx3d.ReplayResource, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.resource()
}
func (d *indexedDevice) CreateShaderModule([]byte) (gfx3d.ReplayResource, error) { return d.resource() }
func (d *indexedDevice) CreatePipeline(_ gfx3d.ReplayResource, p gfx3d.PipelineDescriptor) (gfx3d.ReplayResource, error) {
	if p.SampleCount != 1 || !slices.Equal(p.VertexStrides, []uint32{32}) || p.VertexEntry != "vs_main" || p.FragmentEntry != "fs_main" {
		d.t.Fatalf("wrong pipeline %+v", p)
	}
	return d.resource()
}
func (d *indexedDevice) CreateBindGroup(_ gfx3d.ReplayResource, i uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if len(b) != 1 || !b[0].Dynamic || b[0].Size != 128>>i {
		d.t.Fatalf("binding %d %+v", i, b)
	}
	return d.resource()
}
func (d *indexedDevice) Queue() gfx3d.ReplayQueue { return d }
func (d *indexedDevice) WriteBuffer(_ gfx3d.ReplayResource, off uint32, data []byte) error {
	if off != 0 || len(data)%4 != 0 {
		d.t.Fatal("misaligned upload")
	}
	d.writes++
	return nil
}
func (d *indexedDevice) Submit(gfx3d.ReplayCommandEncoder) error                   { d.submits++; return nil }
func (d *indexedDevice) CreateCommandEncoder() (gfx3d.ReplayCommandEncoder, error) { return d, nil }
func (d *indexedDevice) BeginRenderPass(colors []gfx3d.ReplayColor, depth *gfx3d.ReplayDepth, samples uint32) (gfx3d.ReplayRenderPass, error) {
	if samples != 1 || len(colors) != 1 || colors[0].Resolve != nil || depth == nil || depth.DepthClear != 1 {
		d.t.Fatal("expected a direct surface with 1x depth")
	}
	return d, nil
}
func (d *indexedDevice) SetPipeline(gfx3d.ReplayResource) error { return nil }
func (d *indexedDevice) SetBindGroupDynamic(slot uint32, _ gfx3d.ReplayResource, offsets []uint32) error {
	d.bindings = append(d.bindings, [2]uint32{slot, offsets[0]})
	return nil
}
func (d *indexedDevice) SetVertexBufferRange(slot uint32, _ gfx3d.ReplayResource, off, size uint32) error {
	if slot != 0 {
		d.t.Fatal("unexpected vertex slot")
	}
	d.ranges = append(d.ranges, [3]uint32{32, off, size})
	return nil
}
func (d *indexedDevice) SetIndexBufferRange(_ gfx3d.ReplayResource, format, off, size uint32) error {
	d.ranges = append(d.ranges, [3]uint32{format, off, size})
	return nil
}
func (d *indexedDevice) Draw(n, instances, first, base uint32) error {
	if instances != 1 || first != 0 || base != 0 {
		d.t.Fatal("unexpected draw arguments")
	}
	d.draws = append(d.draws, fmt.Sprint("draw ", n))
	return nil
}
func (d *indexedDevice) DrawIndexed(n, instances, first uint32, base int32, start uint32) error {
	if base != 0 || instances != 1 || first != 0 || start != 0 {
		d.t.Fatal("unexpected index base")
	}
	d.draws = append(d.draws, fmt.Sprint("indexed ", n))
	return nil
}
func (d *indexedDevice) End() error { return nil }

func TestBrowserPlanV2SurfaceGeneration(t *testing.T) {
	// A retired surface slot must never wrap to generation zero.
	got, err := nextSurfaceV2(0xffff000b)
	if err != nil || got != 0x0001000c {
		t.Fatalf("generation rollover: %#x, %v", got, err)
	}
	if _, err := nextSurfaceV2(math.MaxUint32); err == nil {
		t.Fatal("surface handle wrap accepted")
	}
}

func TestBrowserPlanV2Bounds(t *testing.T) {
	caps := indexedTestSurface()
	s := BuildDefaultDemoScene()
	for _, bad := range []gfx3d.ReplayCapabilities{
		{}, {SurfaceWidth: 1, SurfaceHeight: 1, SurfaceFormat: gfx3d.GpuFormatDepth24Plus},
		{SurfaceWidth: 1, SurfaceHeight: 1, SurfaceFormat: gfx3d.GpuFormatR32Uint},
		{SurfaceWidth: 1, SurfaceHeight: 1, SurfaceFormat: math.MaxUint32},
		{SurfaceWidth: 1, SurfaceHeight: 1, SurfaceFormat: gfx3d.GpuFormatRGBA16Float},
		{SurfaceWidth: math.MaxUint32, SurfaceHeight: math.MaxUint32, SurfaceFormat: caps.SurfaceFormat},
	} {
		if _, err := BuildBrowserPlanV2(s, bad, nil); err == nil {
			t.Fatal("invalid surface accepted")
		}
	}
	s.Objects[0].Mesh.Vertices[0].Pos[1] = float32(math.NaN())
	if _, err := BuildBrowserPlanV2(s, caps, nil); err == nil {
		t.Fatal("non-finite position accepted")
	}
}

func TestBrowserPlanV2SRGBSurface(t *testing.T) {
	s := BuildDefaultDemoScene()
	for _, formats := range [][2]uint32{
		{gfx3d.GpuFormatBGRA8SRGB, gfx3d.GpuFormatBGRA8},
		{gfx3d.GpuFormatRGBA8SRGB, gfx3d.GpuFormatRGBA8},
	} {
		caps := indexedTestSurface()
		caps.SurfaceFormat = formats[0]
		p, err := BuildBrowserPlanV2(s, caps, nil)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := p.Frame(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		// The sealed target must match the render view, even when the
		// underlying canvas has the same channel order and bit depth.
		for _, format := range formats {
			caps.SurfaceFormat = format
			dev := &indexedDevice{t: t}
			player := gfx3d.NewWGPUPlayer(dev, dev, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
			_, err := player.Replay(frame)
			player.Close()
			if format == formats[0] {
				if err != nil || dev.submits != 1 {
					t.Fatalf("sRGB surface %d: %v, submissions %d", format, err, dev.submits)
				}
			} else if err == nil || dev.writes != 0 || dev.submits != 0 {
				t.Fatal("linear surface accepted an sRGB pipeline")
			}
		}
	}
}

func TestBrowserPlanV2BatchesParentAndChildTransforms(t *testing.T) {
	s := BuildDefaultDemoScene()
	caps := indexedTestSurface()
	p, err := BuildBrowserPlanV2(s, caps, nil)
	if err != nil {
		t.Fatal(err)
	}
	dev := &indexedDevice{t: t}
	player := gfx3d.NewWGPUPlayer(dev, dev, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
	defer player.Close()
	submit := func(id uint64) uint64 {
		t.Helper()
		frame, err := p.Frame(id, 1)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := player.Replay(frame)
		if err != nil {
			t.Fatal(err)
		}
		return receipt.UploadedBytes
	}
	submit(1)
	const parent, child ObjectID = 1, 3 // hero and its gem in the demo scene
	nodes := p.state.Graph.Nodes
	original := nodes[p.state.Objects[child].NodeID].World
	move := func(id ObjectID, x float32) {
		t.Helper()
		tr := gfx3d.IdentityTransform()
		tr.Translation.X = x
		if err := p.SetTransform(id, tr); err != nil {
			t.Fatal(err)
		}
	}
	move(parent, 12)
	move(child, 4)
	move(parent, 17)
	for _, bad := range []ObjectID{-1, 4} {
		if err := p.SetTransform(bad, gfx3d.IdentityTransform()); err == nil {
			t.Errorf("accepted id %d", bad)
		}
	}
	if _, err := p.Frame(1, 1); err == nil {
		t.Fatal("duplicate frame accepted")
	}
	if nodes[p.state.Objects[child].NodeID].World != original {
		t.Fatal("setter or rejected frame propagated transforms early")
	}
	if got := submit(2); got != 4*uniformStrideV2 {
		t.Fatalf("updated uniforms: %d bytes", got)
	}
	if x := nodes[p.state.Objects[parent].NodeID].World[12]; x != 17 {
		t.Errorf("parent x=%g, want 17", x)
	}
	if x := nodes[p.state.Objects[child].NodeID].World[12]; x != 21 {
		t.Errorf("child x=%g, want 21", x)
	}
	if s.Graph.Nodes[s.Objects[child].NodeID].World != original {
		t.Fatal("snapshot mutated source scene")
	}
	move(parent, 17)
	move(child, 4)
	if got := submit(3); got != 0 {
		t.Errorf("unchanged transforms uploaded %d bytes", got)
	}
}
