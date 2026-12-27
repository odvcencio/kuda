package js_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/std/gfx3d"
	"github.com/odvcencio/kuda/std/web"
)

// Run the shipped ES module without npm, network access or a browser binary.
func TestBrowserRuntime(t *testing.T) {
	dir := t.TempDir()
	runtime := js.BrowserRuntime()
	for _, ban := range []string{"wasm_exec.js", "syscall/js", "new Function(", "innerHTML", "eval("} {
		if bytes.Contains(runtime, []byte(ban)) {
			t.Fatalf("unexpected runtime dependency %s", ban)
		}
	}
	if bytes.Count(runtime, []byte("function createGPUPlayer(")) != 1 {
		t.Fatal("expected one shared KGPU decoder")
	}
	packet, err := web.EncodePatchMailbox("$level", 9, []web.PatchOp{
		{Kind: web.PatchSetText, Path: "level", Text: "4"},
		{Kind: web.PatchSetText, Path: "scale/0", Text: "40"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dangerous, err := web.EncodePatchMailbox("level", 10, []web.PatchOp{{Kind: web.PatchSetAttr, AttrName: "onclick", Text: "unsafe()"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{"runtime.mjs": runtime, "browser.mjs": []byte(browserProof), "signal.bin": packet, "bad.bin": dangerous} {
		if err := os.WriteFile(filepath.Join(dir, path), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "browser.mjs")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

const browserProof = `
import assert from "node:assert/strict";
import fs from "node:fs";
import {applyGSXM,createBridge,managedLink,swapPage,navigation,connectLive} from "./runtime.mjs";
const packet=fs.readFileSync("signal.bin"), bad=fs.readFileSync("bad.bin");
const island=()=>({children:[{}],getAttribute:()=>"$level",hasAttribute:()=>true});
const level=island(),scale=island();
const doc={getElementById:id=>({level,scale}[id])};
for(let i=0;i<packet.length;i++)assert.throws(()=>applyGSXM(packet.subarray(0,i),doc));
assert.throws(()=>applyGSXM(bad,doc));
const corrupt=Buffer.from(packet);corrupt[corrupt.length-1]=1;
assert.throws(()=>applyGSXM(corrupt,doc));
assert.equal(level.textContent,undefined);
assert.equal(applyGSXM(packet,doc),9);
assert.equal(level.textContent,"4");assert.equal(scale.children[0].textContent,"40");
const memory=new WebAssembly.Memory({initial:1});
const ptr=s=>Number(s&0xffffffffn);
const bridge=createBridge({memory,kor_event(state,kind,data,out){
  assert.equal(ptr(state),65536);assert.equal(kind,2);
  assert.equal(Buffer.from(memory.buffer,ptr(data),Number(data>>32n)).toString(),"4,1");
  new Uint8Array(memory.buffer,ptr(out),packet.length).set(packet);
  return packet.length;
},scene_frame(state,input,out){
  const row=new Uint8Array(memory.buffer,ptr(out),4);
  row.set(new Uint8Array(memory.buffer,ptr(input),4));
  return 4;
}},doc);
assert.equal(bridge.event(2,"4,1"),packet.length);
const frame=bridge.frame([1,2,3,4]);
bridge.frame([0,0,0,0]);
assert.deepEqual([...frame],[1,2,3,4]);
assert.throws(()=>bridge.frame(new Uint8Array(60000)));
const loc=new URL("https://local.test/");
const anchor={href:"/studio",hasAttribute:()=>false,closest:s=>s==="[data-kor-native]"?null:anchor};
assert.equal(managedLink(anchor,loc).pathname,"/studio");
assert.equal(managedLink({...anchor,closest:()=>anchor},loc),undefined);
anchor.href="https://external.test/a";assert.equal(managedLink(anchor,loc),undefined);anchor.href="/studio";
let preserved, focused, selection, swaps=0;
const active={dataset:{korKey:"edit"},localName:"input",type:"text",name:"title",isConnected:true,
  selectionStart:1,selectionEnd:3,focus(){focused=true},setSelectionRange(...s){selection=s}};
const from={querySelectorAll:()=>[active],replaceWith(){swaps++}};
const to={dataset:{path:"/studio"},querySelectorAll:()=>[{...active,replaceWith(el){preserved=el}}]};
const head={querySelectorAll:()=>[]},handlers={};
Object.assign(doc,{activeElement:active,head,querySelector:()=>from,querySelectorAll:()=>[],
  addEventListener:(name,fn)=>handlers[name]=fn});
const next={head,title:"Studio",querySelector:()=>to};
swapPage(doc,next);
assert.equal(preserved,active);assert.ok(focused);assert.deepEqual(selection,[1,3]);assert.equal(doc.title,"Studio");
let posts=0,pages=0,pushes=0,mounts=0;
const win={document:doc,location:loc,history:{pushState(){pushes++}},scrollTo(){},addEventListener:doc.addEventListener,
  DOMParser:class{parseFromString(){return next}},
  FormData:class extends URLSearchParams{constructor(){super("_kd_csrf=token&level=5")}},
  async fetch(url,opts){
    assert.equal(opts.headers["X-Kor-Nav"],"1");
    if(opts.method==="POST"){
      posts++;assert.equal(opts.headers["X-CSRF-Token"],"token");
      assert.equal(opts.body.get("level"),"5");
      return new Response("{}",{headers:{"X-Kor-Redirect":"/studio"}});
    }
    pages++;return new Response("html",{headers:{"Content-Type":"text/html","X-Kor-Nav":"1"}});
  }};
const visit=navigation(win,()=>mounts++);
handlers.pointerover({target:anchor});await new Promise(r=>setTimeout(r,140));
await visit(new URL(anchor.href,loc));
assert.equal(pages,1);assert.equal(pushes,1);
handlers.popstate();await new Promise(r=>setTimeout(r,10));assert.equal(pushes,1);assert.equal(mounts,2);
const form={method:"post",action:"/__actions/settings",matches:()=>true,closest:()=>null,hasAttribute:()=>false,
  setAttribute(){},removeAttribute(){},querySelector:()=>null};
await handlers.submit({target:form,preventDefault(){}});
assert.equal(posts,1);assert.equal(pushes,2);assert.equal(mounts,3);
await handlers.submit({target:{...form,closest:()=>form}});
assert.equal(posts,1);

// Live transports share a single WASM bridge. Late events from a disposed
// canvas cannot mutate the next page.
const calls=[],listeners={},stream={},canvas={dataset:{korInit:"5"}};
let socket,source,displayed=canvas;
class Socket {
  constructor(url){socket=this;assert.equal(url.href,"wss://local.test/ws");this.readyState=1}
  send(data){this.sent=data}
  close(){this.closed=true}
}
class EventSource {
  constructor(url){source=this;assert.equal(url,"/events")}
  addEventListener(name,f){stream[name]=f}
  close(){this.closed=true}
}
const liveDoc={addEventListener(name,f){(listeners[name]??=[]).push(f)},
  querySelector:s=>s.startsWith("canvas")?displayed:null};
const mount=connectLive({...win,navigator:{},document:liveDoc,WebSocket:Socket,EventSource},
  {event:(kind,data)=>calls.push([kind,data]),resetGPU(){calls.push("reset")}});
assert.equal(canvas.hidden,true);
const button={dataset:{korEvent:"up"},closest:s=>s.includes("kor-event")?button:null};
for (const click of listeners.click) click({target:button});
assert.equal(socket.sent,"up");
socket.onmessage({data:"4,3"});
stream.presence({data:"5,1"});
assert.deepEqual(calls,["reset",[0,"5"],[1,"up"],[2,"4,3"],[3,"5,1"]]);
displayed=null;mount();socket.onmessage({data:"4,2"});stream.presence({data:"4,2"});
assert(socket.closed && source.closed);
assert.equal(calls.length,5);
`

func TestBrowserRuntimeMeshV2(t *testing.T) {
	var digest [32]byte
	for i, w := range [8]uint32{
		0x4c3dc176, 0x209a2866, 0x1939006a, 0x06cc0e7c,
		0x3e574702, 0xc95fa446, 0x184b4019, 0x4580165f,
	} {
		binary.LittleEndian.PutUint32(digest[i*4:], w)
	}
	manifest, err := (&gfx3d.CompiledGraph{}).BuildManifest(gfx3d.ManifestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stampDigest := func(b []byte) {
		copy(b[64:96], digest[:])
		clear(b[56:60])
		binary.LittleEndian.PutUint32(b[56:], crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
	}
	const (
		hShader = uint32(1<<16 | 1)
		hPipe1  = uint32(1<<16 | 2)
		hPipe2  = uint32(1<<16 | 3)
		hVBuf   = uint32(1<<16 | 4)
		hIBuf   = uint32(1<<16 | 5)
		hTex    = uint32(1<<16 | 6)
		hSurf   = uint32(1<<16 | 7)
	)
	var e gfx3d.GPUCommandEncoderV2
	shader := []byte("@vertex fn vs64() {} @fragment fn fs() {}")
	if err := e.Record(gfx3d.GpuResShader, hShader, 0, e.Bulk(shader), uint32(len(shader))); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResPipeline, hPipe1, 0, hShader, (1<<8)|64); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResPipeline, hPipe2, 0, hShader, (2<<8)|80); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResBuffer, hVBuf, 96, 32); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResBuffer, hIBuf, 16, gfx3d.GpuUsageIndex); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResTexture, hTex, 2, 2, 1, gfx3d.GpuFormatRGBA8, gfx3d.GpuTextureCopyDst|gfx3d.GpuTextureBinding, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuResSurfaceView, hSurf); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpWriteTextureAsset, hTex, 25, 2, 2); err != nil {
		t.Fatal(err)
	}
	colorOff := e.BulkWords(hSurf, 0, gfx3d.GpuLoadClear, gfx3d.GpuStoreStore, 0, 0, 0, 0x3f800000)
	if err := e.Record(gfx3d.GpuOpBeginRenderPass, 1, 1, colorOff, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpSetPipeline, hPipe1); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpSetVertexBuffer, 0, hVBuf, 0, 96); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpSetIndexBuffer, hIBuf, gfx3d.GpuIndexUint16, 0, 12); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpDrawIndexed, 6, 2, 1, 0, 3); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpSetPipeline, hPipe2); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpDraw, 3, 1, 2, 4); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpEndPass); err != nil {
		t.Fatal(err)
	}
	if err := e.Record(gfx3d.GpuOpSubmit); err != nil {
		t.Fatal(err)
	}
	frame, err := e.Finalize(manifest, 1, 1, gfx3d.GpuFrameSurface)
	if err != nil {
		t.Fatal(err)
	}
	stampDigest(frame)
	// Also build an invalid-profile frame (profile 3) with a valid CRC.
	var badEnc gfx3d.GPUCommandEncoderV2
	if err := badEnc.Record(gfx3d.GpuResShader, hShader, 0, badEnc.Bulk(shader), uint32(len(shader))); err != nil {
		t.Fatal(err)
	}
	if err := badEnc.Record(gfx3d.GpuResPipeline, hPipe1, 0, hShader, (3<<8)|64); err != nil {
		t.Fatal(err)
	}
	if err := badEnc.Record(gfx3d.GpuOpSubmit); err != nil {
		t.Fatal(err)
	}
	badProfile, err := badEnc.Finalize(manifest, 2, 1, gfx3d.GpuFrameCapture)
	if err != nil {
		t.Fatal(err)
	}
	stampDigest(badProfile)
	// Also build a frame with an inline texture upload (op 49) to confirm asset rejection.
	var inlineEnc gfx3d.GPUCommandEncoderV2
	if err := inlineEnc.Record(gfx3d.GpuResTexture, hTex, 1, 1, 1, gfx3d.GpuFormatRGBA8, gfx3d.GpuTextureCopyDst|gfx3d.GpuTextureBinding, 1, 1); err != nil {
		t.Fatal(err)
	}
	pix := []byte{255, 255, 255, 255}
	if err := inlineEnc.Record(gfx3d.GpuOpWriteTexture, hTex, 0, 0, 1, 1, 4, 1, inlineEnc.Bulk(pix), uint32(len(pix))); err != nil {
		t.Fatal(err)
	}
	if err := inlineEnc.Record(gfx3d.GpuOpSubmit); err != nil {
		t.Fatal(err)
	}
	inlineFrame, err := inlineEnc.Finalize(manifest, 1, 1, gfx3d.GpuFrameCapture)
	if err != nil {
		t.Fatal(err)
	}
	stampDigest(inlineFrame)

	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"runtime.mjs":   js.BrowserRuntime(),
		"mesh.bin":      frame,
		"badprof.bin":   badProfile,
		"inline.bin":    inlineFrame,
		"mesh_test.mjs": []byte(browserMeshProof),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "mesh_test.mjs")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

const browserMeshProof = `
import assert from "node:assert/strict";
import fs from "node:fs";
import {createGPUPlayer} from "./runtime.mjs";

const mesh = new Uint8Array(fs.readFileSync("mesh.bin"));
const badProf = new Uint8Array(fs.readFileSync("badprof.bin"));
const inlineFrame = new Uint8Array(fs.readFileSync("inline.bin"));
const rgba = new Uint8Array(16).fill(0xaa);
const asset = {id:25, width:2, height:2, rgba};

const pipelines = [], uploads = [], vbufs = [], ibufs = [], draws = [], indexed = [], destroyed = [];
const pass = {
  setPipeline(){},
  setVertexBuffer(...a){vbufs.push(a);},
  setIndexBuffer(...a){ibufs.push(a);},
  draw(...a){draws.push(a);},
  drawIndexed(...a){indexed.push(a);},
  end(){}
};
const dev = () => ({
  createBuffer: d => ({...d, destroy(){destroyed.push("buf");}}),
  createShaderModule: () => ({}),
  createBindGroupLayout: () => ({}),
  createPipelineLayout: () => ({}),
  createTexture: d => ({...d, destroy(){destroyed.push("tex");}}),
  createRenderPipeline: d => {pipelines.push(d); return {getBindGroupLayout:()=>({})};},
  createCommandEncoder: () => ({beginRenderPass: () => pass, finish: () => "cmd"}),
  queue: {
    writeTexture(dest, data, layout, extent){uploads.push({data:data.byteLength, layout, extent});},
    submit(){}
  }
});
const ctx = {configure(){}, getCurrentTexture: () => ({createView: () => ({})})};

// Asset validation failures must return -22 before any GPU upload.
const p = createGPUPlayer({gpuDevice: dev(), gpuContext: ctx, gpuFormat: "bgra8unorm"});
assert.equal(p.replay(mesh), -22);
assert.equal(p.replayWithTextureAsset(mesh, {...asset, id:26}), -22);
assert.equal(p.replayWithTextureAsset(mesh, {...asset, width:4}), -22);
assert.equal(p.replayWithTextureAsset(mesh, {...asset, rgba:rgba.subarray(0, 12)}), -22);
assert.equal(p.replayWithTextureAsset(inlineFrame, asset), -22);
assert.equal(uploads.length, 0);

// Wrong surface format must fail for mesh profiles.
const badFmt = createGPUPlayer({gpuDevice: dev(), gpuContext: ctx, gpuFormat: "rgba8unorm"});
assert.equal(badFmt.replayWithTextureAsset(mesh, asset), -5);
badFmt.close();

// Profile 3 must fail.
const badP = createGPUPlayer({gpuDevice: dev(), gpuContext: ctx, gpuFormat: "bgra8unorm"});
assert.equal(badP.replay(badProf), -5);
badP.close();

// Valid opaque (profile 1, stride 64) + alpha (profile 2, stride 80) mesh replay.
assert.equal(p.replayWithTextureAsset(mesh, asset), mesh.length);
assert.equal(pipelines.length, 2);
// Profile 1: opaque, depthWriteEnabled=true, no blend, vertex stride 32 + instance stride 64.
assert.equal(pipelines[0].depthStencil.format, "depth24plus");
assert.equal(pipelines[0].depthStencil.depthWriteEnabled, true);
assert.equal(pipelines[0].fragment.targets[0].blend, undefined);
assert.equal(pipelines[0].vertex.entryPoint, "vs64");
assert.equal(pipelines[0].vertex.buffers.length, 2);
assert.equal(pipelines[0].vertex.buffers[0].arrayStride, 32);
assert.equal(pipelines[0].vertex.buffers[0].stepMode, "vertex");
assert.equal(pipelines[0].vertex.buffers[1].arrayStride, 64);
assert.equal(pipelines[0].vertex.buffers[1].stepMode, "instance");
assert.equal(pipelines[0].vertex.buffers[1].attributes[0].shaderLocation, 3);
// Profile 2: alpha, depthWriteEnabled=false, src-alpha blend, instance stride 80.
assert.equal(pipelines[1].depthStencil.depthWriteEnabled, false);
assert.equal(pipelines[1].fragment.targets[0].blend.color.srcFactor, "src-alpha");
assert.equal(pipelines[1].vertex.entryPoint, "vs80");
assert.equal(pipelines[1].vertex.buffers[1].attributes.length, 5);
// Asset upload, vertex/index buffer bindings, and draw ranges.
assert.deepEqual(uploads, [{data:16, layout:{bytesPerRow:8, rowsPerImage:2}, extent:[2,2,1]}]);
assert.equal(vbufs[0][0], 0); assert.equal(vbufs[0][2], 0); assert.equal(vbufs[0][3], 96);
assert.equal(ibufs[0][1], "uint16"); assert.equal(ibufs[0][2], 0); assert.equal(ibufs[0][3], 12);
assert.deepEqual(indexed, [[6, 2, 1, 0, 3]]);
assert.deepEqual(draws, [[3, 1, 2, 4]]);
p.close();
`
