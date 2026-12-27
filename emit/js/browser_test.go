package js_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/js"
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
