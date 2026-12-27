package scene3d

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserPlanV2TextureInputs(t *testing.T) {
	s := BuildDefaultDemoScene()
	build := func(images map[ObjectID]*RGBA8Texture) error {
		_, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), BrowserPlanOptionsV2{BaseColorTextures: images})
		return err
	}
	pixel := &RGBA8Texture{1, 1, []byte{0, 1, 2, 3}}
	for i, bad := range []map[ObjectID]*RGBA8Texture{
		{-1: pixel}, {ObjectID(len(s.Objects)): pixel}, {0: nil},
		{0: {0, 1, nil}}, {0: {1, 0, nil}}, {0: {1, 1, []byte{1, 2, 3}}},
		{0: {1, 1, make([]byte, 8)}}, {0: {1 << 31, 1 << 31, nil}},
		{0: {math.MaxUint32, 1, nil}}, {0: {8193, 1, make([]byte, 4*8193)}},
	} {
		if build(bad) == nil {
			t.Errorf("accepted invalid texture case %d", i)
		}
	}
	// Distinct descriptors sharing caller storage still count separately.
	// Sixteen 4 MiB images would consume the whole frame before geometry.
	pixels := make([]byte, 1024*1024*4)
	many := make(map[ObjectID]*RGBA8Texture)
	for range 16 {
		obj := s.Objects[0]
		obj.ID = ObjectID(len(s.Objects))
		s.Objects = append(s.Objects, obj)
		many[obj.ID] = &RGBA8Texture{1024, 1024, pixels}
	}
	if err := build(many); err == nil || !strings.Contains(err.Error(), "frame size") {
		t.Fatalf("texture budget: %v", err)
	}

	// Each distinct image adds four records. Include hidden objects so
	// later visibility changes cannot make the snapshot impossible to draw.
	n := int(gfx3d.DefaultDeviceLimits().MaxRecords / 8)
	p := BrowserPlanV2{ranges: make([]meshRangeV2, n)}
	many = make(map[ObjectID]*RGBA8Texture, n)
	for i := range n {
		tex := *pixel
		many[ObjectID(i)] = &tex
	}
	if p.snapshotTextures(many, nil, nil) == nil {
		t.Fatal("accepted a plan exceeding the texture command budget")
	}
}

func TestBrowserPlanV2TextureSnapshot(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects[0].Material.PBR.BaseColor.W = .5
	if err := s.SetInstances(0, instanceRow(1, .5)); err != nil {
		t.Fatal(err)
	}
	red := &RGBA8Texture{2, 1, []byte{255, 0, 0, 85, 0, 255, 0, 1}}
	blue := &RGBA8Texture{1, 1, []byte{0, 0, 255, 127}}
	opts := BrowserPlanOptionsV2{
		Indices:           map[ObjectID][]int{0: {0, 1, 2}},
		InstanceCapacity:  map[ObjectID]int{0: 2},
		BaseColorTextures: map[ObjectID]*RGBA8Texture{3: blue, 2: red, 0: red},
	}
	p, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]byte{slices.Clone(red.Pixels), {255, 255, 255, 255}, slices.Clone(blue.Pixels)}
	red.Pixels[0], red.Width, blue.Pixels = 0, 0, nil
	clear(opts.BaseColorTextures)
	for epoch := uint32(1); epoch <= 2; epoch++ {
		frame, err := p.Frame(uint64(epoch), epoch)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DefaultDeviceLimits())
		if err != nil {
			t.Fatal(err)
		}
		var uploaded [][]byte
		var bindings []uint32
		views := make(map[uint32]uint32)
		groups := make(map[uint32]uint32)
		var handles []uint32
		var uniforms, materials, instances []byte
		for _, r := range decoded.Records {
			switch r.Opcode {
			case gfx3d.GpuOpWriteTexture:
				uploaded = append(uploaded, r.Data)
				handles = append(handles, r.Words[0])
			case gfx3d.GpuResTextureView:
				views[r.Words[0]] = r.Words[1]
			case gfx3d.GpuResBindGroup:
				if r.Words[2] == 1 {
					// The second six-word entry binds the texture view.
					groups[r.Words[0]] = views[binary.LittleEndian.Uint32(r.Data[24+8:])]
				}
			case gfx3d.GpuOpSetBindGroup:
				if r.Words[0] == 1 {
					if off := binary.LittleEndian.Uint32(r.Data); off != uint32(len(bindings))*uniformStrideV2 {
						t.Fatalf("wrong material offset %d", off)
					}
					bindings = append(bindings, groups[r.Words[1]])
				}
			case gfx3d.GpuOpWriteBuffer:
				switch r.Words[0] {
				case uniformsV2:
					uniforms = r.Data
				case materialsV2:
					materials = r.Data
				case instancesV2:
					instances = r.Data
				}
			}
		}
		if !slices.EqualFunc(uploaded, want, bytes.Equal) || len(groups) != 3 ||
			!slices.Equal(bindings, []uint32{handles[0], handles[1], handles[0], handles[2]}) {
			t.Fatalf("epoch %d uploads %v groups %v draws %v", epoch, uploaded, groups, bindings)
		}
		f32 := func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
		alpha := f32(materials[12:]) * f32(uniforms[120:]) * f32(instances[80+76:]) * float32(uploaded[0][3]) / 255
		if alpha != float32(1)/12 {
			t.Fatalf("composed opacity = %g, want 1/12", alpha)
		}
	}
}

func TestBrowserPlanV2TextureShaders(t *testing.T) {
	// Preserve the original WGSL exactly for every untextured layout.
	for _, tc := range []struct {
		stride int
		plain  string
	}{
		{0, "7e9bb2a06464aac2f6a8a25f1ddc159693175bd5e474deac1e7b0372c61d21b6"},
		{InstanceTransformStrideFloats, "d073701e91f78ac589ab9cd117d66af4bf8785bdd8ce8b800656115d995940cb"},
		{InstanceStrideFloats, "d3ce3700a9144707ccda79d504418eac6cbf04d1654e0900a4f49ae102bc1c60"},
	} {
		s := BuildDefaultDemoScene()
		switch tc.stride {
		case InstanceTransformStrideFloats:
			if err := s.SetInstanceTransforms(0, instanceRow(1, .5)[:tc.stride]); err != nil {
				t.Fatal(err)
			}
		case InstanceStrideFloats:
			if err := s.SetInstances(0, instanceRow(1, .5)); err != nil {
				t.Fatal(err)
			}
		}
		plain, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(plain.shader)) != tc.plain {
			t.Fatalf("changed untextured shader for stride %d", tc.stride)
		}
		opts := BrowserPlanOptionsV2{BaseColorTextures: map[ObjectID]*RGBA8Texture{0: {1, 1, []byte{1, 2, 3, 4}}}}
		p, err := BuildBrowserPlanV2WithOptions(s, indexedTestSurface(), opts)
		if err != nil {
			t.Fatal(err)
		}
		src := string(p.shader)
		if strings.Count(src, "u_materialuniforms.base_color") != 1 ||
			!strings.Contains(src, "base_color * textureSample(base_color_texture, base_color_sampler, inp.uv)") ||
			!strings.Contains(src, "albedo.rgb * tint") || !strings.Contains(src, "albedo.a * u_frameuniforms.material_params.z") ||
			strings.Contains(src, " * inp.instance_color.a") != (tc.stride == InstanceStrideFloats) ||
			strings.Contains(src, " * inp.instance_color.rgb") != (tc.stride == InstanceStrideFloats) {
			t.Fatalf("wrong albedo or tint for stride %d", tc.stride)
		}
		if naga, err := exec.LookPath("naga"); err == nil {
			t.Logf("validating stride %d with Naga", tc.stride)
			path := filepath.Join(t.TempDir(), "material.wgsl")
			if err := os.WriteFile(path, p.shader, 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(naga, path).CombinedOutput(); err != nil {
				t.Fatalf("stride %d: %v\n%s", tc.stride, err, out)
			}
		}
	}
}
