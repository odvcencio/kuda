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

func TestBrowserPlanV2Overlay(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects[1].Material.PBR.BaseColor.W = .25
	s.Objects[2].Material.PBR.BaseColor.W = .5
	if err := s.SetInstances(0, append(instanceRow(1, .5), instanceRow(2, .25)...)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInstanceTransforms(3, instanceRow(3, 1)[:16]); err != nil {
		t.Fatal(err)
	}
	for _, textured := range []bool{false, true} {
		opts := BrowserPlanOptionsV2{Indices: map[ObjectID][]int{0: {0, 1, 2}}}
		if textured {
			tex := &RGBA8Texture{Width: 1, Height: 1, Pixels: []byte{128, 0, 0, 128}}
			opts.BaseColorTextures = map[ObjectID]*RGBA8Texture{0: tex, 1: tex}
		}
		build := func() *BrowserPlanV2 {
			t.Helper()
			p, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), opts)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		plain := build()
		plainFrame, err := plain.Frame(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		opts.Overlay = BrowserDepthOverlayV2{Objects: []ObjectID{2, 0}, Bias: gfx3d.WebGPUDepthBias{Constant: -1}}
		p := build()
		opts.Overlay.Objects[1] = 1 // no retained selection
		for epoch := uint32(1); epoch <= 2; epoch++ {
			frame, err := p.Frame(uint64(epoch), epoch)
			if err != nil {
				t.Fatal(err)
			}
			f, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DeviceLimits{})
			if err != nil {
				t.Fatal(err)
			}
			var ids, pipelines []uint32
			var current uint32
			for _, r := range f.Records {
				switch r.Opcode {
				case gfx3d.GpuOpSetPipeline:
					current = r.Words[0]
				case gfx3d.GpuOpSetBindGroup:
					if r.Words[0] == 1 {
						ids = append(ids, binary.LittleEndian.Uint32(r.Data)/uniformStrideV2)
						pipelines = append(pipelines, current)
					}
				}
			}
			if !slices.Equal(ids, []uint32{1, 3, 0, 2}) || !slices.Equal(pipelines, []uint32{pipelineV2, pipelineV2, p.overlay.pipeline, p.overlay.pipeline}) {
				t.Fatalf("draw order %v pipelines %v", ids, pipelines)
			}
			if p.Manifest.Digest == plain.Manifest.Digest || !bytes.Equal(p.shader, plain.shader) || !bytes.Equal(p.uniforms, plain.uniforms) ||
				!bytes.Equal(p.instances, plain.instances) || !bytes.Equal(p.materials, plain.materials) {
				t.Fatal("depth policy must only affect pipeline state and draw order")
			}
			if _, err := gfx3d.DecodeAndValidateGPUFrameV2(plainFrame, p.Manifest, gfx3d.DeviceLimits{}); err == nil {
				t.Fatal("unbiased frame accepted for overlay plan")
			}
		}
	}
}

func TestBrowserPlanV2OverlayMipmaps(t *testing.T) {
	base := mipImage(4, 4, 11)
	opts := BrowserPlanOptionsV2{
		BaseColorTextures: map[ObjectID]*RGBA8Texture{0: &base, 1: &base, 2: &base, 3: &base},
		Overlay:           BrowserDepthOverlayV2{Objects: []ObjectID{2, 0}, Bias: gfx3d.WebGPUDepthBias{Constant: -1}},
	}
	chain := map[*RGBA8Texture][]RGBA8Texture{&base: {mipImage(2, 2, 22), mipImage(1, 1, 33)}}
	p, err := BuildBrowserPlanV2WithMipmaps(BuildDefaultDemoScene(), indexedTestSurface(), opts, chain)
	if err != nil {
		t.Fatal(err)
	}
	d := &mipDevice{indexedDevice: &indexedDevice{t: t}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), indexedTestSurface())
	defer player.Close()
	for i, epoch := range []uint32{1, 1, 2} {
		d.bindings = nil
		frame, err := p.Frame(uint64(i+1), epoch)
		if err != nil {
			t.Fatal(err)
		}
		r, err := player.Replay(frame)
		if err != nil || r.Draws != 4 || i == 1 && r.UploadedBytes != 0 {
			t.Fatalf("frame %d: %+v, %v", i, r, err)
		}
		if len(d.views) != int(epoch) || d.views[epoch-1][3] != 3 || len(d.uploads) != 3*int(epoch) {
			t.Fatalf("expected one shared mip chain per epoch, got %v, %v", d.views, d.uploads)
		}
		want := [][2]uint32{{0, 256}, {1, 256}, {0, 768}, {1, 768}, {0, 0}, {1, 0}, {0, 512}, {1, 512}}
		if !slices.Equal(d.bindings, want) {
			t.Fatalf("expected meshes 1 and 3 before overlays 0 and 2, got %v", d.bindings)
		}
	}
}

func TestBrowserPlanV2OverlayMipmapBudget(t *testing.T) {
	// Reserve 19 base commands, four for the image and four for the overlay.
	// Four commands per mesh leave room for exactly one additional level.
	n := int((gfx3d.DefaultDeviceLimits().MaxRecords - 19 - 4 - 4) / 4)
	base := mipImage(4, 4, 11)
	images := make(map[ObjectID]*RGBA8Texture, n)
	for i := range n {
		images[ObjectID(i)] = &base
	}
	levels := []RGBA8Texture{mipImage(2, 2, 22), mipImage(1, 1, 33)}
	for count := 1; count <= 2; count++ {
		p := BrowserPlanV2{ranges: make([]meshRangeV2, n)}
		if err := p.snapshotTextures(images, nil, map[*RGBA8Texture][]RGBA8Texture{&base: levels[:count]}); err != nil {
			t.Fatal(err)
		}
		m := gfx3d.ManifestOptions{Pipelines: []gfx3d.PipelineDescriptor{{ID: 1, WebGPU: &gfx3d.WebGPUState{}}}}
		err := p.snapshotOverlay(BrowserDepthOverlayV2{Objects: []ObjectID{0}}, &m)
		if (err == nil) != (count == 1) {
			t.Fatalf("additional mip levels %d, overlay budget error %v", count, err)
		}
	}
}

func TestBrowserPlanV2OverlayByteBudget(t *testing.T) {
	// Use the length of an unread geometry slab to reach the setup limit.
	// Two overlays share one material. Only the ordinary draw uses the other.
	limit := int(gfx3d.DefaultDeviceLimits().MaxFrameBytes)
	slab := make([]byte, limit)
	for _, textured := range []bool{false, true} {
		// Header, 19 setup records, three draws, four overlay records,
		// two offsets per draw, two attachments and two frame bindings.
		reserved := 96 + 48*(19+3*4+4) + 3*32 + 64 + 2*32
		var images map[ObjectID]*RGBA8Texture
		var chains map[*RGBA8Texture][]RGBA8Texture
		if textured {
			base, other := mipImage(4, 4, 1), mipImage(1, 1, 2)
			images = map[ObjectID]*RGBA8Texture{0: &base, 1: &other, 2: &base}
			chains = map[*RGBA8Texture][]RGBA8Texture{&base: {mipImage(2, 2, 3), mipImage(1, 1, 4)}}
			// Two images, two mip writes, four aligned pixel blocks and
			// three material bindings (two ordinary and one shared overlay).
			reserved += 48*(2*4+2) + 64 + 3*16 + 3*80
		} else {
			reserved += 2 * 32 // two uniform-only materials
		}
		for _, excess := range []int{0, 16} {
			p := BrowserPlanV2{ranges: make([]meshRangeV2, 3), vertices: slab[:limit-reserved+excess]}
			if err := p.snapshotTextures(images, nil, chains); err != nil {
				t.Fatal(err)
			}
			m := gfx3d.ManifestOptions{Pipelines: []gfx3d.PipelineDescriptor{{ID: 1, WebGPU: &gfx3d.WebGPUState{}}}}
			err := p.snapshotOverlay(BrowserDepthOverlayV2{Objects: []ObjectID{0, 2}}, &m)
			if excess == 0 && err != nil || excess > 0 && (err == nil || !strings.Contains(err.Error(), "frame size")) {
				t.Errorf("textured=%v, %d bytes above limit: %v", textured, excess, err)
			}
		}
	}
}

func TestBrowserPlanV2InvalidOverlay(t *testing.T) {
	s := BuildDefaultDemoScene()
	for _, overlay := range []BrowserDepthOverlayV2{
		{Objects: []ObjectID{-1}},
		{Objects: []ObjectID{ObjectID(len(s.Objects))}},
		{Objects: []ObjectID{1, 1}},
		{Bias: gfx3d.WebGPUDepthBias{Constant: 1}},
		{Objects: []ObjectID{0}, Bias: gfx3d.WebGPUDepthBias{SlopeScale: float32(math.NaN())}},
	} {
		if _, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), BrowserPlanOptionsV2{Overlay: overlay}); err == nil {
			t.Fatalf("accepted invalid overlay %+v", overlay)
		}
	}
	// Account for hidden draws, an additional pipeline and its groups.
	n := int((gfx3d.DefaultDeviceLimits().MaxRecords - 19) / 4)
	p := &BrowserPlanV2{ranges: make([]meshRangeV2, n)}
	if err := p.snapshotOverlay(BrowserDepthOverlayV2{Objects: []ObjectID{0}}, &gfx3d.ManifestOptions{}); err == nil {
		t.Fatal("overlay exceeded the record budget")
	}
}
