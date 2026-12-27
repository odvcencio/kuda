package x_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/std/gfx3d"
)

// Reconstruct the approved graph independently of the encoded frame.
func meshProfile(t *testing.T, shader []byte) *gfx3d.GraphManifest {
	t.Helper()
	g := gfx3d.NewFrameGraph("scene3d-mesh")
	if err := g.AddPass(gfx3d.PassDesc{Name: "scene", Kind: gfx3d.PassRender}); err != nil {
		t.Fatal(err)
	}
	cg, err := g.Compile(false)
	if err != nil {
		t.Fatal(err)
	}
	opts := gfx3d.ManifestOptions{Shaders: []gfx3d.ApprovedShaderArtifact{{ID: 1, SHA256: sha256.Sum256(shader)}}}
	for _, id := range []uint32{320, 336, 576, 592} {
		stride := id & 255
		instances := gfx3d.WebGPUVertexLayout{Instance: true}
		for i := uint32(0); i < stride; i += 16 {
			instances.Attributes = append(instances.Attributes, gfx3d.WebGPUVertexAttribute{Location: 3 + i/16, Offset: i, Format: "float32x4"})
		}
		state := &gfx3d.WebGPUState{
			VertexBuffers: []gfx3d.WebGPUVertexLayout{
				{Attributes: []gfx3d.WebGPUVertexAttribute{
					{Location: 0, Format: "float32x3"},
					{Location: 1, Offset: 12, Format: "float32x3"},
					{Location: 2, Offset: 24, Format: "float32x2"},
				}},
				instances,
			},
			BindGroups: [][]gfx3d.WebGPUBinding{{
				{Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUVertex, Dynamic: true},
				{Binding: 1, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment},
				{Binding: 2, Kind: gfx3d.GpuBindingSampler, Visibility: gfx3d.WebGPUFragment},
			}},
			DepthCompare: gfx3d.CompareLess, DepthWrite: id < 512,
		}
		if !state.DepthWrite {
			state.Blend = []string{"alpha"}
		}
		opts.Pipelines = append(opts.Pipelines, gfx3d.PipelineDescriptor{
			ID: id, VertexEntry: fmt.Sprint("vs", stride), FragmentEntry: "fs", SampleCount: 1,
			VertexStrides: []uint32{32, stride}, ColorFormats: []uint32{gfx3d.GpuFormatBGRA8},
			DepthFormat: gfx3d.GpuFormatDepth24Plus, MinBindingSizes: []gfx3d.BindingSize{{Size: 240}}, WebGPU: state,
		})
	}
	m, err := cg.BuildManifest(opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSceneMeshInterop(t *testing.T) {
	compile := func(target ir.Target) *ir.Module {
		t.Helper()
		m, _, err := pkg.CompileProject("testdata/scene3d_mesh", pkg.Options{Target: target, DisableCache: true})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	bundle, err := js.EmitScene3DBrowserBundle(compile(ir.TargetWasm32), "mesh")
	if err != nil {
		t.Fatal(err)
	}
	c, err := c23.Emit(compile(ir.TargetC23), c23.Options{EnableDCE: true})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("native FTLC ELF execution needs Linux amd64")
	}
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "mesh")
	if err := os.WriteFile(bin+".c", []byte(c.Source+meshServer), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-static", bin+".c", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("mesh server: %v\n%s", err, out)
	}
	raw, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	var packets [][]byte
	for _, size := range []int{1284, 144, 1284, 144, 1280, 144, 1280, 144} {
		if len(raw) < size || int(le.Uint32(raw[40:])) != size || le.Uint32(raw[4:]) != 2 {
			t.Fatalf("expected %d bytes of KSCN v2, %d available", size, len(raw))
		}
		packets = append(packets, raw[:size])
		raw = raw[size:]
	}
	if len(raw) != 0 {
		t.Fatal("trailing packet data")
	}
	cases := meshCases(packets)
	cases = append(cases, meshDrawCountCases(t, bin, packets)...)
	var wire, trace []byte
	for _, tc := range cases {
		wire = le.AppendUint32(wire, uint32(len(tc.packet)))
		wire = le.AppendUint32(wire, tc.capacity)
		wire = append(wire, tc.packet...)
	}
	cmd := exec.Command(bin, "replay")
	cmd.Stdin = bytes.NewReader(wire)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var frames, countFrames [][]byte
	for _, tc := range cases {
		if len(out) < 4 {
			t.Fatalf("%s: missing result", tc.name)
		}
		size := int(le.Uint32(out))
		out = out[4:]
		if (size != 0) != tc.valid || size > len(out) || size > int(tc.capacity) {
			t.Fatalf("%s: got %d frame bytes, valid=%t", tc.name, size, tc.valid)
		}
		trace = le.AppendUint32(trace, uint32(len(tc.packet)))
		trace = le.AppendUint32(trace, tc.capacity)
		trace = le.AppendUint32(trace, uint32(size))
		trace = append(trace, tc.packet...)
		trace = append(trace, out[:size]...)
		if tc.valid && le.Uint32(tc.packet[16:]) >= countEpoch {
			countFrames = append(countFrames, out[:size])
		} else if tc.valid {
			frames = append(frames, out[:size])
		}
		out = out[size:]
	}
	checkMeshDrawCounts(t, frames[0], countFrames)
	if len(out) != 0 {
		t.Fatal("extra native frame data")
	}
	checkMeshFrames(t, dir, frames[:4])
	checkMeshAssets(t, frames)
	t.Run("browser", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip(err)
		}
		if err := bundle.WriteDir(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin+".trace", trace, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, "--input-type=module")
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(bytes.Join([][]byte{bundle.JS, []byte(meshBrowser), []byte(meshCountBrowser)}, []byte("\n")))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mesh browser: %v\n%s", err, out)
		}
	})
}

type meshCase struct {
	name     string
	packet   []byte
	capacity uint32
	valid    bool
}

func meshCases(packets [][]byte) []meshCase {
	const capacity = 16384
	var cases []meshCase
	bad := func(name string, packet []byte, at int, value uint32) {
		b := bytes.Clone(packet)
		binary.LittleEndian.PutUint32(b[at:], value)
		clear(b[44:48])
		binary.LittleEndian.PutUint32(b[44:], crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
		cases = append(cases, meshCase{name, b, capacity, false})
	}
	setup, delta, reset, next := packets[0], packets[1], packets[2], packets[3]
	const surface = 48 + 132 + 3*116 + 160 + 64 + 64
	const first = surface + 16 + 8
	const second = first + 16 + 96 + 8
	bad("wrong profile", setup, 4, 1)
	bad("zero extent", setup, surface, 0)
	bad("huge canvas", setup, surface+4, 4097)
	bad("huge atlas", setup, surface+8, ^uint32(0))
	bad("truncated atlas", setup, surface+12, 4096)
	bad("wrong object", setup, first, 3)
	bad("huge vertices", setup, first+4, ^uint32(0))
	bad("huge indices", setup, first+8, ^uint32(0))
	bad("invalid index format", setup, first+12, 2)
	bad("not triangles", setup, first+8, 2)
	bad("infinite normal", setup, first+16+12, 0x7f800000)
	bad("NaN uv", setup, first+16+24, 0x7fc00000)
	bad("uint16 index", setup, second-8, 3)
	bad("nonzero index padding", setup, second-4, 0x10002)
	bad("uint32 index", setup, second+16+128, ^uint32(0))
	cases = append(cases, meshCase{"setup", setup, capacity, true}, meshCase{"duplicate", setup, capacity, false})
	bad("resize via delta", delta, 52, 2)
	bad("stride change", delta, 60, 0)
	bad("new epoch without full setup", delta, 16, 2)
	bad("static data mid-epoch", reset, 16, 1)
	bad("bad replacement", reset, second+16+128, 4)
	cases = append(cases, meshCase{"short replacement", reset, 1024, false},
		meshCase{"old epoch still live", delta, capacity, true}, meshCase{"reset", reset, capacity, true})
	bad("stale epoch", next, 16, 1)
	cases = append(cases, meshCase{"new delta", next, capacity, true})
	bad("asset zero ID", packets[4], surface+16, 0)
	bad("asset empty width", packets[4], surface+8, 0x80000000)
	bad("asset width exceeds limit", packets[4], surface+8, 0x80001001)
	bad("asset height exceeds limit", packets[4], surface+12, 4097)
	bad("asset invalid mesh", packets[4], surface+20+4, 0)
	for _, packet := range packets[4:] {
		cases = append(cases, meshCase{"asset", packet, capacity, true})
	}
	return cases
}

func checkMeshFrames(t *testing.T, dir string, frames [][]byte) {
	t.Helper()
	frame := frames[0]
	le := binary.LittleEndian
	start, n := le.Uint32(frame[112:]), le.Uint32(frame[116:])
	shader := frame[start : start+n]
	if naga, err := exec.LookPath("naga"); err == nil {
		path := filepath.Join(dir, "mesh.wgsl")
		if err := os.WriteFile(path, shader, 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(naga, path).CombinedOutput(); err != nil {
			t.Fatalf("mesh WGSL: %v\n%s", err, out)
		}
	}
	m := meshProfile(t, shader)
	if !bytes.Equal(m.Digest[:], frame[64:96]) {
		t.Fatalf("mesh profile digest mismatch, want %x", m.Digest)
	}
	device := &meshDevice{sceneDevice{t: t}}
	player := gfx3d.NewWGPUPlayer(device, device, m, gfx3d.DefaultDeviceLimits(), gfx3d.ReplayCapabilities{SurfaceWidth: 1024, SurfaceHeight: 1024, SurfaceFormat: gfx3d.GpuFormatBGRA8})
	for i, f := range frames {
		receipt, err := player.Replay(f)
		if err != nil || receipt.Draws != 3 || device.indexed != 3*(i+1) || device.live != 24 {
			t.Fatalf("frame %d: %+v, live=%d, draws=%d, error=%v", i, receipt, device.live, device.indexed, err)
		}
		if i%2 == 1 && (receipt.UploadedBytes != 80 || len(device.delta) != 80) {
			t.Fatalf("expected only the changed instance: %+v", receipt)
		}
		t.Logf("mesh frame %d: %d KGPU bytes, %d upload bytes", i, len(f), receipt.UploadedBytes)
	}
	player.Close()
	if device.live != 0 {
		t.Fatal("mesh resources not retired", device.live)
	}
}

type meshDevice struct{ sceneDevice }

func (d *meshDevice) CreateCommandEncoder() (gfx3d.ReplayCommandEncoder, error) { return d, nil }
func (d *meshDevice) BeginRenderPass(_ []gfx3d.ReplayColor, depth *gfx3d.ReplayDepth, samples uint32) (gfx3d.ReplayRenderPass, error) {
	if depth == nil || depth.Aspects != 1 || depth.DepthClear != 1 || samples != 1 {
		d.t.Fatal("mesh depth", depth)
	}
	return d, nil
}
func (d *meshDevice) SetBindGroupDynamic(_ uint32, _ gfx3d.ReplayResource, offsets []uint32) error {
	if len(offsets) != 1 || offsets[0] != []uint32{256, 512, 0}[d.indexed%3] {
		d.t.Fatal("opaque before translucent", offsets)
	}
	return nil
}
func (d *meshDevice) DrawIndexed(n, count, _ uint32, _ int32, _ uint32) error {
	if n != []uint32{6, 6, 3}[d.indexed%3] || count != []uint32{1, 1, 2}[d.indexed%3] {
		d.t.Fatal("mesh draw", n, count)
	}
	d.indexed++
	return nil
}

// The native harness only transports the fixture's packets and results.
const meshServer = `
#include <unistd.h>
int main(int argc, char **argv) {
    uint8_t state[4096] = {0}, packet[2048], frame[16384];
    if (argc == 1) {
        kd_slice_mut_u8 buffer = {packet,sizeof packet};
        if (mesh_asset_packet(buffer,1,1,0,4096,1) || mesh_asset_packet(buffer,1,1,2048,4097,1)
            || mesh_asset_packet(buffer,1,1,2048,4096,0)) return 4;
        for (unsigned i=0; i<8; i++) {
            size_t n = i>=4 && i%2==0 ? mesh_asset_packet(buffer,i+1,i/2+1,2048,4096,i+21)
                                     : mesh_packet(buffer,i+1,i/2+1,i%2==0);
            if (!n || write(1,packet,n) != n) return 1;
        }
        return 0;
    }
    if (argv[1][0]=='c') {
        kd_slice_mut_u8 b = {packet,56};
        if (mesh_count_packet(b,102,10,0,1) || mesh_count_packet(b,102,10,4,0) ||
            mesh_count_packet(b,102,10,1,16380) || !mesh_count_packet(b,102,10,1,16379) ||
            mesh_count_packet((kd_slice_mut_u8){packet,55},102,10,1,1)) return 4;
        size_t n = mesh_count_packet(b,102,10,1,1);
        return n != 56 || write(1,packet,n) != n;
    }
    uint32_t n, size;
    while (read(0,&n,4) == 4) {
        if (n > sizeof packet || read(0,&size,4) != 4 || size > sizeof frame) return 2;
        for (unsigned p=0; p<n;) {
            int got = read(0,packet+p,n-p);
            if (got <= 0) return 2;
            p += got;
        }
        uint32_t len = scene_frame((kd_slice_mut_u8){state,sizeof state},(kd_slice_u8){packet,n},(kd_slice_mut_u8){frame,size});
        if (write(1,&len,4) != 4 || write(1,frame,len) != len) return 3;
    }
    return 0;
}
`

const meshBrowser = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
const wasm = readFileSync("mesh.wasm"), trace = readFileSync("mesh.trace");
const {instance:{exports:x}} = await WebAssembly.instantiate(wasm);
const countPackets = [];
const slice = (p,n) => BigInt(p)|(BigInt(n)<<32n);
const base = x.memory.grow(1)*65536, input = base+4096, output = base+8192;
const bytes = new Uint8Array(x.memory.buffer), packets = [], expected = [], encoded = [];
for (let p=0; p<trace.length;) {
  const size = trace.readUInt32LE(p), capacity = trace.readUInt32LE(p+4), n = trace.readUInt32LE(p+8);
  const packet = trace.subarray(p+12,p+12+size);
  bytes.set(packet,input);
  bytes.fill(0xa5,output,output+capacity+1);
  assert.equal(x.scene_frame(slice(base,4096),slice(input,size),slice(output,capacity)),n,"case at "+p);
  assert.equal(bytes[output+capacity],0xa5,"out of bounds");
  p += 12+size;
  if (n) {
    assert.ok(trace.subarray(p,p+n).equals(bytes.subarray(output,output+n)),"frame at "+p);
    if (packet.readUInt32LE(16) >= 10) {
      countPackets.push([packet,n]);
      p += n;
      continue;
    }
    packets.push(packet);
    encoded.push(trace.subarray(p,p+n));
    expected.push(n);
  }
  p += n;
}
assert.equal(packets.length,8);
assert.ok(expected[4]<expected[0] && expected[4]===expected[6]);
assert.equal(expected[5],expected[1]);

// Exercise the shipped loader, pipeline builder and WebGPU replay path.
const layouts=[], writes=[], draws=[], destroyed=[];
let active, group, vertex, instances, index, texture, submits=0;
let materialAlpha, instanceAlpha, triangle, secondX;
const pass = {
  setPipeline(p){active=p;},
  setBindGroup(slot,bg,dynamic){assert.equal(slot,0);group=dynamic[0];},
  setVertexBuffer(slot,b,off,n){
    assert.equal(off,0); assert.equal(n,b.size);
    if(slot===0) vertex=b; else {assert.equal(slot,1); instances=b;}
  },
  setIndexBuffer(b,fmt,off,n){
    assert.equal(off,0); assert.equal(b.size,(n+3)&~3);
    index=[fmt,n];
  },
  drawIndexed(n,count,first,baseVertex,instance){
    assert.deepEqual([first,baseVertex,instance],[0,0,0]);
    draws.push([group,vertex.size,instances.size,...index,n,count,active.vertex.entryPoint,active.depthStencil.depthWriteEnabled]);
  },
  end(){}
};
const device = {
  createShaderModule({code}){
    assert.match(code,/textureSample\(tex,samp,v\.uv\)/);
    assert.match(code,/t\*u\.color/);
    return {code};
  },
  createBuffer(d){return {...d,destroy(){destroyed.push(this);}};},
  createTexture(d){return {...d,createView(){return {format:d.format,size:d.size};},destroy(){destroyed.push(this);}};},
  createSampler(){return {};},
  createBindGroupLayout(d){return d;},
  createPipelineLayout(d){return d;},
  createBindGroup(d){return d;},
  createRenderPipeline(d){
    const [v,i]=d.vertex.buffers, [target]=d.fragment.targets;
    assert.equal(d.vertex.buffers.length,2);
    assert.equal(v.arrayStride,32); assert.equal(v.stepMode,"vertex");
    assert.deepEqual(v.attributes.map(a=>[a.shaderLocation,a.offset,a.format]),[[0,0,"float32x3"],[1,12,"float32x3"],[2,24,"float32x2"]]);
    assert.equal(i.stepMode,"instance");
    assert.equal(i.arrayStride/16,i.attributes.length);
    i.attributes.forEach((a,j)=>assert.deepEqual(a,{shaderLocation:3+j,offset:j*16,format:"float32x4"}));
    const z=d.depthStencil;
    assert.equal(z.format,"depth24plus");assert.equal(z.depthCompare,"less");
    assert.equal(target.format,"bgra8unorm");
    if(z.depthWriteEnabled) assert.equal(target.blend,undefined);
    else assert.deepEqual(target.blend,{
      color:{srcFactor:"src-alpha",dstFactor:"one-minus-src-alpha"},
      alpha:{srcFactor:"one",dstFactor:"one-minus-src-alpha"}});
    layouts.push([i.arrayStride,z.depthWriteEnabled]);
    return {...d,getBindGroupLayout(){return d.layout.bindGroupLayouts[0];}};
  },
  createCommandEncoder(){
    return {finish(){return {};},beginRenderPass({depthStencilAttachment:z}){
      assert.equal(z.view.format,"depth24plus");assert.deepEqual(z.view.size,[1024,1024,1]);
      assert.equal(z.depthClearValue,1);assert.equal(z.depthLoadOp,"clear");
      return pass;
    }};
  },
  queue:{
    writeBuffer(buf,off,data){
      writes.push([buf.size,off,data.length]);
      const view = new DataView(data.buffer,data.byteOffset,data.length);
      const f = p=>view.getFloat32(p,true);
      if(buf.usage===72 && off===208) materialAlpha=f(12);
      if(buf.usage===40 && buf.size===160) {
        instanceAlpha=f(80-off+76);
        secondX=f(80-off+48);
      }
      if(buf.usage===40 && buf.size===96) triangle=[f(0),f(4),f(20),f(24),f(28),f(64),f(68)];
      if(buf.usage===24 && buf.size===8) assert.deepEqual([...data],[0,0,1,0,2,0,0,0]);
    },
    writeTexture(dst,data,layout,size){
      assert.equal(dst.texture.format,"rgba8unorm");
      assert.equal(layout.bytesPerRow,8);assert.deepEqual(size,[2,1,1]);
      texture=[...data];
    },
    submit(){submits++;}
  }
};
const gpuContext={getCurrentTexture(){return {createView(){return {};}};}};
const scene=await createScene({wasm,gpuDevice:device,gpuContext,onGPUError:e=>{throw e;}});
for(let i=0;i<4;i++){
  draws.length=writes.length=layouts.length=0;
  assert.equal(await scene.frame(i<2 ? undefined : packets[i]),expected[i]);
  assert.deepEqual(triangle,[-1,-1,1,0.25,0.5,0,1]);
  assert.equal(materialAlpha*instanceAlpha,0.25);
  assert.equal(secondX,i%2 ? 0.5 : 0);
  assert.deepEqual(draws,[
    [256,128,64,"uint32",24,6,1,"vs64",true],
    [512,128,64,"uint16",12,6,1,"vs64",true],
    [0,96,160,"uint16",6,3,2,"vs80",false]
  ]);
  if(i%2) {
    assert.deepEqual(writes,[[160,80,80]]);
    assert.equal(layouts.length,0);
  } else {
    assert.deepEqual(layouts,[[64,true],[80,true],[64,false],[80,false]]);
    assert.deepEqual(texture,[255,255,255,255,128,128,128,255]);
  }
}
scene.close();
assert.equal(submits,4);
assert.equal(destroyed.length,24);assert.equal(new Set(destroyed).size,24);

// The asset is deliberately a view of a larger host allocation. Only the
// selected 32 MiB may reach the queue, with no staging in WASM memory.
const backing = new Uint8Array(32*1024*1024+18), rgba = backing.subarray(9,-9);
rgba[0]=17; rgba[rgba.length-1]=93;
const asset = {id:25,width:2048,height:4096,rgba}, replacement = {...asset,id:27};
const uploads=[], errors=[];
let lose, devicesClosed=0;
const recording = () => ({...device,
  destroy(){ devicesClosed++; },
  lost:new Promise(resolve=>{lose=resolve;}),
  queue:{...device.queue,writeTexture(dst,data,layout,size){
    assert.equal(dst.texture.format,"rgba8unorm");
    assert.deepEqual(dst.texture.size,[2048,4096,1]);
    assert.deepEqual(size,[2048,4096,1]);
    assert.deepEqual(layout,{bytesPerRow:8192,rowsPerImage:4096});
    assert.equal(data,rgba);
    assert.equal(data.byteOffset,9);
    assert.equal(data.byteLength,32*1024*1024);
    assert.deepEqual([data[0],data.at(-1)],[17,93]);
    uploads.push(dst.texture);
  }}
});
const open = () => createScene({wasm,gpuDevice:recording(),gpuContext,onGPUError:e=>errors.push(e)});
const adapter = {requestDevice:async()=>recording()};
Object.defineProperty(globalThis,"navigator",{configurable:true,value:{gpu:{requestAdapter:async()=>adapter}}});
const retained = await createScene({wasm,gpuContext,onGPUError:e=>errors.push(e)});
const memorySize = retained.memory.buffer.byteLength;
const reject = (packet,a) => assert.rejects(retained.frame(packet,a),/KGPU replay failed/);
await reject(packets[0],asset);
for(const bad of [undefined,{...asset,id:0},{...asset,id:27},{...asset,width:4096,height:2048},
                  {...asset,rgba:rgba.subarray(1)},{...asset,rgba:backing},{...asset,rgba:null}]) {
  await reject(packets[4],bad);
}
assert.equal(uploads.length,0);
assert.equal(submits,4);
assert.equal(await retained.frame(packets[4],asset),expected[4]);
assert.equal(uploads.length,1);
await reject(packets[6],asset);
await reject(packets[5],asset);
assert.ok(!destroyed.includes(uploads[0]));
writes.length=0;
assert.equal(await retained.frame(packets[5]),expected[5]);
assert.deepEqual(writes,[[160,80,80]]);
assert.equal(uploads.length,1);
assert.equal(await retained.frame(packets[6],replacement),expected[6]);
assert.equal(uploads.length,2);
assert.ok(destroyed.includes(uploads[0]));
assert.equal(retained.memory.buffer.byteLength,memorySize);
lose("lost");
await Promise.resolve();
assert.deepEqual(errors,["lost"]);
assert.ok(destroyed.includes(uploads[1]));
await reject(packets[7]);
retained.close();
assert.equal(devicesClosed,1);

// Device loss requires a new player and a full snapshot. Existing pixels
// may be borrowed again without shipping them over either packet stream.
const recovered = await open();
assert.equal(await recovered.frame(packets[6],replacement),expected[6]);
assert.equal(await recovered.frame(packets[7]),expected[7]);
assert.equal(uploads.length,3);
recovered.close();
assert.equal(devicesClosed,1); // The caller owns the replacement device.
assert.ok(destroyed.includes(uploads[2]));
assert.equal(new Set(destroyed).size,destroyed.length);

// Exercise the raw player with recomputed CRCs and no previous epoch.
const player=createGPUPlayer({gpuDevice:recording(),gpuContext,onGPUError:e=>errors.push(e)});
const snapshot=Uint8Array.from(encoded[4]), header=new DataView(snapshot.buffer);
header.setUint32(12,1,true);
const corrupt = (offset,value) => {
  const bad=snapshot.slice(), dv=new DataView(bad.buffer);
  dv.setUint32(offset,value,true);
  dv.setUint32(56,gpuCRC32C(bad),true);
  assert.equal(player.replayWithTextureAsset(bad,asset),-22);
};
corrupt(64,0);
for(let p=96;p<96+header.getUint32(36,true);p+=header.getUint32(p+4,true)){
  const op=header.getUint32(p,true);
  if(op===21 && header.getUint32(p+24,true)===1) corrupt(p+12,1024);
  if(op===53) {
    corrupt(p+12,0);
    corrupt(p+16,0xffffffff);
    corrupt(p+20,0);
  }
}
assert.equal(uploads.length,3);
header.setUint32(56,gpuCRC32C(snapshot),true);
assert.equal(player.replayWithTextureAsset(snapshot,asset),snapshot.length);
player.close();
assert.equal(uploads.length,4);
assert.equal(devicesClosed,1);
assert.ok(destroyed.includes(uploads[3]));
`
