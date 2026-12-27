package scene3d

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func mipImage(w, h uint32, value byte) RGBA8Texture {
	return RGBA8Texture{w, h, bytes.Repeat([]byte{value, 7, 11, 149}, int(w*h))}
}

func TestBrowserPlanV2MipmapInputs(t *testing.T) {
	scene := BuildDefaultDemoScene()
	tex := mipImage(7, 3, 1)
	first, last := mipImage(3, 1, 2), mipImage(1, 1, 3)
	opts := BrowserPlanOptionsV2{BaseColorTextures: map[ObjectID]*RGBA8Texture{1: &tex}}
	for _, tc := range []struct {
		name   string
		key    *RGBA8Texture
		levels []RGBA8Texture
		want   string
	}{
		{"nil base", nil, nil, "unknown"},
		{"unused base", &first, []RGBA8Texture{last}, "unknown"},
		{"rounded up", &tex, []RGBA8Texture{mipImage(4, 2, 2)}, "level 1"},
		{"zero height", &tex, []RGBA8Texture{{3, 0, nil}}, "level 1"},
		{"truncated", &tex, []RGBA8Texture{first, {1, 1, make([]byte, 3)}}, "level 2"},
		{"padding", &tex, []RGBA8Texture{{3, 1, make([]byte, 16)}}, "level 1"},
		{"first error", &tex, []RGBA8Texture{last, first, last}, "level 1"},
		{"past 1x1", &tex, []RGBA8Texture{first, last, last}, "level 3"},
		{"partial", &tex, []RGBA8Texture{first}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := BuildBrowserPlanV2WithMipmaps(scene, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{tc.key: tc.levels})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || plan != nil {
				t.Fatalf("got %v, want %q and no plan", err, tc.want)
			}
		})
	}
}

func TestBrowserPlanV2MipmapBudget(t *testing.T) {
	// The two base images fit together. Adding the first image's levels
	// crosses 64 MiB. Reuse caller storage to keep the fixture small.
	base := RGBA8Texture{2048, 4096, make([]byte, 2048*4096*4)}
	extra := RGBA8Texture{2048, 3072, base.Pixels[:2048*3072*4]}
	var levels []RGBA8Texture
	for w, h := uint32(1024), uint32(2048); h > 0; w, h = max(1, w/2), h/2 {
		levels = append(levels, RGBA8Texture{w, h, base.Pixels[:4*w*h]})
	}
	images := map[ObjectID]*RGBA8Texture{0: &base, 1: &extra, 2: &base}
	build := func() (*BrowserPlanV2, error) {
		return BuildBrowserPlanV2WithMipmaps(BuildDefaultDemoScene(), indexedTestSurface(),
			BrowserPlanOptionsV2{BaseColorTextures: images}, map[*RGBA8Texture][]RGBA8Texture{&base: levels})
	}
	if _, err := build(); err == nil || !strings.Contains(err.Error(), "frame size") {
		t.Fatalf("mip bytes omitted from budget: %v", err)
	}
	delete(images, 1)
	plan, err := build()
	if err != nil {
		t.Fatal(err)
	}
	// A shared 2048x4096 texture fits once, including its 1x2 and 1x1 tail.
	frame, err := plan.Frame(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, plan.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil {
		t.Fatal(err)
	}
	var level uint32
	for _, r := range decoded.Records {
		if r.Opcode != gfx3d.GpuOpWriteTexture || r.Words[0] != textureHandleV2(0) {
			continue
		}
		w, h := max(1, base.Width>>level), max(1, base.Height>>level)
		if r.Words[1] != level || r.Words[3] != w || r.Words[4] != h || len(r.Data) != int(w*h*4) {
			t.Fatalf("level %d: expected %dx%d, got %v", level, w, h, r.Words)
		}
		level++
	}
	if level != 13 {
		t.Fatalf("got %d uploads, want 13 for the shared chain", level)
	}
}

// Record the texture commands the real WGPUPlayer sends to the device.
type mipDevice struct {
	*indexedDevice
	image, view, sampler gfx3d.ReplayResource
	textures             [][7]uint32
	views                [][6]uint32
	filters              [][8]uint32
	uploads              []mipUpload
}

type mipUpload struct {
	image                                    int
	level, layer, width, height, pitch, rows uint32
	data                                     string
}

func (d *mipDevice) Queue() gfx3d.ReplayQueue { return d }
func (d *mipDevice) CreateTexture(w, h, layers, format, usage, mips, samples uint32) (gfx3d.ReplayResource, error) {
	if format == gfx3d.GpuFormatDepth24Plus {
		return d.resource()
	}
	d.textures = append(d.textures, [7]uint32{w, h, layers, format, usage, mips, samples})
	d.image, _ = d.resource()
	return d.image, nil
}
func (d *mipDevice) CreateTextureView(image gfx3d.ReplayResource, dim, format, mip, mips, layer, layers uint32) (gfx3d.ReplayResource, error) {
	if format == gfx3d.GpuFormatDepth24Plus {
		return d.resource()
	}
	if image != d.image {
		d.t.Fatal("view references a different texture")
	}
	d.views = append(d.views, [6]uint32{dim, format, mip, mips, layer, layers})
	d.view, _ = d.resource()
	return d.view, nil
}
func (d *mipDevice) CreateSampler(mag, min, mip, u, v, w, compare, anisotropy uint32) (gfx3d.ReplayResource, error) {
	d.filters = append(d.filters, [8]uint32{mag, min, mip, u, v, w, compare, anisotropy})
	d.sampler, _ = d.resource()
	return d.sampler, nil
}
func (d *mipDevice) WriteTextureLevelLayer(image gfx3d.ReplayResource, mip, layer, w, h, pitch, rows uint32, data []byte) error {
	if image != d.image {
		d.t.Fatal("upload references a different texture")
	}
	d.uploads = append(d.uploads, mipUpload{len(d.textures) - 1, mip, layer, w, h, pitch, rows, string(data)})
	return nil
}
func (d *mipDevice) CreateBindGroup(p gfx3d.ReplayResource, i uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if i == 0 {
		return d.indexedDevice.CreateBindGroup(p, i, b)
	}
	if len(b) != 3 || b[1].Resource != d.view || b[2].Resource != d.sampler {
		d.t.Fatal("unexpected base color bindings")
	}
	return d.resource()
}

func TestBrowserPlanV2MipmapReplay(t *testing.T) {
	// Two objects share an odd-sized mip chain. Object 1 uses white, and
	// object 3 shares the base pixels but has its own single-level image.
	base := mipImage(7, 3, 11)
	plain := base
	levels := []RGBA8Texture{mipImage(3, 1, 22), mipImage(1, 1, 33)}
	opts := BrowserPlanOptionsV2{BaseColorTextures: map[ObjectID]*RGBA8Texture{3: &plain, 2: &base, 0: &base}}
	chains := map[*RGBA8Texture][]RGBA8Texture{&base: levels}
	p, err := BuildBrowserPlanV2WithMipmaps(BuildDefaultDemoScene(), indexedTestSurface(), opts, chains)
	if err != nil {
		t.Fatal(err)
	}
	const format = gfx3d.GpuFormatRGBA8SRGB
	const usage = gfx3d.GpuTextureBinding | gfx3d.GpuTextureCopyDst
	const linear = gfx3d.GpuFilterLinear
	const clamp = gfx3d.GpuAddressClamp
	wantTextures := [][7]uint32{{7, 3, 1, format, usage, 3, 1}, {1, 1, 1, format, usage, 1, 1}, {7, 3, 1, format, usage, 1, 1}}
	wantViews := [][6]uint32{{gfx3d.GpuView2D, format, 0, 3, 0, 1}, {gfx3d.GpuView2D, format, 0, 1, 0, 1}, {gfx3d.GpuView2D, format, 0, 1, 0, 1}}
	wantFilter := [][8]uint32{{linear, linear, linear, clamp, clamp, clamp, gfx3d.CompareDisabled, 1}}
	wantUploads := []mipUpload{
		{0, 0, 0, 7, 3, 28, 3, string(base.Pixels)},
		{0, 1, 0, 3, 1, 12, 1, string(levels[0].Pixels)},
		{0, 2, 0, 1, 1, 4, 1, string(levels[1].Pixels)},
		{1, 0, 0, 1, 1, 4, 1, "\xff\xff\xff\xff"},
		{2, 0, 0, 7, 3, 28, 3, string(plain.Pixels)},
	}
	clear(opts.BaseColorTextures)
	clear(chains)
	clear(base.Pixels)
	base.Width = 0
	clear(levels[0].Pixels)
	clear(levels)

	d := &mipDevice{indexedDevice: &indexedDevice{t: t}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	for i, epoch := range []uint32{1, 1, 1, 2} {
		if i == 2 {
			if err := p.SetMaterial(0, MatteMaterial("paint", 1, 0, 0, .5)); err != nil {
				t.Fatal(err)
			}
		}
		frame, err := p.Frame(uint64(i+1), epoch)
		if err != nil {
			t.Fatal(err)
		}
		got, err := player.Replay(frame)
		if err != nil || got.Draws != 4 {
			t.Fatalf("frame %d: draws %d, %v", i, got.Draws, err)
		}
		if i == 1 || i == 2 {
			if len(d.textures)+len(d.filters)+len(d.views)+len(d.uploads) != 0 {
				t.Fatal("delta uploaded or recreated texture resources")
			}
			if (got.UploadedBytes == 0) != (i == 1) {
				t.Fatalf("delta %d uploaded %d bytes", i, got.UploadedBytes)
			}
		} else if !slices.Equal(d.textures, wantTextures) || !slices.Equal(d.views, wantViews) || !slices.Equal(d.filters, wantFilter) || !slices.Equal(d.uploads, wantUploads) {
			t.Fatalf("epoch %d: textures %v views %v filters %v uploads %+v", epoch, d.textures, d.views, d.filters, d.uploads)
		}
		d.textures, d.views, d.filters, d.uploads = nil, nil, nil, nil
	}
	player.Close()
	if d.live != 0 {
		t.Fatalf("%d resources leaked", d.live)
	}
}

func TestBrowserPlanV2MipmapCommandLimit(t *testing.T) {
	// Four draw commands, four image commands and one additional upload per
	// object. Ignoring those extra levels would put this under the limit.
	n := int(gfx3d.DefaultDeviceLimits().MaxRecords / 9)
	plan := BrowserPlanV2{ranges: make([]meshRangeV2, n)}
	images := make(map[ObjectID]*RGBA8Texture, n)
	chains := make(map[*RGBA8Texture][]RGBA8Texture, n)
	level := []RGBA8Texture{mipImage(1, 1, 99)}
	for i := range n {
		image := mipImage(2, 1, 1)
		images[ObjectID(i)] = &image
		chains[&image] = level
	}
	if err := plan.snapshotTextures(images, nil, chains); err == nil || !strings.Contains(err.Error(), "record limits") {
		t.Fatalf("mip uploads omitted from record budget: %v", err)
	}
}

func TestBrowserPlanV2MipmapSingleLevel(t *testing.T) {
	base := mipImage(2, 1, 1)
	opts := BrowserPlanOptionsV2{BaseColorTextures: map[ObjectID]*RGBA8Texture{1: &base}}
	s := BuildDefaultDemoScene()
	old, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), opts)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildBrowserPlanV2WithMipmaps(s, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{&base: nil})
	if err != nil {
		t.Fatal(err)
	}
	for i, epoch := range []uint32{1, 1, 2} {
		want, err := old.Frame(uint64(i+1), epoch)
		if err != nil {
			t.Fatal(err)
		}
		got, err := plan.Frame(uint64(i+1), epoch)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("empty chain changed frame %d: %v", i+1, err)
		}
		if i == 0 {
			frame, err := gfx3d.DecodeAndValidateGPUFrameV2(got, plan.Manifest, gfx3d.DefaultDeviceLimits())
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range frame.Records {
				if r.Opcode == gfx3d.GpuResSampler && r.Words[3] != gfx3d.GpuFilterNearest {
					t.Fatal("single-level sampler changed")
				}
			}
		}
	}
}
