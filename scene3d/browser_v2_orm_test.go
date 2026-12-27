package scene3d

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserPlanV2ORM(t *testing.T) {
	s := BuildDefaultDemoScene()
	if err := s.SetInstances(0, instanceRow(1, .5)); err != nil {
		t.Fatal(err)
	}
	red := &RGBA8Texture{1, 1, []byte{202, 41, 44, 127}}
	blue := &RGBA8Texture{1, 1, []byte{4, 65, 230, 255}}
	finish := &RGBA8Texture{2, 1, []byte{128, 230, 0, 0, 255, 36, 10, 0}}
	mip := RGBA8Texture{1, 1, []byte{192, 133, 5, 0}}
	// Share a finish across two albedos, an albedo across two finishes,
	// and one whole pair across the ordinary and overlay pipelines.
	opts := BrowserPlanOptionsV2{
		BaseColorTextures: map[ObjectID]*RGBA8Texture{0: red, 1: blue, 2: red, 3: red},
		ORMTextures:       map[ObjectID]*RGBA8Texture{0: finish, 1: finish, 3: finish},
		Skins:             map[ObjectID]BrowserSkinV2{0: testSkinV2(len(s.Objects[0].Mesh.Vertices), 1)},
		Indices:           map[ObjectID][]int{0: {0, 1, 2}},
		Overlay:           BrowserDepthOverlayV2{Objects: []ObjectID{2, 3}, Bias: gfx3d.WebGPUDepthBias{Constant: -1}},
	}
	plan, err := BuildBrowserPlanV2WithMipmaps(s, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{finish: {mip}})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]byte{bytes.Clone(red.Pixels), bytes.Clone(blue.Pixels), bytes.Clone(finish.Pixels), bytes.Clone(mip.Pixels), {255, 255, 255, 255}}
	clear(red.Pixels)
	clear(finish.Pixels)
	clear(mip.Pixels)
	clear(opts.ORMTextures)
	for epoch := uint32(1); epoch <= 2; epoch++ {
		packet, err := plan.Frame(uint64(epoch), epoch)
		if err != nil {
			t.Fatal(err)
		}
		f, err := gfx3d.DecodeAndValidateGPUFrameV2(packet, plan.Manifest, gfx3d.DeviceLimits{})
		if err != nil {
			t.Fatal(err)
		}
		var uploads [][]byte
		views := make(map[uint32]uint32)
		groups := make(map[uint32][2]uint32)
		var bound [][2]uint32
		var textures []uint32
		read := binary.LittleEndian.Uint32
		for _, r := range f.Records {
			w := r.Words
			switch r.Opcode {
			case gfx3d.GpuResTexture:
				if w[4] != gfx3d.GpuFormatDepth24Plus {
					format := uint32(gfx3d.GpuFormatRGBA8SRGB)
					if len(textures) >= 2 {
						format = gfx3d.GpuFormatRGBA8
					}
					if w[4] != format {
						t.Fatalf("texture %d format %d, want %d", len(textures), w[4], format)
					}
					textures = append(textures, w[0])
				}
			case gfx3d.GpuOpWriteTexture:
				uploads = append(uploads, r.Data)
			case gfx3d.GpuResTextureView:
				views[w[0]] = w[1]
			case gfx3d.GpuResBindGroup:
				if w[2] == 1 {
					if len(r.Data) != 4*24 || read(r.Data[3*24:]) != 3 {
						t.Fatal("missing finish binding")
					}
					groups[w[0]] = [2]uint32{views[read(r.Data[24+8:])], views[read(r.Data[3*24+8:])]}
				}
			case gfx3d.GpuOpSetBindGroup:
				if w[0] == 1 {
					bound = append(bound, groups[w[1]])
				}
			}
		}

		if f.Draws != 4 || len(textures) != 4 || len(groups) != 5 || !slices.EqualFunc(uploads, want, bytes.Equal) {
			t.Fatalf("epoch %d: %d draws, textures %v groups %v uploads %v", epoch, f.Draws, textures, groups, uploads)
		}
		if !slices.Equal(bound, [][2]uint32{
			{textures[0], textures[2]}, {textures[1], textures[2]},
			{textures[0], textures[3]}, {textures[0], textures[2]},
		}) {
			t.Fatalf("texture pair per draw %v", bound)
		}
	}
}

func TestBrowserPlanV2ORMInputs(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects[1].Visible = false
	tex := mipImage(4, 4, 19)
	level := mipImage(2, 2, 20)
	opts := BrowserPlanOptionsV2{}
	build := func() (*BrowserPlanV2, error) {
		return BuildBrowserPlanV2WithMipmaps(s, indexedTestSurface(), opts, map[*RGBA8Texture][]RGBA8Texture{&tex: {level}})
	}
	for _, bad := range []map[ObjectID]*RGBA8Texture{
		{-1: &tex}, {ObjectID(len(s.Objects)): &tex}, {1: &tex, 2: nil},
		{1: &tex, 2: {1, 1, nil}}, {1: &tex, 2: {8193, 1, make([]byte, 4*8193)}},
	} {
		opts.ORMTextures = bad
		if _, err := build(); err == nil {
			t.Fatal("accepted invalid finish map")
		}
	}
	opts.ORMTextures = map[ObjectID]*RGBA8Texture{1: &tex}
	level.Width = 1
	if _, err := build(); err == nil {
		t.Fatal("accepted invalid finish mip")
	}
	level.Width = 2
	// Even a hidden object reserves the full chain, plus both white
	// fallbacks (one linear and one sRGB) for the mixed scene.
	opts.TextureStagingBytes = 4*4*4 + 2*2*4 + 4 + 4 - 1
	if _, err := build(); err == nil {
		t.Fatal("overspent staged texture budget")
	}
	opts.TextureStagingBytes++
	p, err := build()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Frame(1, 1); err == nil {
		t.Fatal("rendered before ORM transfer")
	}
	// Sharing one byte source across both roles still requires two formats.
	opts.BaseColorTextures = opts.ORMTextures
	opts.TextureStagingBytes = 0
	p, err = build()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.textures) != 4 || len(p.mipmaps) != 2 {
		t.Fatal("aliased sRGB and linear data")
	}
}
