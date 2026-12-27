package x_test

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/std/gfx3d"
)

const sceneExample = "../examples/scene3d_wasm"

func sceneTestProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, path := range []string{sceneExample + "/kuda.toml", sceneExample + "/main.kd", "testdata/capacity_test.kd.in"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(path), ".in")
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	idx, result, err := check.CheckPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Layer.Close()
	if len(result.Diagnostics) != 0 {
		t.Fatalf("scene test project: %v", result.Diagnostics)
	}
	return dir
}

func sceneModule(t *testing.T, dir string, target ir.Target) *ir.Module {
	t.Helper()
	opts := pkg.Options{Target: target, DisableCache: true, PtrSize: 8, IncludeTests: true}
	if target == ir.TargetWasm32 {
		opts.PtrSize = 4
	}
	m, _, err := pkg.CompileProject(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	sizes := map[string]uint32{"SceneSyncHeader": 48, "CameraSync": 132, "TransformSync": 68, "MaterialSync": 32, "InstanceDelta": 16}
	for _, sd := range m.Structs {
		name := strings.TrimPrefix(sd.Name, "x_scene3d__")
		if size, ok := sizes[name]; ok {
			if sd.Repr != ir.ReprWire || sd.Size != size || sd.WireSize != size || sd.WireAlign != 4 {
				t.Fatalf("%s layout %+v", name, sd)
			}
			delete(sizes, name)
		}
	}
	if len(sizes) != 0 {
		t.Fatalf("missing wire layouts %v", sizes)
	}
	return m
}

func TestScene3DWasmInterop(t *testing.T) {
	project := sceneTestProject(t)
	// Also compile the full module, including the SIMD helpers excluded from the bundle.
	full, err := wasm32.Emit(sceneModule(t, project, ir.TargetWasm32))
	if err != nil {
		t.Fatal(err)
	}
	if audit, err := attest.AuditWASM(full, nil); err != nil || !audit.OK || audit.Summary["import_count"] != 0 {
		t.Fatalf("full module audit %+v %v", audit, err)
	}
	bundle, err := js.EmitScene3DBrowserBundle(sceneModule(t, sceneExample, ir.TargetWasm32), "scene")
	if err != nil {
		t.Fatal(err)
	}
	audit, err := attest.AuditWASM(bundle.WASM, nil)
	if err != nil || !audit.OK || audit.Summary["import_count"] != 0 {
		t.Fatalf("audit %+v %v", audit, err)
	}
	gz, err := js.GzipBest(bundle.WASM)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scene.wasm raw=%d B gzip-9=%d B imports=0", len(bundle.WASM), len(gz))
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("native FTLC ELF execution needs Linux amd64")
	}
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip(err)
	}
	c, err := c23.Emit(sceneModule(t, project, ir.TargetC23), c23.Options{EnableDCE: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source, bin, facts := filepath.Join(dir, "scene.c"), filepath.Join(dir, "scene"), filepath.Join(dir, "facts.json")
	if err = os.WriteFile(source, []byte(c.Source+sceneServer), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-static", "--facts="+facts, source, "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(facts)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Functions []struct {
			Name      string
			Runtime   bool
			Allocates json.RawMessage
		}
	}
	if err = json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, fn := range report.Functions {
		if string(fn.Allocates) != "null" {
			t.Fatalf("%s allocates: %s", fn.Name, fn.Allocates)
		}
		if !fn.Runtime {
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("missing FTLC facts")
	}
	file, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, p := range file.Progs {
		if p.Type == elf.PT_INTERP || p.Type == elf.PT_DYNAMIC {
			t.Fatal("dynamic ELF")
		}
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("FTLC -O3 static ELF=%d B allocates: null for all %d functions (%d non-runtime)", info.Size(), len(report.Functions), checked)
	stream, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	checkSceneStream(t, stream)
	t.Run("execute_wasm32", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("optional WASM execution requires node")
		}
		path := filepath.Join(dir, "scene.wasm")
		if err = os.WriteFile(path, bundle.WASM, 0600); err != nil {
			t.Fatal(err)
		}
		fullPath := filepath.Join(dir, "full.wasm")
		if err = os.WriteFile(fullPath, full, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, "-e", sceneClient, path, fullPath)
		cmd.Stdin = bytes.NewReader(stream)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("client: %v\n%s", err, out)
		}
		t.Log("C23 and WASM32 KGPU frames byte-identical for setup, delta and epoch reset")
	})
}

func checkSceneStream(t *testing.T, stream []byte) {
	t.Helper()
	le := binary.LittleEndian
	d := &sceneDevice{t: t}
	var player *gfx3d.WGPUPlayer
	var profile *gfx3d.GraphManifest
	for i, label := range []string{"setup", "delta", "reset"} {
		if len(stream) < 48 {
			t.Fatal("missing wire header")
		}
		n := int(le.Uint32(stream[40:]))
		if n != []int{636, 144, 636}[i] || len(stream) < n+96 {
			t.Fatal("wire length", n)
		}
		packet := stream[:n]
		if string(packet[:4]) != "KSCN" || le.Uint32(packet[4:]) != 1 || le.Uint64(packet[8:]) != 0x100000001+uint64(i) {
			t.Fatal("wire header")
		}
		tmp := bytes.Clone(packet)
		clear(tmp[44:48])
		if crc32.Checksum(tmp, crc32.MakeTable(crc32.Castagnoli)) != le.Uint32(packet[44:]) {
			t.Fatal("wire checksum")
		}
		stream = stream[n:]
		size := int(le.Uint32(stream[8:]))
		if size < 120 || size > len(stream) {
			t.Fatal("frame length", size)
		}
		frame := stream[:size]
		stream = stream[size:]
		if i != 1 {
			// Derive the approved shader hash and graph digest independently of the frame header.
			p, count := int(le.Uint32(frame[112:])), int(le.Uint32(frame[116:]))
			if p < 96 || p+count > size {
				t.Fatal("shader span")
			}
			manifest, err := sceneProfile(frame[p : p+count])
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, manifest, gfx3d.DefaultDeviceLimits())
			if err != nil {
				t.Fatal(err)
			}
			checkReferenceEncoding(t, decoded, manifest, frame)
			if i == 0 {
				profile = manifest
				player = gfx3d.NewWGPUPlayer(d, d, manifest, gfx3d.DefaultDeviceLimits(), gfx3d.ReplayCapabilities{SurfaceWidth: 1024, SurfaceHeight: 1024, SurfaceFormat: gfx3d.GpuFormatBGRA8})
			}
		}
		// Deltas deliberately reference retained handles. Replay validates against the live table.
		r, err := player.Replay(frame)
		if err != nil {
			t.Fatal(err)
		}
		if r.FrameID != le.Uint64(packet[8:]) || r.Epoch != le.Uint32(packet[16:]) || r.Passes != 1 || r.Draws != 2 || d.submits != i+1 || d.indexed != i+1 || d.direct != i+1 {
			t.Fatalf("unexpected replay %+v", r)
		}
		if i == 1 && (r.UploadedBytes != 80 || !bytes.Equal(d.delta, packet[64:])) {
			t.Fatal("bad second-row upload")
		}
		t.Logf("%s wire=%d B KGPU=%d B epoch=%d draws=%d uploads=%d B", label, n, size, r.Epoch, r.Draws, r.UploadedBytes)
	}
	player.Close()
	if d.live != 0 || d.groups != 4 {
		t.Fatalf("live=%d groups=%d", d.live, d.groups)
	}
	checkCapacityStream(t, stream, profile)
}

func checkCapacityStream(t *testing.T, stream []byte, profile *gfx3d.GraphManifest) {
	t.Helper()
	le := binary.LittleEndian
	d := &sceneDevice{t: t}
	player := gfx3d.NewWGPUPlayer(d, d, profile, gfx3d.DefaultDeviceLimits(), gfx3d.ReplayCapabilities{SurfaceWidth: 1024, SurfaceHeight: 1024, SurfaceFormat: gfx3d.GpuFormatBGRA8})
	for i, tc := range []struct {
		stride uint32
		rows   []uint32
	}{
		{80, []uint32{13103}},
		{80, []uint32{4848, 122, 116, 19}},
		{64, []uint32{16379}},
		{80, []uint32{13079, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
	} {
		d.rows, d.sizes = tc.rows, nil
		n := 48 + 132 + 116*len(tc.rows)
		for _, count := range tc.rows {
			n += int(tc.stride * count)
		}
		for step := range 2 {
			if step == 1 {
				n = 48 + 16 + int(tc.stride)
			}
			if len(stream) < n+96 || int(le.Uint32(stream[40:])) != n {
				t.Fatalf("epoch %d step %d: expected %d wire bytes", i+1, step, n)
			}
			packet := stream[:n]
			size := int(le.Uint32(stream[n+8:]))
			if size < 96 || size > len(stream)-n {
				t.Fatalf("bad KGPU frame size %d", size)
			}
			d.indexed, d.delta = 0, nil
			receipt, err := player.Replay(stream[n : n+size])
			if err != nil {
				t.Fatal(err)
			}
			stream = stream[n+size:]
			if int(receipt.Epoch) != i+1 || int(receipt.Draws) != len(tc.rows) || d.indexed != len(tc.rows) || len(d.sizes) != len(tc.rows) {
				t.Fatalf("unexpected replay %+v buffers %v", receipt, d.sizes)
			}
			// The scene profile shares ten resources and retains one buffer per object.
			if want := 10 + len(tc.rows); d.live != want {
				t.Fatalf("epoch %d retained %d resources, want %d", receipt.Epoch, d.live, want)
			}
			for j, count := range tc.rows {
				if d.sizes[j] != count*tc.stride {
					t.Fatalf("buffer %d size %d, want %d", j, d.sizes[j], count*tc.stride)
				}
			}
			if step == 1 && (receipt.UploadedBytes != uint64(tc.stride) || d.offset != (tc.rows[0]-1)*tc.stride || !bytes.Equal(d.delta, packet[64:])) {
				t.Fatalf("wrong last-row upload at %d (%d bytes)", d.offset, receipt.UploadedBytes)
			}
			t.Logf("epoch %d wire=%d KGPU=%d rows=%v stride=%d", receipt.Epoch, n, size, tc.rows, tc.stride)
		}
	}
	player.Close()
	if len(stream) != 0 || d.live != 0 {
		t.Fatalf("trailing=%d live=%d", len(stream), d.live)
	}
}

// Rebuild standalone frames with the reference encoder to compare all bytes,
// including record padding, absolute bulk offsets, digest and checksum.
func checkReferenceEncoding(t *testing.T, f *gfx3d.DecodedGPUFrameV2, m *gfx3d.GraphManifest, frame []byte) {
	t.Helper()
	var e gfx3d.GPUCommandEncoderV2
	for _, r := range f.Records {
		w := append([]uint32(nil), r.Words...)
		switch r.Opcode {
		case gfx3d.GpuResShader, gfx3d.GpuOpWriteBuffer, gfx3d.GpuOpBeginRenderPass:
			w[2] = e.Bulk(r.Data)
		case gfx3d.GpuOpWriteTexture:
			w[7] = e.Bulk(r.Data)
		case gfx3d.GpuResBindGroup:
			w[4] = e.Bulk(r.Data)
		case gfx3d.GpuOpSetBindGroup:
			w[3] = e.Bulk(r.Data)
		}
		if err := e.Record(r.Opcode, w...); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.Finalize(m, f.FrameID, f.Epoch, f.Flags)
	if err != nil || !bytes.Equal(got, frame) {
		t.Fatalf("reference encoding differs: %v", err)
	}
}

func sceneProfile(shader []byte) (*gfx3d.GraphManifest, error) {
	g := gfx3d.NewFrameGraph("scene3d")
	if err := g.AddPass(gfx3d.PassDesc{Name: "scene", Kind: gfx3d.PassRender}); err != nil {
		return nil, err
	}
	cg, err := g.Compile(false)
	if err != nil {
		return nil, err
	}
	opts := gfx3d.ManifestOptions{Shaders: []gfx3d.ApprovedShaderArtifact{{ID: 1, SHA256: sha256.Sum256(shader)}}}
	for _, stride := range []uint32{64, 80} {
		layout := gfx3d.WebGPUVertexLayout{Instance: true}
		for i := uint32(0); i < stride; i += 16 {
			layout.Attributes = append(layout.Attributes, gfx3d.WebGPUVertexAttribute{Location: i / 16, Offset: i, Format: "float32x4"})
		}
		opts.Pipelines = append(opts.Pipelines, gfx3d.PipelineDescriptor{
			ID: stride, VertexEntry: fmt.Sprint("vs", stride), FragmentEntry: "fs", SampleCount: 1,
			VertexStrides: []uint32{stride}, ColorFormats: []uint32{gfx3d.GpuFormatBGRA8},
			MinBindingSizes: []gfx3d.BindingSize{{Size: 240}},
			WebGPU: &gfx3d.WebGPUState{
				VertexBuffers: []gfx3d.WebGPUVertexLayout{layout},
				BindGroups: [][]gfx3d.WebGPUBinding{{
					{Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUVertex, Dynamic: true},
					{Binding: 1, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment},
					{Binding: 2, Kind: gfx3d.GpuBindingSampler, Visibility: gfx3d.WebGPUFragment},
				}},
			},
		})
	}
	return cg.BuildManifest(opts)
}

// The harness supplies storage and stdout only. Both codecs run in Kuda.
const sceneServer = `
#include <unistd.h>
int main(void) {
    uint8_t state[4096] = {0}, packet[1024], rows[160], frame[8192];
    for (unsigned i = 1; i <= 3; i++) {
        size_t n = scene_update((kd_slice_mut_u8){packet,sizeof packet},(kd_slice_mut_u8){rows,sizeof rows},0x100000000ULL+i,i==3?2:1,i!=2);
        if (!n) return 1;
        packet[n-1] ^= 1;
        if (scene_frame((kd_slice_mut_u8){state,sizeof state},(kd_slice_u8){packet,n},(kd_slice_mut_u8){frame,sizeof frame})) return 5;
        packet[n-1] ^= 1;
        if (scene_frame((kd_slice_mut_u8){state,sizeof state},(kd_slice_u8){packet,n},(kd_slice_mut_u8){frame,384})) return 4;
        uint32_t len = scene_frame((kd_slice_mut_u8){state,sizeof state},(kd_slice_u8){packet,n},(kd_slice_mut_u8){frame,sizeof frame});
        if (!len) return 2;
        if (write(1,packet,n) != n || write(1,frame,len) != len) return 3;
    }
    static uint8_t fresh[4096], input[1048576], output[2097152];
    for (unsigned i = 0; i < 8; i++) {
        uint32_t len = capacity_frame((kd_slice_mut_u8){fresh,sizeof fresh},
            (kd_slice_mut_u8){input,sizeof input},(kd_slice_mut_u8){output,sizeof output},i);
        if (!len) return 10+i;
        uint32_t n = input[40] | input[41]<<8 | input[42]<<16 | (uint32_t)input[43]<<24;
        if (write(1,input,n) != n || write(1,output,len) != len) return 20+i;
    }
    return 0;
}
`

const sceneClient = `
const fs = require("node:fs"), assert = require("node:assert/strict");
const moduleBytes = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
assert.deepEqual(WebAssembly.Module.imports(moduleBytes),[]);
const x = new WebAssembly.Instance(moduleBytes).exports;
const mem = new Uint8Array(x.memory.buffer), src = fs.readFileSync(0);
const slice = (p,n) => BigInt(p) | (BigInt(n)<<32n);
const state = slice(8192,4096), output = slice(16384,8192);
let p = 0;
for (let i=0;i<3;i++) {
  const n = src.readUInt32LE(p+40), wire = slice(12288,n);
  const packet = src.subarray(p,p+n);
  mem.set(packet,12288);
  mem[12288+n-1] ^= 1;
  assert.equal(x.scene_frame(state,wire,output),0,"CRC");
  mem.set(packet,12288);
  assert.equal(x.scene_frame(state,slice(12288,n-1),output),0,"truncated");
  assert.equal(x.scene_frame(state,wire,slice(16384,384)),0,"short destination");
  if (i===1) {
    for (const [off,value] of [[24,2],[36,0xffffffff],[48,3],[52,2],[56,0xffffffff],[60,2],[64,0x7fc00000]]) {
      const bad = Buffer.from(packet);
      bad.writeUInt32LE(value,off);
      bad.writeUInt32LE(0,44);
      let crc = -1;
      for (const b of bad) {
        crc ^= b;
        for (let j=0;j<8;j++) crc=(crc>>>1)^((crc&1)?0x82f63b78:0);
      }
      bad.writeUInt32LE(~crc>>>0,44);
      mem.set(bad,12288);
      assert.equal(x.scene_frame(state,wire,output),0,"invalid field "+off);
    }
    mem.set(packet,12288);
  }
  p += n;
  const size = src.readUInt32LE(p+8);
  mem.fill(0xa5,16384,24576);
  assert.equal(x.scene_frame(state,wire,output),size);
  assert.ok(src.subarray(p,p+size).equals(mem.subarray(16384,16384+size)),"different frame "+i);
  assert.equal(mem[16384+size],0xa5);
  assert.equal(x.scene_frame(state,wire,output),0,"duplicate ID");
  p += size;
}
// Run the Kuda producer and decoder in the full freestanding module, then
// send the same native packets through the shipped scene_frame entry alone.
const producer = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
for (const mod of [producer,x]) {
  const base = mod.memory.grow(49)*65536, input = base+65536, output = input+1048576;
  const bytes = new Uint8Array(mod.memory.buffer);
  let cursor = p;
  for (let i=0;i<8;i++) {
    const n = src.readUInt32LE(cursor+40), size = src.readUInt32LE(cursor+n+8);
    const packet = src.subarray(cursor,cursor+n), out = slice(output,2097152);
    if (mod===producer) {
      assert.equal(mod.capacity_frame(slice(base,4096),slice(input,1048576),out,i),size,"capacity case "+i);
      assert.ok(packet.equals(bytes.subarray(input,input+n)),"different snapshot or delta "+i);
    } else {
      bytes.set(packet,input);
      assert.equal(mod.scene_frame(slice(base,4096),slice(input,n),out),size,"bundle case "+i);
    }
    cursor += n;
    assert.ok(src.subarray(cursor,cursor+size).equals(bytes.subarray(output,output+size)),"different large frame "+i);
    cursor += size;
  }
  assert.equal(cursor,src.length);
}
`

type sceneDevice struct {
	gfx3d.ReplayCommandEncoder
	gfx3d.ReplayRenderPass
	t                                      *testing.T
	live, submits, indexed, direct, groups int
	delta                                  []byte
	rows, sizes                            []uint32
	offset                                 uint32
}

type sceneObject struct{ device *sceneDevice }

func (o *sceneObject) Destroy()                              { o.device.live--; o.device = nil }
func (d *sceneDevice) create() (gfx3d.ReplayResource, error) { d.live++; return &sceneObject{d}, nil }
func (d *sceneDevice) CreateBuffer(size, usage uint32) (gfx3d.ReplayResource, error) {
	if usage&gfx3d.GpuUsageVertex != 0 {
		d.sizes = append(d.sizes, size)
	}
	return d.create()
}
func (d *sceneDevice) CreateTexture(uint32, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.create()
}
func (d *sceneDevice) CreateTextureView(gfx3d.ReplayResource, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.create()
}
func (d *sceneDevice) CreateSampler(uint32, uint32, uint32, uint32, uint32, uint32, uint32, uint32) (gfx3d.ReplayResource, error) {
	return d.create()
}
func (d *sceneDevice) AcquireSurfaceView() (gfx3d.ReplayResource, error)       { return d.create() }
func (d *sceneDevice) CreateShaderModule([]byte) (gfx3d.ReplayResource, error) { return d.create() }
func (d *sceneDevice) CreatePipeline(gfx3d.ReplayResource, gfx3d.PipelineDescriptor) (gfx3d.ReplayResource, error) {
	return d.create()
}
func (d *sceneDevice) CreateBindGroup(_ gfx3d.ReplayResource, _ uint32, b []gfx3d.ReplayBinding) (gfx3d.ReplayResource, error) {
	if len(b) != 3 || !b[0].Dynamic || b[1].Kind != gfx3d.GpuBindingView || b[2].Kind != gfx3d.GpuBindingSampler {
		d.t.Fatal("bindings")
	}
	d.groups++
	return d.create()
}
func (d *sceneDevice) Queue() gfx3d.ReplayQueue { return d }
func (d *sceneDevice) WriteBuffer(_ gfx3d.ReplayResource, offset uint32, b []byte) error {
	if offset == 80 || d.rows != nil && offset != 0 {
		d.offset = offset
		d.delta = bytes.Clone(b)
	}
	return nil
}
func (d *sceneDevice) WriteTextureLevelLayer(gfx3d.ReplayResource, uint32, uint32, uint32, uint32, uint32, uint32, []byte) error {
	return nil
}
func (d *sceneDevice) Submit(gfx3d.ReplayCommandEncoder) error                   { d.submits++; return nil }
func (d *sceneDevice) CreateCommandEncoder() (gfx3d.ReplayCommandEncoder, error) { return d, nil }
func (d *sceneDevice) BeginRenderPass([]gfx3d.ReplayColor, *gfx3d.ReplayDepth, uint32) (gfx3d.ReplayRenderPass, error) {
	return d, nil
}
func (d *sceneDevice) SetPipeline(gfx3d.ReplayResource) error { return nil }
func (d *sceneDevice) SetBindGroupDynamic(_ uint32, _ gfx3d.ReplayResource, offsets []uint32) error {
	slot := (d.indexed + d.direct) % 2
	if d.rows != nil {
		slot = d.indexed
	}
	if len(offsets) != 1 || offsets[0] != uint32(slot)*256 {
		d.t.Fatal("offsets", offsets)
	}
	return nil
}
func (d *sceneDevice) SetVertexBufferRange(uint32, gfx3d.ReplayResource, uint32, uint32) error {
	return nil
}
func (d *sceneDevice) SetIndexBufferRange(gfx3d.ReplayResource, uint32, uint32, uint32) error {
	return nil
}
func (d *sceneDevice) DrawIndexed(n, count, _ uint32, _ int32, _ uint32) error {
	want := uint32(2)
	if d.rows != nil {
		want = d.rows[d.indexed]
	}
	if n != 3 || count != want {
		d.t.Fatal("indexed draw")
	}
	d.indexed++
	return nil
}
func (d *sceneDevice) Draw(n, count, _, _ uint32) error {
	if n != 3 || count != 1 {
		d.t.Fatal("direct draw")
	}
	d.direct++
	return nil
}
func (d *sceneDevice) End() error { return nil }
