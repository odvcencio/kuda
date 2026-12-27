package x_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os/exec"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// Keep count probes in their own epochs of the shared C23/Wasm32 trace.
const countEpoch = 10

func meshDrawCountCases(t *testing.T, bin string, packets [][]byte) []meshCase {
	t.Helper()
	le := binary.LittleEndian
	header := bytes.Clone(packets[0][:48])
	clear(header[24:40])
	seal := func(b []byte, id, epoch uint32) []byte {
		le.PutUint32(b[8:], id)
		le.PutUint32(b[16:], epoch)
		le.PutUint32(b[40:], uint32(len(b)))
		clear(b[44:48])
		le.PutUint32(b[44:], crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
		return b
	}
	// Construct independent wire probes, including malformed but valid-CRC records.
	counts := func(base []byte, pairs ...uint32) []byte {
		b := bytes.Clone(base)
		for i := 0; i < len(pairs); i += 2 {
			b = le.AppendUint32(b, 0x80000000|pairs[i])
			b = le.AppendUint32(b, pairs[i+1])
		}
		return b
	}
	var cases []meshCase
	add := func(name string, id uint32, b []byte, valid bool) {
		cases = append(cases, meshCase{name, seal(bytes.Clone(b), id, countEpoch), 16384, valid})
	}
	// Give object 2 a second 64-byte row, and make object 3 translucent.
	// Opaque 2 must precede translucent 1 and 3, even after both are hidden.
	const green = 48 + 132 + 3*100 + 16 + 2*80
	const blue = green + 16 + 64
	const surface = blue + 16 + 64
	snapshot := packets[0]
	prefix := append(bytes.Clone(snapshot[:blue]), snapshot[green+16:blue]...)
	prefix = append(prefix, snapshot[blue:surface]...)
	le.PutUint32(prefix[green+8:], 2)
	le.PutUint32(prefix[48+132+3*100-4:], 1)
	add("oversize snapshot count", 100, append(counts(prefix, 2, 3), snapshot[surface:]...), false)
	add("initial count", 100, append(counts(prefix, 2, 1), snapshot[surface:]...), true)
	add("zero object", 101, counts(header, 0, 0), false)
	add("unknown object", 101, counts(header, 4, 0), false)
	add("duplicate count", 101, counts(header, 1, 0, 1, 2), false)
	add("unordered counts", 101, counts(header, 2, 0, 1, 0), false)
	add("over capacity after hide", 101, counts(header, 1, 0, 3, 2), false)
	add("overflow count", 101, counts(header, 2, 0x10000), false)
	add("truncated count", 101, counts(header, 1, 0)[:55], false)
	add("unknown tag", 101, counts(header, 0x40000001, 0), false)
	add("untagged count", 101, le.AppendUint64(bytes.Clone(header), 1), false)
	add("bad checksum on unchanged count", 101, counts(header, 1, 2), false)
	cases[len(cases)-1].packet[44] ^= 1
	add("short output after hide", 101, counts(header, 1, 0), false)
	cases[len(cases)-1].capacity = 543 // One byte short of the two-draw frame.
	add("same ID retry", 101, header, true)
	written, err := exec.Command(bin, "count").Output()
	if err != nil || !bytes.Equal(written, seal(counts(header, 1, 1), 102, countEpoch)) {
		t.Fatalf("count-only writer: %x, err=%v", written, err)
	}
	add("shrink colored", 102, written, true)
	add("hide both strides", 103, counts(header, 1, 0, 2, 0), true)
	add("repeat zero and hide last", 104, counts(header, 1, 0, 3, 0), true)

	// Edit the last row in each hidden stream without changing either count.
	rows := bytes.Clone(packets[1])
	le.PutUint32(rows[36:], 2)
	for _, v := range []uint32{2, 1, 1, 0} {
		rows = le.AppendUint32(rows, v)
	}
	rows = append(rows, snapshot[green+16:blue]...)
	le.PutUint32(rows[160+48:], 0x3e800000) // Move the hidden green row to x = 0.25.
	for _, tc := range []struct {
		name   string
		offset int
		value  uint32
	}{
		{"past hidden capacity", 52, 2}, {"wrong hidden stride", 60, 0},
		{"empty row write", 56, 0}, {"wrong second range", 148, 2},
	} {
		b := bytes.Clone(rows)
		le.PutUint32(b[tc.offset:], tc.value)
		add(tc.name, 105, b, false)
	}
	add("partial hidden edits", 105, rows, true)
	add("show all retained rows", 106, counts(header, 1, 2, 2, 2, 3, 1), true)
	add("edit and shrink", 107, counts(packets[1], 1, 1, 2, 1), true)
	add("hide opaque", 108, counts(header, 1, 2, 2, 0), true)
	add("absent counts persist", 109, header, true)
	reset := seal(bytes.Clone(snapshot), 110, countEpoch+1)
	return append(cases, meshCase{"new epoch defaults", reset, 16384, true})
}

type countDevice struct {
	meshDevice
	group uint32
	draws [][2]uint32
}

func (d *countDevice) CreateCommandEncoder() (gfx3d.ReplayCommandEncoder, error) { return d, nil }
func (d *countDevice) BeginRenderPass(c []gfx3d.ReplayColor, z *gfx3d.ReplayDepth, s uint32) (gfx3d.ReplayRenderPass, error) {
	_, err := d.meshDevice.BeginRenderPass(c, z, s)
	return d, err
}
func (d *countDevice) SetBindGroupDynamic(_ uint32, _ gfx3d.ReplayResource, offsets []uint32) error {
	if len(offsets) != 1 || offsets[0]%256 != 0 {
		d.t.Fatal("invalid mesh offset", offsets)
	}
	d.group = offsets[0]/256 + 1
	return nil
}
func (d *countDevice) DrawIndexed(_, count, _ uint32, _ int32, _ uint32) error {
	d.draws = append(d.draws, [2]uint32{d.group, count})
	return nil
}

func checkMeshDrawCounts(t *testing.T, setup []byte, frames [][]byte) {
	t.Helper()
	// Each pair is {object ID, active count} in render order.
	want := [][][2]uint32{
		{{2, 1}, {1, 2}, {3, 1}}, // Snapshot with only the first green row active.
		{{2, 1}, {1, 2}, {3, 1}}, // Prior counts survived every failed edit.
		{{2, 1}, {1, 1}, {3, 1}},
		{{3, 1}},
		nil, nil, // Clear only, then edit hidden rows.
		{{2, 2}, {1, 2}, {3, 1}},
		{{2, 1}, {1, 1}, {3, 1}},
		{{1, 2}, {3, 1}},
		{{1, 2}, {3, 1}},
		{{2, 1}, {3, 1}, {1, 2}}, // Fresh epoch restores original material and counts.
	}
	uploads := [...]uint64{5: 144, 7: 80, 9: 0}
	if len(frames) != len(want) {
		t.Fatalf("got %d count frames", len(frames))
	}
	first, le := frames[0], binary.LittleEndian
	start, n := le.Uint32(first[112:]), le.Uint32(first[116:])
	m := meshProfile(t, first[start:start+n])
	d := &countDevice{meshDevice: meshDevice{sceneDevice{t: t}}}
	p := gfx3d.NewWGPUPlayer(d, d, m, gfx3d.DefaultDeviceLimits(), gfx3d.ReplayCapabilities{SurfaceWidth: 1024, SurfaceHeight: 1024, SurfaceFormat: gfx3d.GpuFormatBGRA8})
	defer p.Close()
	// The trace enters countEpoch from an earlier live mesh epoch.
	if _, err := p.Replay(setup); err != nil {
		t.Fatal(err)
	}
	for i, f := range frames {
		d.draws = nil
		r, err := p.Replay(f)
		if err != nil || d.live != 24 || !slices.Equal(want[i], d.draws) || int(r.Draws) != len(want[i]) {
			t.Fatalf("count frame %d: draws=%v, live=%d, err=%v", i, d.draws, d.live, err)
		}
		if i > 0 && i < len(frames)-1 {
			upload := uploads[i]
			if r.UploadedBytes != upload {
				t.Fatalf("count frame %d uploaded %d bytes, want %d", i, r.UploadedBytes, upload)
			}
			if upload == 0 && len(f) != 224+160*len(want[i]) {
				t.Fatalf("unexpected size for %d draws: %d bytes", len(want[i]), len(f))
			}
		}
	}
	p.Close()
	if d.live != 0 {
		t.Fatal("leaked mesh resources", d.live)
	}
}

const meshCountBrowser = `
{
  let greenX;
  const gpuDevice={...device,queue:{...device.queue,writeBuffer(buf,off,data){
    if (off===64) greenX=new DataView(data.buffer,data.byteOffset,data.length).getFloat32(48,true);
    device.queue.writeBuffer(buf,off,data);
  }}};
  const s=await createScene({wasm,gpuDevice,gpuContext,onGPUError:e=>{throw e;}});
  const start=submits, retired=destroyed.length;
  assert.equal(countPackets.length,11);
  for (const [packet,size] of countPackets) {
    const id=packet.readUInt32LE(8);
    writes.length=draws.length=layouts.length=0;
    assert.equal(await s.frame(packet),size);
    if (id===100 || id===110) continue;
    assert.equal(layouts.length,0);
    assert.equal(destroyed.length,retired);
    assert.deepEqual(writes,id===105 ? [[160,80,80],[128,64,64]] : id===107 ? [[160,80,80]] : []);
    if (id===104 || id===105) assert.deepEqual(draws,[]);
    if (id===106) {
      assert.deepEqual([secondX,greenX],[0.5,0.25]);
      assert.deepEqual(draws.map(d=>[d[0],d[2],d[6],d[7],d[8]]),[
        [256,128,2,"vs64",true],[0,160,2,"vs80",false],[512,64,1,"vs64",false]
      ]);
    }
  }
  s.close();
  assert.equal(submits-start,11);
  assert.equal(destroyed.length-retired,24);
}
`
