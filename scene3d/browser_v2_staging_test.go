package scene3d

import (
	"bytes"
	"errors"
	"math"
	"runtime"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

type stagedDevice struct {
	*indexedDevice
	surfaces, failSubmit int
	pixels               []byte
}

func (d *stagedDevice) Queue() gfx3d.ReplayQueue { return d }
func (d *stagedDevice) AcquireSurfaceView() (gfx3d.ReplayResource, error) {
	d.surfaces++
	return d.resource()
}
func (d *stagedDevice) CreateSampler(uint32, uint32, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.resource()
}
func (d *stagedDevice) CreateBindGroup(p gfx3d.ReplayResource, i uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if i == 1 && len(b) == 3 {
		return d.resource()
	}
	return d.indexedDevice.CreateBindGroup(p, i, b)
}
func (d *stagedDevice) WriteTextureLevelLayer(_ gfx3d.ReplayResource, _, _, _, _, _, _ uint32, data []byte) error {
	d.pixels = append(d.pixels, data[0])
	return nil
}
func (d *stagedDevice) Submit(e gfx3d.ReplayCommandEncoder) error {
	if d.submits+1 == d.failSubmit {
		return errors.New("queue submit failed")
	}
	return d.indexedDevice.Submit(e)
}

func TestBrowserPlanV2StagedTextures(t *testing.T) {
	base := mipImage(4, 4, 11)
	mips := []RGBA8Texture{mipImage(2, 2, 22), mipImage(1, 1, 33)}
	plain := base
	opts := BrowserPlanOptionsV2{
		BaseColorTextures:   map[ObjectID]*RGBA8Texture{0: &base, 1: &plain, 2: &base},
		TextureStagingBytes: 151, // one byte short with the shared white texel
	}
	build := func() (*BrowserPlanV2, error) {
		return BuildBrowserPlanV2WithMipmaps(BuildDefaultDemoScene(), indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{&base: mips})
	}
	if _, err := build(); err == nil {
		t.Fatal("accepted over-budget chain")
	}
	opts.TextureStagingBytes++
	p, err := build()
	if err != nil {
		t.Fatal(err)
	}
	clear(base.Pixels)
	clear(mips[0].Pixels)
	clear(mips)
	// Two packets with the real header, alignment and record sizes.
	limits := gfx3d.DefaultDeviceLimits()
	limits.MaxFrameBytes = 384
	if err := p.partitionTextures(limits); err != nil || !slices.Equal(p.staging.ends, []int{1, 3}) {
		t.Fatalf("packet boundaries %v, %v", p.staging.ends, err)
	}
	d := &stagedDevice{indexedDevice: &indexedDevice{t: t}, failSubmit: 2}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	defer player.Close()
	blocked := func(id uint64, epoch uint32) {
		t.Helper()
		if _, err := p.Frame(id, epoch); err == nil {
			t.Fatalf("drew unprepared epoch %d", epoch)
		}
	}
	blocked(1, 1)
	if _, err := p.PrepareTextures(math.MaxUint64-1, 1, player.Replay); err == nil || d.submits != 0 {
		t.Fatal("started without enough frame IDs")
	}
	if _, err := p.PrepareTextures(1, 1, nil); err == nil {
		t.Fatal("accepted nil callback")
	}
	wrong := func([]byte) (gfx3d.FrameReceipt, error) {
		return gfx3d.FrameReceipt{FrameID: 1, Epoch: 1, GraphDigest: p.Manifest.Digest}, nil
	}
	if next, err := p.PrepareTextures(1, 1, wrong); next != 1 || err == nil {
		t.Fatal("accepted a receipt for different commands")
	}
	blocked(1, 1)
	var failed []byte
	replay := func(packet []byte) (gfx3d.FrameReceipt, error) {
		f, err := gfx3d.DecodeAndValidateGPUFrameV2(packet, p.Manifest, limits)
		if err != nil || f.Passes != 0 || f.Flags != 0 {
			t.Fatalf("unexpected transfer packet: %v", err)
		}
		blocked(f.FrameID+1, f.Epoch)
		if failed != nil && !bytes.Equal(failed, packet) {
			t.Fatal("retry mutated the failed batch")
		}
		r, err := player.Replay(packet)
		if err != nil {
			failed = bytes.Clone(packet)
		} else if r.Passes != 0 || r.Draws != 0 || r.UploadedBytes != []uint64{84, 68}[r.FrameID-1] {
			t.Fatalf("bad transfer receipt %+v", r)
		}
		return r, err
	}
	next, err := p.PrepareTextures(1, 1, replay)
	if err == nil || next != 2 || d.live != 1 || d.surfaces != 0 {
		t.Fatalf("partial startup id %d live %d surfaces %d: %v", next, d.live, d.surfaces, err)
	}
	blocked(next, 1)
	if _, err := p.PrepareTextures(1, 1, replay); err == nil {
		t.Fatal("accepted stale ID")
	}
	d.failSubmit = 0
	next, err = p.PrepareTextures(next, 1, replay)
	if err != nil || next != 3 || d.live != 3 || d.surfaces != 0 || !bytes.Equal(d.pixels, []byte{11, 22, 33, 11, 255, 11, 255}) {
		t.Fatalf("resumed id %d live %d surfaces %d uploads %v: %v", next, d.live, d.surfaces, d.pixels, err)
	}
	if n := testing.AllocsPerRun(50, func() {
		if got, err := p.PrepareTextures(next, 1, player.Replay); got != next || err != nil {
			t.Fatal(got, err)
		}
	}); n != 0 {
		t.Fatalf("prepared epoch allocated %g times", n)
	}
	draw := func(id uint64, epoch uint32) gfx3d.FrameReceipt {
		t.Helper()
		before := len(d.pixels)
		b, err := p.Frame(id, epoch)
		if err != nil {
			t.Fatal(err)
		}
		r, err := player.Replay(b)
		if err != nil || r.Passes != 1 || r.Draws != 4 || len(d.pixels) != before {
			t.Fatalf("unexpected render %+v, %v", r, err)
		}
		return r
	}
	bg := p.ClearColor
	p.ClearColor[0] = float32(math.NaN())
	blocked(next, 1)
	p.ClearColor = bg
	draw(next, 1)
	live := d.live
	if r := draw(4, 1); r.UploadedBytes != 0 || d.surfaces != 2 {
		t.Fatalf("steady draws: %+v", r)
	}
	blocked(5, 2)
	d.failSubmit = d.submits + 1
	if next, err = p.PrepareTextures(5, 2, player.Replay); err == nil || next != 5 || d.live != live {
		t.Fatal("failed reset changed the previous epoch")
	}
	d.failSubmit = 0
	draw(5, 1)
	d.failSubmit = d.submits + 2
	if next, err = p.PrepareTextures(6, 2, player.Replay); err == nil || next != 7 || d.live != 1 {
		t.Fatal("failed second packet leaked resources")
	}
	blocked(next, 1)
	blocked(next, 2)
	d.failSubmit = 0
	player.HandleDeviceLost()
	if err = player.Reset(3); err != nil {
		t.Fatal(err)
	}
	if next, err = p.PrepareTextures(next, 3, player.Replay); err != nil || next != 9 || d.live != 3 {
		t.Fatalf("restarted id %d live %d: %v", next, d.live, err)
	}
	draw(next, 3)
	player.Close()
	if d.live != 0 {
		t.Fatalf("%d leaked resources", d.live)
	}
}

func largeTextureSet() *BrowserPlanV2 {
	// The inputs share backing storage only to keep the fixture small.
	pixels := make([]byte, 2048*4096*4)
	image := func(w, h uint32) RGBA8Texture { return RGBA8Texture{w, h, pixels[:4*w*h]} }
	p := &BrowserPlanV2{textures: []RGBA8Texture{image(2048, 4096)}, mipmaps: map[int][]RGBA8Texture{}, staging: &textureStagingV2{budget: 160 << 20}}
	for w, h := uint32(1024), uint32(2048); h != 0; w, h = max(1, w/2), h/2 {
		p.mipmaps[0] = append(p.mipmaps[0], image(w, h))
	}
	for range 22 {
		p.textures = append(p.textures, image(1024, 1024))
	}
	return p
}

func TestBrowserPlanV2StagingBounds(t *testing.T) {
	p := largeTextureSet()
	limits := gfx3d.DefaultDeviceLimits()
	if err := p.partitionTextures(limits); err != nil || !slices.Equal(p.staging.ends, []int{6, 21, 23}) {
		t.Fatalf("large set boundaries %v: %v", p.staging.ends, err)
	}
	limits.MaxFrameBytes = 32 << 20
	if err := p.partitionTextures(limits); err == nil {
		t.Fatal("split an oversized mip chain")
	}
	limits = gfx3d.DefaultDeviceLimits()
	limits.MaxRecords = 14 // base, 12 extra levels, create, submit
	if err := p.partitionTextures(limits); err == nil {
		t.Fatal("ignored record count")
	}
	for _, opts := range []BrowserPlanOptionsV2{
		{TextureStagingBytes: 1},
		{BaseColorTextures: map[ObjectID]*RGBA8Texture{0: {1, 1, make([]byte, 4)}}},
	} {
		plan, err := BuildBrowserPlanV2WithOptions(BuildDefaultDemoScene(), indexedTestSurface(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := plan.PrepareTextures(7, 1, nil); id != 7 || err != nil {
			t.Fatalf("unexpected transfer %d %v", id, err)
		}
		if _, err := plan.Frame(7, 1); err != nil {
			t.Fatal(err)
		}
	}
}

// Keep the full snapshot and transfer cost out of ordinary race tests.
func BenchmarkBrowserPlanV2StagedTextures(b *testing.B) {
	src := largeTextureSet()
	s := BuildDefaultDemoScene()
	opts := BrowserPlanOptionsV2{BaseColorTextures: make(map[ObjectID]*RGBA8Texture), TextureStagingBytes: src.staging.budget}
	var total uint64
	for i := range src.textures {
		if i >= len(s.Objects) {
			tr := gfx3d.Transform{Rotation: gfx3d.Quat{W: 1}, Scale: gfx3d.Vec3f{X: 1, Y: 1, Z: 1}}
			if _, err := s.AddMesh("panel", -1, tr, s.Objects[0].Mesh, s.Objects[0].Material); err != nil {
				b.Fatal(err)
			}
		}
		opts.BaseColorTextures[ObjectID(i)] = &src.textures[i]
		total += uint64(len(src.textures[i].Pixels))
	}
	for _, level := range src.mipmaps[0] {
		total += uint64(len(level.Pixels))
	}
	mips := map[*RGBA8Texture][]RGBA8Texture{&src.textures[0]: src.mipmaps[0]}
	b.SetBytes(int64(total))
	b.ReportAllocs()
	var start, steady runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	b.ResetTimer()
	for i := range b.N {
		p, err := BuildBrowserPlanV2WithMipmaps(s, indexedTestSurface(), opts, mips)
		if err != nil {
			b.Fatal(err)
		}
		d := &stagedDevice{indexedDevice: new(indexedDevice)}
		player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
		var uploaded uint64
		id, err := p.PrepareTextures(1, 1, func(buf []byte) (gfx3d.FrameReceipt, error) {
			r, err := player.Replay(buf)
			uploaded += r.UploadedBytes
			return r, err
		})
		if err != nil || id != 4 || uploaded != total || d.surfaces != 0 {
			b.Fatalf("staged %d/%d bytes before ID %d: %v", uploaded, total, id, err)
		}
		frame, err := p.Frame(id, 1)
		if err != nil {
			b.Fatal(err)
		}
		r, err := player.Replay(frame)
		if i == b.N-1 {
			b.StopTimer()
			// Measure live Go data after one unchanged frame. Keep the plan,
			// player and original inputs reachable across the collection.
			frame, err := p.Frame(id+1, 1)
			if err != nil {
				b.Fatal(err)
			}
			delta, err := player.Replay(frame)
			if err != nil || delta.Draws != 23 || delta.UploadedBytes != 0 {
				b.Fatalf("steady frame %+v: %v", delta, err)
			}
			runtime.GC()
			runtime.ReadMemStats(&steady)
			b.ReportMetric(float64(steady.HeapAlloc)-float64(start.HeapAlloc), "B-live")
			runtime.KeepAlive(p)
			runtime.KeepAlive(s)
			runtime.KeepAlive(src)
		}
		player.Close()
		if err != nil || r.Draws != 23 || d.surfaces != d.submits-3 || d.live != 0 {
			b.Fatalf("incomplete render %+v, %v", r, err)
		}
	}
}
