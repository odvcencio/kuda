package gfx3d

import (
	"bytes"
	"strings"
	"testing"
)

func TestTextureUploadStorage(t *testing.T) {
	var e GPUCommandEncoderV2
	data := []byte{1, 2, 3}
	e.Bulk(data)
	gpuCheck(t, e.ReserveBulk(4096))
	if !bytes.Equal(e.bulk, data) || cap(e.bulk) < 4096 {
		t.Fatal("reserve lost existing data")
	}
	e.Reset()
	if len(e.bulk) != 0 || cap(e.bulk) < 4096 {
		t.Fatal("reset lost reservation")
	}
	if e.ReserveBulk(DefaultDeviceLimits().MaxFrameBytes+1) == nil {
		t.Fatal("accepted unbounded reservation")
	}
}

func TestTextureUploadManifest(t *testing.T) {
	_, graph := testGraph(t)
	old, digest := graph.CanonicalBytes(), graph.Digest
	a := TextureUploadV2{gpuBase + 100, 4, 4, 1}
	b := TextureUploadV2{gpuBase + 101, 8, 4, 4}
	input := []TextureUploadV2{a, b}
	m, err := graph.WithTextureUploads(input)
	gpuCheck(t, err)
	input[0].Width++
	other, err := graph.WithTextureUploads(input)
	gpuCheck(t, err)
	if !m.valid() || m.uploads[0] != a || m.Digest == other.Digest || m.Digest == digest ||
		!bytes.Equal(old, graph.CanonicalBytes()) || graph.Digest != digest {
		t.Fatal("descriptors must be copied and sealed independently")
	}
	if _, err := m.WithTextureUploads(input); err == nil {
		t.Fatal("redeclared staged manifest")
	}
	for _, bad := range [][]TextureUploadV2{
		nil, {a, a}, {b, a}, {a, {a.Handle + gpuBase, 4, 4, 1}},
		{{1, 4, 4, 1}}, {{gpuBase, 4, 4, 1}}, {{a.Handle, 0, 1, 1}},
		{{a.Handle, 1, 8193, 1}}, {{a.Handle, 4, 4, 0}}, {{a.Handle, 4, 4, 4}},
	} {
		if _, err := graph.WithTextureUploads(bad); err == nil {
			t.Fatalf("accepted invalid descriptors %+v", bad)
		}
	}
}

func TestTextureUploadPackets(t *testing.T) {
	cg, graph := testGraph(t)
	a := TextureUploadV2{gpuBase + 100, 4, 4, 1}
	b := TextureUploadV2{gpuBase + 101, 4, 4, 1}
	m, err := graph.WithTextureUploads([]TextureUploadV2{a, b})
	gpuCheck(t, err)
	d, player := testGPU(t, m)
	defer player.Close()
	packet := func(manifest *GraphManifest, id uint64, flags uint32, tex TextureUploadV2, mutate func(*GPUCommandEncoderV2, *[8]uint32, *[7]uint32) int) []byte {
		e := new(GPUCommandEncoderV2)
		desc := tex.descriptor()
		write := [7]uint32{tex.Handle, 0, 0, 4, 4, 16, 4}
		n := 1
		if mutate != nil {
			n = mutate(e, &desc, &write)
		}
		e.Record(GpuResTexture, desc[:]...)
		for range n {
			e.Record(GpuOpWriteTexture, append(write[:], e.Bulk(make([]byte, 64)), 64)...)
		}
		e.Record(GpuOpSubmit)
		buf, err := e.Finalize(manifest, id, 1, flags)
		gpuCheck(t, err)
		return buf
	}
	for _, bad := range []struct {
		name   string
		flags  uint32
		mutate func(*GPUCommandEncoderV2, *[8]uint32, *[7]uint32) int
	}{
		{"surface", GpuFrameSurface, nil},
		{"capture", GpuFrameCapture, nil},
		{"extra resource", 0, func(e *GPUCommandEncoderV2, _ *[8]uint32, _ *[7]uint32) int {
			e.Record(GpuResBuffer, gpuBase+1, 16, GpuUsageCopyDst)
			return 1
		}},
		{"layer", 0, func(_ *GPUCommandEncoderV2, c *[8]uint32, _ *[7]uint32) int { c[3]++; return 1 }},
		{"usage", 0, func(_ *GPUCommandEncoderV2, c *[8]uint32, _ *[7]uint32) int { c[5] = GpuTextureCopyDst; return 1 }},
		{"missing", 0, func(_ *GPUCommandEncoderV2, _ *[8]uint32, _ *[7]uint32) int { return 0 }},
		{"duplicate", 0, func(_ *GPUCommandEncoderV2, _ *[8]uint32, _ *[7]uint32) int { return 2 }},
		{"different target", 0, func(_ *GPUCommandEncoderV2, _ *[8]uint32, w *[7]uint32) int { w[0]++; return 1 }},
		{"partial", 0, func(_ *GPUCommandEncoderV2, _ *[8]uint32, w *[7]uint32) int { w[3]--; return 1 }},
	} {
		buf := packet(m, 1, bad.flags, a, bad.mutate)
		if _, err := DecodeAndValidateGPUFrameV2(buf, m, DeviceLimits{}); err == nil {
			t.Fatalf("validated %s", bad.name)
		}
		if _, err := player.Replay(buf); err == nil || len(d.calls) != 0 {
			t.Fatalf("touched device on %s: %v, %v", bad.name, err, d.calls)
		}
	}
	if _, err := DecodeAndValidateGPUFrameV2(packet(graph, 1, 0, a, nil), graph, DeviceLimits{}); err == nil {
		t.Fatal("ordinary graph accepted missing passes")
	}
	if _, err := DecodeAndValidateGPUFrameV2(packet(m, 1, GpuFrameResourceReset, b, nil), m, DeviceLimits{}); err == nil {
		t.Fatal("reset skipped first texture")
	}
	// Each packet is self-contained. Replay also enforces order and residency.
	part2 := packet(m, 2, 0, b, nil)
	_, err = DecodeAndValidateGPUFrameV2(part2, m, DeviceLimits{})
	gpuCheck(t, err)
	if _, err := player.Replay(part2); err == nil || len(d.calls) != 0 {
		t.Fatal("accepted out-of-order packet")
	}
	_, err = player.Replay(packet(m, 1, 0, a, nil))
	gpuCheck(t, err)
	render := func(op uint32) ([]byte, error) {
		var e GPUCommandEncoderV2
		ops := goldenPrefix(&e, gpuBase)
		switch op {
		case GpuResRelease:
			e.Record(op, a.Handle)
		case GpuOpWriteTexture:
			e.Record(op, a.Handle, 0, 0, 4, 4, 16, 4, e.Bulk(make([]byte, 64)), 64)
		}
		return cg.EncodeFrameV2(&e, m, 3, 1, GpuFrameSurface, ops)
	}
	for _, op := range []uint32{GpuResRelease, GpuOpWriteTexture} {
		if _, err := render(op); err == nil || !strings.Contains(err.Error(), "staged textures are immutable") {
			t.Fatalf("mutation %#x: %v", op, err)
		}
	}
	frame, err := render(0)
	gpuCheck(t, err)
	calls := len(d.calls)
	if _, err := player.Replay(frame); err == nil || len(d.calls) != calls {
		t.Fatal("ran graph before all textures were ready")
	}
	_, err = player.Replay(part2)
	gpuCheck(t, err)
	_, err = player.Replay(frame)
	gpuCheck(t, err)
}
