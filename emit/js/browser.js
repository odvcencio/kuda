// Public ABI: slices are pointer | byteLength << 32. The state, input,
// patch mailbox and GPU frame occupy disjoint regions above the WASM arena.
const utf8 = new TextDecoder("utf-8", {fatal:true}), encoder = new TextEncoder();
const slice = (p,n) => BigInt(p) | (BigInt(n)<<32n);
const requireValid = ok => { if (!ok) throw Error("invalid Kuda browser message"); };
const nameOK = s => /^[a-z_][\w-]*$/i.test(s);
const attrOK = s => /^(?:aria-[\w-]+|data-[\w-]+|title|class|disabled|hidden|checked|role|alt|tabindex)$/i.test(s);

export {createGPUPlayer};

// Decode the complete mailbox and resolve every target before mutating the DOM.
// A $signal uses an island ID as the first segment of each operation's path.
export function applyGSXM(bytes, doc = document) {
  const view = new DataView(bytes.buffer,bytes.byteOffset,bytes.length);
  let p = 0;
  const word = () => { requireValid(p+4<=bytes.length); p+=4; return view.getUint32(p-4,true); };
  const field = () => {
    const n = word(); requireValid(n<=bytes.length-p);
    p+=n; return utf8.decode(bytes.subarray(p-n,p));
  };
  requireValid(word()===0x4d585347 && word()===0x30001);
  const request = word();
  requireValid(word()===bytes.length-24 && word()===0 && word()===1);
  const id = field(), shared = id.startsWith("$"), count = word(), ops = [];
  requireValid(nameOK(shared?id.slice(1):id) && count<=4096);
  for (let i=0;i<count;i++) {
    const kind=bytes[p++], path=field(), tag=field(), value=field(), attr=field();
    requireValid(!tag && word()===0 && [0,1,2,8].includes(kind));
    if (kind===1 || kind===2) requireValid(attrOK(attr));
    const steps = path ? path.split("/") : [], root = shared ? steps.shift() : id;
    requireValid(!!root && nameOK(root));
    let node = doc.getElementById(root);
    // A subscriber can be absent from the current partial.
    if (!node) continue;
    requireValid(node.hasAttribute("data-kor-island") || node.hasAttribute("data-kd-island"));
    if (shared) requireValid(node.getAttribute("data-kor-signal")===id);
    if (!shared && node.hasAttribute("data-kd-island")) node=node.firstElementChild || node;
    for (const s of steps) {
      const children=node.childNodes ? Array.from(node.childNodes).filter(c=>c.nodeType===1||c.nodeType===3) : node.children;
      requireValid(/^\d+$/.test(s) && !!children[+s]);
      node = children[+s];
    }
    ops.push({kind,node,value,attr});
  }
  requireValid(p===bytes.length);
  for (const {kind,node,value,attr} of ops) {
    if (kind===0) node.textContent=value;
    if (kind===1) node.setAttribute(attr,value);
    if (kind===2) node.removeAttribute(attr);
    if (kind===8 && node!==doc.activeElement) node.value=value;
  }
  return request;
}

export function createBridge(x, doc = document) {
  const {memory,kor_event,scene_frame}=x;
  const base=memory.grow(4)*65536, input=base+8192, patch=base+65536, output=base+131072;
  const state=slice(base,8192);
  const put = bytes => {
    requireValid(bytes.length<=57344);
    new Uint8Array(memory.buffer,input,bytes.length).set(bytes);
    return slice(input,bytes.length);
  };
  const encode = data => typeof data==="string" ? encoder.encode(data) : new Uint8Array(data);
  return {
    event(kind,data) {
      const n=kor_event(state,kind,put(encode(data)),slice(patch,65536))>>>0;
      requireValid(n<=65536);
      if (n) applyGSXM(new Uint8Array(memory.buffer,patch,n),doc);
      return n;
    },
    frame(data) {
      const n=scene_frame(state,put(encode(data)),slice(output,131072))>>>0;
      requireValid(n<=131072);
      // A player may await adapter acquisition. Do not retain a borrowed view.
      return n ? new Uint8Array(memory.buffer,output,n).slice() : null;
    },
    resetGPU() { new Uint8Array(memory.buffer,base,2048).fill(0); }
  };
}

export function managedLink(node, location) {
  const a=node?.closest?.("a[data-kor-link],a[data-kd-link]");
  if (!a || node.closest("[data-kor-native]") || a.hasAttribute("download") ||
      (a.target && a.target!=="_self")) return;
  const url=new URL(a.href,location.href);
  if (url.origin===location.origin && /^https?:$/.test(url.protocol) &&
      !(url.hash && url.pathname===location.pathname && url.search===location.search)) return url;
}

export function swapPage(doc,next) {
  const from=doc.querySelector("main"), to=next.querySelector("main");
  requireValid(from && to);
  const focused=doc.activeElement, keys=new Map();
  for (const el of from.querySelectorAll("[data-kor-key]")) keys.set(el.dataset.korKey,el);
  const selection = focused?.selectionStart == null ? null : [focused.selectionStart,focused.selectionEnd];
  for (const el of to.querySelectorAll("[data-kor-key]")) {
    const old=keys.get(el.dataset.korKey);
    if (old && old.localName===el.localName && old.type===el.type && old.name===el.name) {
      keys.delete(el.dataset.korKey);
      el.replaceWith(old);
    }
  }
  from.replaceWith(to);
  doc.title=next.title;
  for (const el of doc.head.querySelectorAll("[data-kor-head]")) el.remove();
  for (const el of next.head.querySelectorAll("meta[data-kor-head],link[rel=canonical][data-kor-head]"))
    doc.head.append(el);
  for (const a of doc.querySelectorAll("a[data-kor-link]")) {
    if (a.pathname===to.dataset.path) a.setAttribute("aria-current","page");
    else a.removeAttribute("aria-current");
  }
  if (focused?.isConnected && focused!==doc.body) {
    focused.focus({preventScroll:true});
    if (selection) focused.setSelectionRange(...selection);
  } else to.focus({preventScroll:true});
}

export function navigation(win, mounted) {
  const doc=win.document, cache=new Map();
  let sequence=0, hover;
  const fetchPage = async url => {
    const r=await win.fetch(url,{headers:{"X-Kor-Nav":"1"},redirect:"error"});
    if (!r.ok || r.headers.get("X-Kor-Nav")!=="1" ||
        !r.headers.get("Content-Type")?.startsWith("text/html")) throw Error("native navigation");
    return r.text();
  };
  const visit = async (url,push=true) => {
    const seq=++sequence;
    try {
      requireValid(url.origin===win.location.origin);
      const hit=cache.get(url.href);
      cache.delete(url.href);
      const html=await (hit && hit.until>Date.now()?hit.page:fetchPage(url));
      if (seq!==sequence) return;
      const next=new win.DOMParser().parseFromString(html,"text/html");
      swapPage(doc,next);
      if (push) win.history.pushState(null,"",url);
      mounted();
      if (url.hash) doc.getElementById(decodeURIComponent(url.hash.slice(1)))?.scrollIntoView();
      else win.scrollTo(0,0);
    } catch {
      if (seq===sequence && url.origin===win.location.origin) win.location.assign(url.href);
    }
  };
  doc.addEventListener("click",e=>{
    if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const url=managedLink(e.target,win.location);
    if (url) {e.preventDefault(); void visit(url);}
  });
  doc.addEventListener("pointerover",e=>{
    const url=managedLink(e.target,win.location);
    // Never prefetch a page that consumes a flash or issues a CSRF cookie.
    if (!url || !e.target.closest("[data-kor-prefetch]") || cache.has(url.href)) return;
    clearTimeout(hover);
    hover=setTimeout(()=>{
      if (cache.size>=8) cache.delete(cache.keys().next().value);
      const page=fetchPage(url);
      cache.set(url.href,{page,until:Date.now()+10000});
      page.catch(()=>cache.delete(url.href));
    },100);
  });
  doc.addEventListener("pointerout",()=>clearTimeout(hover));
  win.addEventListener("popstate",()=>void visit(new URL(win.location.href),false));
  doc.addEventListener("submit",async e=>{
    const form=e.target;
    if (e.defaultPrevented || !form.matches("form[data-kor-action]") || form.closest("[data-kor-native]") ||
        e.submitter?.hasAttribute("data-kor-native") || form.method!=="post") return;
    const url=new URL(form.action,win.location.href);
    if (url.origin!==win.location.origin || !url.pathname.startsWith("/__actions/")) return;
    e.preventDefault();
    if (form.hasAttribute("aria-busy")) return;
    const data=new win.FormData(form,e.submitter);
    const report=form.querySelector("[role=alert]");
    form.setAttribute("aria-busy","true");
    const seq=++sequence;
    try {
      const r=await win.fetch(url,{method:"POST",redirect:"error",body:new URLSearchParams(data),
        headers:{"X-Kor-Nav":"1",Accept:"application/json","X-CSRF-Token":data.get("_kd_csrf")||""}});
      if (seq!==sequence) return;
      const json=await r.json();
      if (!r.ok) {
        if (report) report.textContent=json.error || "Unable to save.";
        form.elements.namedItem(json.field)?.focus();
        return;
      }
      cache.clear();
      const target=new URL(r.headers.get("X-Kor-Redirect")||json.redirect,win.location.href);
      requireValid(target.origin===win.location.origin);
      await visit(target);
    } catch {
      if (report) report.textContent="Could not confirm the change. Reload before retrying.";
    } finally {form.removeAttribute("aria-busy");}
  });
  return visit;
}

export async function boot(win=window) {
  const doc=win.document;
  const response=await win.fetch("/client.wasm");
  if (!response.ok) throw Error("island fetch failed");
  const module=await WebAssembly.compileStreaming(response);
  requireValid(WebAssembly.Module.imports(module).length===0);
  const bridge=createBridge((await WebAssembly.instantiate(module,{})).exports,doc);
  connectLive(win,bridge);
  return bridge;
}

export function connectLive(win,bridge) {
  const doc=win.document;
  let canvas,player,ws,events,retry,queue=Promise.resolve(),generation=0;
  const display=enabled=>{
    if (canvas) canvas.hidden=!enabled;
    const fallback=doc.querySelector("[data-kor-fallback]");
    if (fallback) fallback.hidden=enabled;
  };
  const error=e=>{
    display(false);
    const out=doc.querySelector("[data-kor-status]");
    if (out) out.textContent=e.message;
  };
  const render = (packet, asset) => {
    if (!player) return;
    const current=player;
    const frame=bridge.frame(packet);
    if (frame) queue=queue.then(async()=>{
      if (current!==player) return;
      const n=asset !== undefined
        ? await current.replayWithTextureAsset(frame, asset)
        : await current.replay(frame);
      if (current!==player) return;
      if (n!==frame.length) throw Error("WebGPU replay failed");
      display(true);
    }).catch(e=>{if(current===player) error(e);});
  };
  const mount=()=>{
    const next=doc.querySelector("canvas[data-kor-scene]");
    if (next===canvas) {
      if (canvas) bridge.event(0,canvas.dataset.korInit || "");
      return;
    }
    const id=++generation;
    clearTimeout(retry); events?.close(); ws?.close(); player?.close();
    player=events=ws=null; canvas=next;
    if (!canvas) return;
    bridge.resetGPU();
    bridge.event(0,canvas.dataset.korInit || "");
    if (win.navigator.gpu) player=createGPUPlayer({canvas,onGPUError:e=>{if (id===generation) error(e);}});
    else error(Error("WebGPU unavailable. Live controls still work."));
    const connect=()=>{
      const url=new URL("/ws",win.location.href);
      url.protocol=url.protocol==="https:"?"wss:":"ws:";
      const socket=ws=new win.WebSocket(url); socket.binaryType="arraybuffer";
      socket.onmessage=e=>{
        if (id!==generation) return;
        if (typeof e.data==="string") bridge.event(2,e.data);
        else render(e.data);
      };
      socket.onclose=()=>{if(id===generation) retry=setTimeout(connect,2000);};
    };
    if (win.WebSocket) connect();
    if (win.EventSource) {
      events=new win.EventSource("/events");
      events.addEventListener("presence",e=>{if (id===generation) bridge.event(3,e.data);});
      events.addEventListener("scene",e=>{
        if (id===generation) render(Uint8Array.from(atob(e.data),c=>c.charCodeAt(0)));
      });
    }
  };
  doc.addEventListener("click",e=>{
    const button=e.target.closest("[data-kor-event],[data-kd-on-click]");
    if (!button || button.closest("[data-kor-native]")) return;
    const name=button.dataset.korEvent || button.dataset.kdOnClick;
    bridge.event(1,name);
    render(new Uint8Array());
    if (ws?.readyState===1) ws.send(name);
  });
  navigation(win,mount);
  mount();
  return mount;
}

if (typeof window!=="undefined" && document.querySelector("script[data-kor-boot]"))
  boot().catch(e=>console.error(e));
