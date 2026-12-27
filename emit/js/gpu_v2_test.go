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
