package js_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/std/gfx3d"
)

func gpuV2Frame(t *testing.T) []byte {
	t.Helper()
	m, err := (&gfx3d.CompiledGraph{}).BuildManifest(gfx3d.ManifestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	const handle = 1<<16 | 1
	var e gfx3d.GPUCommandEncoderV2
	e.Record(gfx3d.GpuResBuffer, handle, 16, gfx3d.GpuUsageCopyDst)
	e.Record(gfx3d.GpuOpWriteBuffer, handle, 0, e.BulkWords(42), 4)
	e.Record(gfx3d.GpuOpSubmit)
	frame, err := e.Finalize(m, 1, 1, gfx3d.GpuFrameCapture)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, m, gfx3d.DefaultDeviceLimits()); err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestGPUV2ConstantsMatchGfx3d(t *testing.T) {
	frame := gpuV2Frame(t)
	for _, c := range []struct {
		name      string
		got, want uint32
	}{
		{"GpuStreamV1", js.GpuStreamV1, gfx3d.GpuStreamV1},
		{"GpuStreamV2", js.GpuStreamV2, gfx3d.GpuStreamV2},
		{"GpuCtlNegotiateABI", js.GpuCtlNegotiateABI, gfx3d.GpuCtlNegotiateABI},
		{"GpuCtlSubmitFrame", js.GpuCtlSubmitFrame, gfx3d.GpuCtlSubmitFrame},
		{"GpuCtlResetEpoch", js.GpuCtlResetEpoch, gfx3d.GpuCtlResetEpoch},
		{"GpuMagicV2", js.GpuMagicV2, binary.LittleEndian.Uint32(frame)},
		{"GpuHeaderBytesV2", js.GpuHeaderBytesV2, uint32(binary.LittleEndian.Uint16(frame[6:]))},
		{"GpuResBuffer", js.GpuResBuffer, gfx3d.GpuResBuffer},
		{"GpuResShader", js.GpuResShader, gfx3d.GpuResShader},
		{"GpuResPipeline", js.GpuResPipeline, gfx3d.GpuResPipeline},
		{"GpuResBindGroup", js.GpuResBindGroup, gfx3d.GpuResBindGroup},
		{"GpuResTextureView", js.GpuResTextureView, gfx3d.GpuResTextureView},
		{"GpuResTexture", js.GpuResTexture, gfx3d.GpuResTexture},
		{"GpuResSampler", js.GpuResSampler, gfx3d.GpuResSampler},
		{"GpuResRelease", js.GpuResRelease, gfx3d.GpuResRelease},
		{"GpuResSurfaceView", js.GpuResSurfaceView, gfx3d.GpuResSurfaceView},
		{"GpuOpBeginRenderPass", js.GpuOpBeginRenderPass, gfx3d.GpuOpBeginRenderPass},
		{"GpuOpSetPipeline", js.GpuOpSetPipeline, gfx3d.GpuOpSetPipeline},
		{"GpuOpSetBindGroup", js.GpuOpSetBindGroup, gfx3d.GpuOpSetBindGroup},
		{"GpuOpSetVertexBuffer", js.GpuOpSetVertexBuffer, gfx3d.GpuOpSetVertexBuffer},
		{"GpuOpDraw", js.GpuOpDraw, gfx3d.GpuOpDraw},
		{"GpuOpEndPass", js.GpuOpEndPass, gfx3d.GpuOpEndPass},
		{"GpuOpBeginComputePass", js.GpuOpBeginComputePass, gfx3d.GpuOpBeginComputePass},
		{"GpuOpDispatch", js.GpuOpDispatch, gfx3d.GpuOpDispatch},
		{"GpuOpSubmit", js.GpuOpSubmit, gfx3d.GpuOpSubmit},
		{"GpuOpSetIndexBuffer", js.GpuOpSetIndexBuffer, gfx3d.GpuOpSetIndexBuffer},
		{"GpuOpDrawIndexed", js.GpuOpDrawIndexed, gfx3d.GpuOpDrawIndexed},
		{"GpuOpDrawIndirect", js.GpuOpDrawIndirect, gfx3d.GpuOpDrawIndirect},
		{"GpuOpDrawIndexedIndirect", js.GpuOpDrawIndexedIndirect, gfx3d.GpuOpDrawIndexedIndirect},
		{"GpuOpSetViewport", js.GpuOpSetViewport, gfx3d.GpuOpSetViewport},
		{"GpuOpSetScissor", js.GpuOpSetScissor, gfx3d.GpuOpSetScissor},
		{"GpuOpDispatchIndirect", js.GpuOpDispatchIndirect, gfx3d.GpuOpDispatchIndirect},
		{"GpuOpWriteBuffer", js.GpuOpWriteBuffer, gfx3d.GpuOpWriteBuffer},
		{"GpuOpWriteTexture", js.GpuOpWriteTexture, gfx3d.GpuOpWriteTexture},
		{"GpuOpBarrier", js.GpuOpBarrier, gfx3d.GpuOpBarrier},
		{"GpuOpCopyTextureToBuffer", js.GpuOpCopyTextureToBuffer, gfx3d.GpuOpCopyTextureToBuffer},
		{"GpuOpSetStencilReference", js.GpuOpSetStencilReference, gfx3d.GpuOpSetStencilReference},
		{"GpuOpWriteTextureAsset", js.GpuOpWriteTextureAsset, gfx3d.GpuOpWriteTextureAsset},
	} {
		if c.got != c.want {
			t.Errorf("%s = %#x, gfx3d = %#x", c.name, c.got, c.want)
		}
	}
}

func TestGPUV2BridgeNodeDispatchAndValidation(t *testing.T) {
	frame := gpuV2Frame(t)
	// Give each invalid field a valid checksum so CRC rejection cannot mask a missing check.
	bad := map[string][]byte{"truncated": frame[:80], "v1": {38, 0, 0, 0}}
	checksum := func(b []byte) {
		clear(b[56:60])
		binary.LittleEndian.PutUint32(b[56:], crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
	}
	for name, offset := range map[string]int{
		"magic": 0, "version": 4, "headerBytes": 6, "frameBytes": 8, "flags": 12,
		"commandOffset": 32, "commandBytes": 36, "bulkOffset": 40, "bulkBytes": 44,
		"reserved": 60, "crc": 56, "payload": len(frame) - 1,
	} {
		b := bytes.Clone(frame)
		b[offset] ^= 0x80
		if name != "crc" && name != "payload" {
			checksum(b)
		}
		bad[name] = b
	}
	unaligned := bytes.Clone(frame[:len(frame)-1])
	binary.LittleEndian.PutUint32(unaligned[8:], uint32(len(unaligned)))
	unaligned[44]--
	checksum(unaligned)
	bad["unaligned"] = unaligned
	fixture, err := json.Marshal(map[string]any{"frame": frame, "hash": fmt.Sprintf("%x", sha256.Sum256(frame)), "bad": bad})
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		paths, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(paths) > 0 {
			node = paths[len(paths)-1]
		}
	}
	for _, minify := range []bool{false, true} {
		t.Run(fmt.Sprintf("minify=%t", minify), func(t *testing.T) {
			src, err := js.EmitCapBridge(nil, minify)
			if err != nil {
				t.Fatal(err)
			}
			audit, err := attest.AuditJS(string(src))
			if err != nil {
				t.Fatal(err)
			}
			if !audit.OK {
				t.Fatal(audit.Findings)
			}
			if node == "" {
				t.Skip("Node unavailable")
			}
			cmd := exec.Command(node, "--input-type=module")
			cmd.Stdin = bytes.NewReader(bytes.Join([][]byte{src, []byte("const fixture = "), fixture, []byte(";"), []byte(gpuV2Script)}, []byte("\n")))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Node: %v\n%s", err, out)
			}
		})
	}
}

const gpuV2Script = `
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
const memory = new WebAssembly.Memory({initial:1});
const frame = Buffer.from(fixture.frame,"base64");
function open(p9, path, mode=1) {
  const bytes = new TextEncoder().encode(path);
  new Uint8Array(memory.buffer).set(bytes);
  return p9.open(0, bytes.length, mode);
}
const events = [];
const gpuDevice = {
  createBuffer(desc) {
    assert.deepEqual(desc,{size:16,usage:8});
    return {destroy() { events.push("destroy"); }};
  },
  createCommandEncoder() {
    events.push("encoder");
    return {
      beginComputePass() {
        events.push("begin");
        return {
          dispatchWorkgroups(...args) { events.push(args); },
          end() { events.push("end"); }
        };
      },
      finish() { return "finished"; }
    };
  },
  queue: { submit(list) { events.push(list); } }
};
let calls = 0, epoch;
let ptr = 513;
const gpuPlayer = {
  replay(view, meta) {
    calls++;
    assert.ok(view instanceof Uint8Array);
    assert.equal(view.buffer, memory.buffer);
    assert.equal(view.byteOffset, ptr);
    assert.equal(view.byteLength, frame.length);
    assert.equal(meta.memory, memory);
    assert.equal(meta.ptr, ptr);
    assert.equal(meta.len, frame.length);
    assert.equal(createHash("sha256").update(view).digest("hex"), fixture.hash);
  },
  reset(value) { if (value === epoch) return -22; epoch = value; }
};
const {p9,p9_gpu:gpu} = createCapBridge({memory,gpuDevice,gpuPlayer}).imports;
const path = "/gpu/submit";
const submit = open(p9,path), dev = open(p9,"/gpu"), cmd = open(p9,"/gpu/cmd");
assert.ok(submit > 0 && dev > 0 && cmd > 0);
assert.equal(gpu.ctl(submit,1),2);
assert.equal(gpu.ctl(submit,3,-1),0);
assert.equal(epoch,0xffffffff);
assert.equal(gpu.ctl(submit,3,-1),-22);
new Uint32Array(memory.buffer,128,2).set([16,8]);
const buf = gpu.open(dev,16,128,8);
assert.ok(buf > 0);
gpu.close(buf);
assert.deepEqual(events,["destroy"]);
events.length = 0;
new Uint32Array(memory.buffer,128,7).set([38,39,2,3,4,37,40]);
assert.equal(gpu.write(dev,128,28),4);
assert.equal(p9.write(cmd,128,24),3);
assert.equal(gpu.ctl(cmd,2),1);
assert.equal(gpu.ctl(cmd,2),0);
const expected = ["encoder","begin",[2,3,4],"end",["finished"]];
assert.deepEqual(events,[...expected,...expected]);
events.length = 0;

function replay(fd) {
  new Uint8Array(memory.buffer).set(frame,ptr);
  const before = calls;
  assert.equal(p9.write(fd,ptr,frame.length),frame.length);
  assert.equal(calls,before+1);
}
replay(submit);
memory.grow(2);
ptr += 65536;
replay(submit);
replay(dev);
replay(cmd);

const denied = createCapBridge({memory,gpuPlayer,allowedCaps:[]}).imports;
assert.equal(open(denied.p9,path),-13);
const ro = createCapBridge({memory,gpuPlayer,allowedCaps:[[path,"ro"]]}).imports;
assert.equal(open(ro.p9,path),-13);
const read = open(ro.p9,path,0);
assert.ok(read > 0);
assert.equal(ro.p9.write(read,ptr,frame.length),-13);
assert.equal(ro.p9_gpu.write(read,ptr,frame.length),-13);

for (const [name,encoded] of Object.entries(fixture.bad)) {
  const b = Buffer.from(encoded,"base64");
  new Uint8Array(memory.buffer).set(b,ptr);
  assert.equal(p9.write(submit,ptr,b.length),-22,name);
  if (name === "crc") assert.equal(p9.write(dev,ptr,b.length),-22,name);
}
for (const fd of [submit,dev]) {
  for (const [p,n] of [[-1,4],[ptr,-1],[ptr,0x100000000],[0xffffffff,16],
                        [memory.buffer.byteLength-1,4],[ptr,1.5],[ptr+0.5,4]]) {
    assert.equal(p9.write(fd,p,n),-14);
  }
}
assert.deepEqual(events,[]);
assert.equal(calls,4);
new Uint8Array(memory.buffer).set(frame,ptr);
for (const [player,code] of [[null,-95],[{},-5],[{replay(){throw Error();}},-5],[{replay(){return -42;}},-42]]) {
  const api = createCapBridge({memory,gpuPlayer:player}).imports;
  const fd = open(api.p9,path);
  assert.equal(api.p9_gpu.ctl(fd,1),player ? 2 : 1);
  assert.equal(api.p9_gpu.ctl(fd,3),-95);
  assert.equal(api.p9.write(fd,ptr,frame.length),code);
  assert.equal(api.p9.write(open(api.p9,"/gpu"),ptr,frame.length),code);
  assert.equal(api.p9.write(fd,ptr,80),-22);
}
`

func TestScene3DBrowserBundle(t *testing.T) {
	mod, _, err := pkg.CompileProject("../../examples/scene3d_wasm", pkg.Options{Target: ir.TargetWasm32, PtrSize: 4, DisableCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.EmitScene3DBrowserBundle(mod, "../bad"); err == nil {
		t.Fatal("unsafe asset path")
	}
	b, err := js.EmitScene3DBrowserBundle(mod, "scene")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatalf("bundle: %v %v", files, err)
	}
	for _, name := range []string{"index.html", "scene.js", "scene.wasm"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"wasm_exec.js", "syscall/js", "node_modules", "new Go(", "gojs", "TypeScript", "runtime.wasm"} {
			if bytes.Contains(data, []byte(forbidden)) {
				t.Errorf("%s contains %q", name, forbidden)
			}
		}
	}
	if !bytes.Contains(b.HTML, []byte("<canvas")) || !bytes.Contains(b.HTML, []byte("./scene.js")) || !bytes.Contains(b.JS, []byte("./scene.wasm")) || bytes.Count(b.JS, []byte("scene_frame(")) != 1 {
		t.Fatal("scene entry or asset paths")
	}
	if audit, err := attest.AuditJS(string(b.JS)); err != nil || !audit.OK {
		t.Fatalf("bundle audit: %+v %v", audit, err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("recording WebGPU test requires node")
	}
	bridge, err := js.EmitCapBridge(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bridge.mjs"), bridge, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "--input-type=module")
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(bytes.Join([][]byte{b.JS, []byte(sceneBrowserTest)}, []byte("\n")))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("recording device: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
}

const sceneBrowserTest = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createCapBridge} from "./bridge.mjs";

const wasm = readFileSync("scene.wasm");
const {instance:{exports:x}} = await WebAssembly.instantiate(wasm);
const slice = (p,n) => BigInt(p)|(BigInt(n)<<32n);
const ptr = 16384, bytes = new Uint8Array(x.memory.buffer);
const n = x.scene_frame(slice(8192,4096),0n,slice(ptr,8192));
const setup = bytes.slice(ptr,ptr+n);
const deltaLen = x.scene_frame(slice(8192,4096),0n,slice(ptr,8192));
const delta = bytes.slice(ptr,ptr+deltaLen);
const reset = setup.slice(), header = new DataView(reset.buffer);
header.setUint32(12,5,true);
header.setUint32(16,3,true);
header.setUint32(24,2,true);
header.setUint32(56,gpuCRC32C(reset),true);

let acquisitions=0, submits=0, created=0, destroyed=0, draws=0, indexed=0, groups=0, textures=0, surfaces=0;
let backing=x.memory.buffer, teardown, onError, lose;
const errors=[], offsets=[], strides=[], writes=[];
function resource(props={}) {
  created++;
  let dead=false;
  return {...props,destroy(){assert.equal(dead,false,"double destroy");dead=true;destroyed++;teardown?.();}};
}
const pass = {
  setPipeline(p){assert.ok(p);},
  setBindGroup(group,bg,dynamic){assert.equal(group,0);assert.ok(bg);offsets.push(...dynamic);},
  setIndexBuffer(buf,fmt,off,len){assert.equal(fmt,"uint16");assert.equal(len,8);},
  setVertexBuffer(slot,buf,off,size){assert.equal(slot,0);assert.equal(size,buf.size);},
  draw(...args){assert.deepEqual(args,[3,1,0,0]);draws++;},
  drawIndexed(...args){assert.deepEqual(args,[3,2,0,0,0]);indexed++;},
  end(){}
};
const device = {
  lost:new Promise(resolve=>{lose=resolve;}),
  addEventListener(name,cb){assert.equal(name,"uncapturederror");onError=cb;},
  createBuffer(desc){return resource(desc);},
  createTexture(desc){assert.equal(desc.format,"rgba8unorm");return resource({createView:()=>({view:true})});},
  createSampler(desc){assert.equal(desc.magFilter,"linear");return {sampler:true};},
  createShaderModule({code}){assert.ok(code.includes("@vertex"));return {};},
  createBindGroupLayout({entries}){assert.equal(entries[0].buffer.hasDynamicOffset,true);return {};},
  createPipelineLayout({bindGroupLayouts}){assert.equal(bindGroupLayouts.length,1);return {};},
  createRenderPipeline({vertex,fragment}){
    const [v]=vertex.buffers;
    assert.equal(v.stepMode,"instance");
    assert.equal(v.attributes.length,v.arrayStride/16);
    assert.equal(fragment.targets[0].format,"bgra8unorm");
    strides.push(v.arrayStride);
    return {getBindGroupLayout:()=>({})};
  },
  createBindGroup({entries}){
    groups++;
    assert.equal(entries[0].resource.size,240);
    assert.ok(entries[1].resource.view && entries[2].resource.sampler);
    return {};
  },
  createCommandEncoder(){return {
    beginRenderPass({colorAttachments}){assert.ok(colorAttachments[0].view.surface);return pass;},
    finish(){return "commands";}
  };},
  queue:{
    writeBuffer(buf,off,data){assert.equal(data.buffer,backing);writes.push([off,data.length]);},
    writeTexture(dest,data,layout,extent){
      assert.equal(data.buffer,backing);assert.deepEqual([...data],[255,255,255,255]);
      assert.deepEqual(extent,[1,1,1]);assert.equal(layout.bytesPerRow,4);textures++;
    },
    submit(commands){assert.deepEqual(commands,["commands"]);submits++;}
  },
  destroy(){}
};
const canvas = {getContext(kind){
  assert.equal(kind,"webgpu");
  return {configure(desc){assert.equal(desc.device,device);},
          getCurrentTexture(){surfaces++;return {createView:()=>({surface:true})};}};
}};
Object.defineProperty(globalThis,"navigator",{value:{gpu:{async requestAdapter(){
  acquisitions++;return {async requestDevice(){return device;}};
}}},configurable:true});

const bridge=createCapBridge({memory:x.memory,canvas,onGPUError:e=>errors.push(e)});
const {p9}=bridge.imports;
bytes.set(new TextEncoder().encode("/gpu/submit"));
const fd=p9.open(0,11,1);
function send(data){bytes.set(data,ptr);return p9.write(fd,ptr,data.length);}
const corrupt=setup.slice();corrupt[100]^=1;
assert.equal(send(corrupt),-22);
const badSpan=setup.slice(), badHeader=new DataView(badSpan.buffer);
badHeader.setUint32(112,96,true);
badHeader.setUint32(56,gpuCRC32C(badSpan),true);
assert.equal(send(badSpan),-22);
assert.equal(acquisitions,0);
assert.equal(send(setup),-11);
await bridge.gpuPlayer.ready;
assert.equal(send(setup),n);
assert.equal(acquisitions,1);
assert.equal(send(setup),-22);
writes.length=0;
assert.equal(send(delta),delta.length);
assert.deepEqual(writes,[[80,80]]);
assert.equal(created,5);
assert.equal(send(reset),n);
assert.equal(destroyed,5);
assert.deepEqual(strides,[64,80,64,80]);
assert.deepEqual(offsets,[0,256,0,256,0,256]);
assert.deepEqual([submits,draws,indexed,groups,textures,surfaces],[3,3,3,4,2,3]);
teardown=()=>bridge.gpuPlayer.close();
bridge.gpuPlayer.close();
bridge.gpuPlayer.close();
assert.equal(destroyed,created);
teardown=null;
assert.deepEqual(errors,[]);

// Drive the actual static loader, including initial asynchronous acquisition.
const scene=await createScene({wasm,canvas,onGPUError:e=>errors.push(e)});
backing=scene.memory.buffer;
assert.equal(await scene.frame(),n);
assert.equal(await scene.frame(),delta.length);
assert.equal(submits,5);
assert.deepEqual(errors,[]);
onError({error:"uncaptured"});
assert.deepEqual(errors,["uncaptured"]);
assert.equal(destroyed,created);
scene.close();
const player=createGPUPlayer({gpuDevice:device,canvas,onGPUError:e=>errors.push(e)});
backing=x.memory.buffer;
bytes.set(setup,ptr);
assert.equal(player.replay(bytes.subarray(ptr,ptr+n)),n);
lose("lost");
await Promise.resolve();
assert.deepEqual(errors,["uncaptured","lost"]);
assert.equal(destroyed,created);
assert.equal(player.replay(delta),-5);
console.log("WebGPU mock: CRC, bulk spans, setup, delta, reset, dynamic offsets, both draws, zero-copy uploads, reentrant close, uncaptured error and loss passed");
`
