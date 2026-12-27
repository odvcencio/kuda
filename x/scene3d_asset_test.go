package x_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

type atlasDevice struct {
	meshDevice
	pixels []byte
	writes int
}

func (d *atlasDevice) Queue() gfx3d.ReplayQueue { return d }

func (d *atlasDevice) WriteTextureLevelLayer(_ gfx3d.ReplayResource, mip, layer, w, h, pitch, rows uint32, data []byte) error {
	if w == 2 && h == 1 && len(data) == 8 {
		return nil // inline fixture
	}
	if mip != 0 || layer != 0 || w != 2048 || h != 4096 || pitch != 8192 || rows != h ||
		len(data) != 32<<20 || &data[0] != &d.pixels[0] || data[0] != 17 || data[len(data)-1] != 93 {
		d.t.Fatalf("unexpected atlas upload %dx%d, pitch %d, bytes %d", w, h, pitch, len(data))
	}
	d.writes++
	return nil
}

func checkMeshAssets(t *testing.T, frames [][]byte) {
	t.Helper()
	setup, delta, reset, next := frames[4], frames[5], frames[6], frames[7]
	le := binary.LittleEndian
	start, n := le.Uint32(setup[112:]), le.Uint32(setup[116:])
	m := meshProfile(t, setup[start:start+n])
	pixels := make([]byte, (32<<20)+1)[:32<<20]
	pixels[0], pixels[len(pixels)-1] = 17, 93
	d := &atlasDevice{meshDevice: meshDevice{sceneDevice{t: t}}, pixels: pixels}
	p := gfx3d.NewWGPUPlayer(d, d, m, gfx3d.DefaultDeviceLimits(), gfx3d.ReplayCapabilities{
		SurfaceWidth: 1024, SurfaceHeight: 1024, SurfaceFormat: gfx3d.GpuFormatBGRA8,
	})
	defer p.Close()
	asset := gfx3d.RGBA8Asset{ID: 25, Width: 2048, Height: 4096, RGBA: pixels}
	if _, err := p.ReplayWithTextureAsset(frames[0], asset); err == nil || d.live != 0 {
		t.Fatal("accepted an unexpected asset for an inline frame")
	}
	inline, err := p.Replay(frames[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Replay(setup); err == nil {
		t.Fatal("accepted a snapshot without its texture asset")
	}
	for name, bad := range map[string]gfx3d.RGBA8Asset{
		"ID":    {ID: 26, Width: 2048, Height: 4096, RGBA: pixels},
		"shape": {ID: 25, Width: 4096, Height: 2048, RGBA: pixels},
		"short": {ID: 25, Width: 2048, Height: 4096, RGBA: pixels[:len(pixels)-1]},
		"long":  {ID: 25, Width: 2048, Height: 4096, RGBA: pixels[:len(pixels)+1]},
	} {
		if _, err := p.ReplayWithTextureAsset(setup, bad); err == nil {
			t.Errorf("accepted bad asset %s", name)
		}
	}
	// Keep CRC valid when changing the destination texture, so rejection
	// depends on the binding to the supplied asset.
	bad := bytes.Clone(setup)
	for pos := 96; pos < int(le.Uint32(bad[40:])); pos += int(le.Uint32(bad[pos+4:])) {
		if le.Uint32(bad[pos:]) == gfx3d.GpuResTexture {
			le.PutUint32(bad[pos+12:], 1024)
			break
		}
	}
	clear(bad[56:60])
	le.PutUint32(bad[56:], crc32.Checksum(bad, crc32.MakeTable(crc32.Castagnoli)))
	if _, err := p.ReplayWithTextureAsset(bad, asset); err == nil || d.writes != 0 || d.submits != 1 || d.live != 24 {
		t.Fatal("bad texture changed the live frame")
	}
	if _, err := p.Replay(frames[1]); err != nil {
		t.Fatal("prior epoch unavailable after rejected snapshots", err)
	}
	for i, pair := range [][2][]byte{{setup, delta}, {reset, next}} {
		if i == 1 {
			p.HandleDeviceLost()
			asset.ID = 27
			if _, err := p.ReplayWithTextureAsset(reset, asset); err == nil || d.live != 0 {
				t.Fatal("lost player still active")
			}
			if err := p.Reset(4); err != nil {
				t.Fatal(err)
			}
		}
		r, err := p.ReplayWithTextureAsset(pair[0], asset)
		if err != nil || r.UploadedBytes != inline.UploadedBytes-8+uint64(len(pixels)) || d.writes != i+1 || d.live != 24 {
			t.Fatalf("snapshot %d: %+v writes=%d live=%d err=%v", i, r, d.writes, d.live, err)
		}
		if _, err := p.ReplayWithTextureAsset(pair[1], asset); err == nil {
			t.Fatal("unexpected upload on delta")
		}
		r, err = p.Replay(pair[1])
		if err != nil || r.UploadedBytes != 80 || d.writes != i+1 {
			t.Fatalf("delta %d: %+v writes=%d err=%v", i, r, d.writes, err)
		}
	}
	p.Close()
	if d.live != 0 || d.submits != 6 {
		t.Fatalf("closed with %d resources after %d submits", d.live, d.submits)
	}
}
