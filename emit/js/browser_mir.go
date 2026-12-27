package js

import "github.com/odvcencio/kuda/ir"

// EmitBrowserCore compiles the @target(js) Core Browser Runtime Typed MIR
// module (BrowserCoreModule) through Emit with DCE(ir.TargetJS), producing a
// standalone ES module with zero static dependency on the KGPU v2 player.
// The KGPU v2 module is lazy-loaded via dynamic import() only when a
// [data-shimu-scene] element is present on initial load or after swapPage.
func EmitBrowserCore(minify bool) ([]byte, error) {
	return Emit(BrowserCoreModule(), Options{
		Minify: minify,
	})
}

// BrowserCoreModule constructs the canonical @target(js) Typed MIR module for
// the Kuda core browser runtime: GSXM mailbox application, WASM slice bridge,
// same-origin managed link filtering, keyed DOM swap, navigation/prefetch/form
// actions, WASM boot, and live WS/SSE orchestration with lazy GPU loading.
func BrowserCoreModule() *ir.Module {
	m := &ir.Module{
		Package: "kuda_browser_core",
	}

	g := func(id int) ir.Expr { return &ir.GlobalGet{GlobalID: id, Ty: ir.TyAny} }
	l := func(id int) ir.Expr { return &ir.LocalGet{LocalID: id, Ty: ir.TyAny} }

	// Shared globals (referenced by short identifiers; no collision with param mangling a,b,c).
	m.Globals = []*ir.Global{
		{ID: 0, Name: "T", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `new TextDecoder("utf-8",{fatal:1})`},
		{ID: 1, Name: "E", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `new TextEncoder`},
		{ID: 2, Name: "K", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `x=>{if(!x)throw Error("invalid Kuda browser message")}`},
		{ID: 3, Name: "Q", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,s)=>n.querySelector(s)`},
		{ID: 4, Name: "A", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,s)=>n.querySelectorAll(s)`},
		{ID: 5, Name: "G", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,k)=>n?.getAttribute?.(k)`},
		{ID: 6, Name: "H", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,k)=>n?.hasAttribute?.(k)`},
		{ID: 7, Name: "S", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(p,n)=>BigInt(p)|(BigInt(n)<<32n)`},
		{ID: 8, Name: "L", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,e,f)=>n.addEventListener(e,f)`},
		{ID: 9, Name: "C", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(n,s)=>n.closest?.(s)`},
		{ID: 10, Name: "U", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `(u,b)=>new URL(u,b)`},
		{ID: 11, Name: "P", Type: ir.TyAny, Targets: ir.TargetJS, InitStr: `"data-shimu-"`},
	}

	usesDOM := []ir.UsesRow{{Path: "/dom", Mode: ir.CapRW}}
	usesNav := []ir.UsesRow{{Path: "/nav", Mode: ir.CapCtl}}

	// Dead helper intentionally unexported & unreferenced to exercise mod.DCE(ir.TargetJS).
	fnDead := &ir.Func{
		Name:    "unused_browser_debug_banner",
		Targets: ir.TargetJS,
		Params:  []ir.Local{{ID: 0, Name: "m", Type: ir.TyStr, IsParam: true}},
		Ret:     ir.TyStr,
		Body:    []ir.Stmt{&ir.Return{Val: &ir.ConstStr{Val: "[kuda-browser-debug]"}}},
	}

	// export function applyGSXM(B, D = document)
	fnApply := &ir.Func{
		Name:       "applyGSXM",
		ExportName: "applyGSXM",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Params: []ir.Local{
			{ID: 0, Name: "B", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "D", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let B=$0,D=$1||document,v=new DataView(B.buffer,B.byteOffset,B.length),p=0,nm=/^[a-z_][\w-]*$/i,w=()=>($2(p+4<=B.length),p+=4,v.getUint32(p-4,1)),f=()=>{let n=w();$2(n<=B.length-p);p+=n;return $3.decode(B.subarray(p-n,p))};$2(w()===0x4d585347&&w()===0x30001);let q=w();$2(w()===B.length-24&&!w()&&w()===1);let id=f(),sh=id[0]==="$",ct=w(),ops=[];$2(nm.test(sh?id.slice(1):id)&&ct<=4096);for(let i=0;i<ct;i++){let k=B[p++],pt=f(),tg=f(),val=f(),at=f();$2(!tg&&!w()&&(k<3||k===8));if(k===1||k===2)$2(/^(?:aria-[\w-]+|data-[\w-]+|title|class|disabled|hidden|checked|role|alt|tabindex)$/i.test(at));let st=pt?pt.split("/"):[],rt=sh?st.shift():id;$2(rt&&nm.test(rt));let nd=D.getElementById(rt);if(!nd)continue;$2($4(nd,$5+"island")||$4(nd,"data-kd-island"));if(sh)$2($6(nd,$5+"signal")===id);if(!sh&&$4(nd,"data-kd-island"))nd=nd.firstElementChild||nd;for(let s of st){let ch=nd.childNodes?[...nd.childNodes].filter(x=>x.nodeType===1||x.nodeType===3):nd.children;$2(/^\d+$/.test(s)&&ch[+s]);nd=ch[+s]}ops.push([k,nd,val,at])}$2(p===B.length);for(let[k,nd,val,at]of ops){if(!k)nd.textContent=val;if(k===1)nd.setAttribute(at,val);if(k===2)nd.removeAttribute(at);if(k===8&&nd!==D.activeElement)nd.value=val}return q`,
				l(0), l(1), g(2), g(0), g(6), g(11), g(5),
			)},
		},
	}

	// export function createBridge(X, D = document)
	fnBridge := &ir.Func{
		Name:       "createBridge",
		ExportName: "createBridge",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Params: []ir.Local{
			{ID: 0, Name: "X", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "D", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let{memory:m,shimu_event:ke,scene_frame:sf}=$0,D=$1||document,bs=m.grow(4)*65536,I=bs+8192,Pt=bs+65536,O=bs+131072,st=$2(bs,8192),en=t=>typeof t==="string"?$4.encode(t):new Uint8Array(t),put=y=>($3(y.length<=57344),new Uint8Array(m.buffer,I,y.length).set(y),$2(I,y.length));return{event(k,t){let n=ke(st,k,put(en(t)),$2(Pt,65536))>>>0;$3(n<=65536);if(n)$5(new Uint8Array(m.buffer,Pt,n),D);return n},frame(t){let n=sf(st,put(en(t)),$2(O,131072))>>>0;$3(n<=131072);return n?new Uint8Array(m.buffer,O,n).slice():null},resetGPU(){new Uint8Array(m.buffer,bs,2048).fill(0)}}`,
				l(0), l(1), g(7), g(2), g(1), fnRef("applyGSXM"),
			)},
		},
	}

	// export function managedLink(N, Lo)
	fnLink := &ir.Func{
		Name:       "managedLink",
		ExportName: "managedLink",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesNav,
		Params: []ir.Local{
			{ID: 0, Name: "N", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "Lo", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let nd=$0,lo=$1,el=$2(nd,"a["+$3+"link],a[data-kd-link]");if(!el||$2(nd,"["+$3+"native]")||$4(el,"download")||(el.target&&el.target!=="_self"))return;let u=$5(el.href,lo.href);if(u.origin===lo.origin&&/^https?:$/.test(u.protocol)&&!(u.hash&&u.pathname===lo.pathname&&u.search===lo.search))return u`,
				l(0), l(1), g(9), g(11), g(6), g(10),
			)},
		},
	}

	// export function swapPage(D, X)
	fnSwap := &ir.Func{
		Name:       "swapPage",
		ExportName: "swapPage",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Params: []ir.Local{
			{ID: 0, Name: "D", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "X", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let D=$0,X=$1,fr=$2(D,"main"),to=$2(X,"main");$4(fr&&to);let ac=D.activeElement,mp=new Map,sl=ac?.selectionStart==null?null:[ac.selectionStart,ac.selectionEnd];for(let el of $3(fr,"["+$5+"key]"))mp.set(el.dataset.shimuKey,el);for(let el of $3(to,"["+$5+"key]")){let ol=mp.get(el.dataset.shimuKey);if(ol&&ol.localName===el.localName&&ol.type===el.type&&ol.name===el.name)mp.delete(el.dataset.shimuKey),el.replaceWith(ol)}fr.replaceWith(to);D.title=X.title;for(let el of $3(D.head,"["+$5+"head]"))el.remove();for(let el of $3(X.head,"meta["+$5+"head],link[rel=canonical]["+$5+"head]"))D.head.append(el);for(let el of $3(D,"a["+$5+"link]"))el.pathname===to.dataset.path?el.setAttribute("aria-current","page"):el.removeAttribute("aria-current");if(ac?.isConnected&&ac!==D.body){ac.focus({preventScroll:1});if(sl)ac.setSelectionRange(...sl)}else to.focus({preventScroll:1})`,
				l(0), l(1), g(3), g(4), g(2), g(11),
			)},
		},
	}

	// export function navigation(W, Mn)
	fnNav := &ir.Func{
		Name:       "navigation",
		ExportName: "navigation",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesNav,
		Params: []ir.Local{
			{ID: 0, Name: "W", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "Mn", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let W=$0,Mn=$1,dc=W.document,ch=new Map,sq=0,hv,fp=async u=>{let r=await W.fetch(u,{headers:{"X-Shimu-Nav":"1"},redirect:"error"});if(!r.ok||r.headers.get("X-Shimu-Nav")!=="1"||!r.headers.get("Content-Type")?.startsWith("text/html"))throw Error("native navigation");return r.text()},vi=async(u,pu=1)=>{let s=++sq;try{$2(u.origin===W.location.origin);let ht=ch.get(u.href);ch.delete(u.href);let tx=await(ht&&ht.t>Date.now()?ht.p:fp(u));if(s!==sq)return;$7(dc,new W.DOMParser().parseFromString(tx,"text/html"));if(pu)W.history.pushState(null,"",u);Mn();u.hash?dc.getElementById(decodeURIComponent(u.hash.slice(1)))?.scrollIntoView():W.scrollTo(0,0)}catch{if(s===sq&&u.origin===W.location.origin)W.location.assign(u.href)}};$5(dc,"click",e=>{if(e.defaultPrevented||e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return;let u=$8(e.target,W.location);if(u)e.preventDefault(),vi(u)});$5(dc,"pointerover",e=>{let u=$8(e.target,W.location);if(!u||!$6(e.target,"["+$9+"prefetch]")||ch.has(u.href))return;clearTimeout(hv);hv=setTimeout(()=>{if(ch.size>=8)ch.delete(ch.keys().next().value);let p=fp(u);ch.set(u.href,{p,t:Date.now()+10000});p.catch(()=>ch.delete(u.href))},100)});$5(dc,"pointerout",()=>clearTimeout(hv));$5(W,"popstate",()=>vi($10(W.location.href),0));$5(dc,"submit",async e=>{let fm=e.target;if(e.defaultPrevented||!fm.matches("form["+$9+"action]")||$6(fm,"["+$9+"native]")||$3(e.submitter,$9+"native")||fm.method!=="post")return;let u=$10(fm.action,W.location.href);if(u.origin!==W.location.origin||!u.pathname.startsWith("/__actions/"))return;e.preventDefault();if($3(fm,"aria-busy"))return;let fd=new W.FormData(fm,e.submitter),rp=$4(fm,"[role=alert]");fm.setAttribute("aria-busy","true");let s=++sq;try{let r=await W.fetch(u,{method:"POST",redirect:"error",body:new URLSearchParams(fd),headers:{"X-Shimu-Nav":"1",Accept:"application/json","X-CSRF-Token":fd.get("_kd_csrf")||""}});if(s!==sq)return;let j=await r.json();if(!r.ok){if(rp)rp.textContent=j.error||"Unable to save.";fm.elements.namedItem(j.field)?.focus();return}ch.clear();let tg=$10(r.headers.get("X-Shimu-Redirect")||j.redirect,W.location.href);$2(tg.origin===W.location.origin);await vi(tg)}catch{if(rp)rp.textContent="Could not confirm the change. Reload before retrying."}finally{fm.removeAttribute("aria-busy")}});return vi`,
				l(0), l(1), g(2), g(6), g(3), g(8), g(9), fnRef("swapPage"), fnRef("managedLink"), g(11), g(10),
			)},
		},
	}

	// export async function boot(W = window, O)
	fnBoot := &ir.Func{
		Name:       "boot",
		ExportName: "boot",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Params: []ir.Local{
			{ID: 0, Name: "W", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "O", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.JSIntrinsic{
				Name: "js_async",
				Args: []ir.Expr{jsRaw(
					`let W=$0||window,O=$1,r=await W.fetch(O?.wasmURL||"/client.wasm");if(!r.ok)throw Error("island fetch failed");let md=await WebAssembly.compileStreaming(r);$2(!WebAssembly.Module.imports(md).length);let br=$3((await WebAssembly.instantiate(md,{})).exports,W.document);$4(W,br,O);return br`,
					l(0), l(1), g(2), fnRef("createBridge"), fnRef("connectLive"),
				)},
				Ty: ir.TyAny,
			}},
		},
	}

	// export function connectLive(W, Br, O)
	// Lazy-loads the KGPU v2 module ONLY when [data-shimu-scene] exists (initial
	// load or after swapPage). On island-only pages gpu.js is never loaded.
	fnLive := &ir.Func{
		Name:       "connectLive",
		ExportName: "connectLive",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Params: []ir.Local{
			{ID: 0, Name: "W", Type: ir.TyAny, IsParam: true},
			{ID: 1, Name: "Br", Type: ir.TyAny, IsParam: true},
			{ID: 2, Name: "O", Type: ir.TyAny, IsParam: true},
		},
		Ret: ir.TyAny,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`let W=$0,Br=$1,O=$2,dc=W.document,cv,pl,ld,gm,ws,es,rt,qu=Promise.resolve(),gn=0,sh=on=>{if(cv)cv.hidden=!on;let fb=$3(dc,"["+$8+"fallback]");if(fb)fb.hidden=on},er=e=>{sh(0);let x=$3(dc,"["+$8+"status]");if(x)x.textContent=e.message},gl=()=>{if(!gm)gm=(O?.loadGPU||(u=>import(u)))(O?.gpuURL||$4($3(dc,"script["+$8+"boot]"),$8+"gpu")||$9("./gpu.js",import.meta.url).href).catch(e=>{gm=0;throw e});return gm},rd=(pk,as)=>{if(!pl&&!ld)return;let fr=Br.frame(pk),id=gn;if(fr)qu=qu.then(async()=>{if(ld)await ld;if(id!==gn||!pl)return;let n=as!==undefined?await pl.replayWithTextureAsset(fr,as):await pl.replay(fr);if(id!==gn)return;if(n!==fr.length)throw Error("WebGPU replay failed");sh(1)}).catch(e=>{if(id===gn)er(e)})},mt=()=>{let nx=$3(dc,"canvas["+$8+"scene]")||$3(dc,"["+$8+"scene]");if(nx===cv){if(cv)Br.event(0,cv.dataset.shimuInit||"");return}let id=++gn;clearTimeout(rt);es?.close();ws?.close();pl?.close();pl=ld=es=ws=null;cv=nx;if(!cv)return;Br.resetGPU();Br.event(0,cv.dataset.shimuInit||"");if(W.navigator?.gpu)ld=gl().then(m=>{if(id===gn)pl=m.createGPUPlayer({canvas:cv,onGPUError:e=>{if(id===gn)er(e)}})},e=>{if(id===gn)er(e)});else er(Error("WebGPU unavailable. Live controls still work."));let cn=()=>{let u=$9("/ws",W.location.href);u.protocol=u.protocol==="https:"?"wss:":"ws:";let s=ws=new W.WebSocket(u);s.binaryType="arraybuffer";s.onmessage=e=>{if(id!==gn)return;typeof e.data==="string"?Br.event(2,e.data):rd(e.data)};s.onclose=()=>{if(id===gn)rt=setTimeout(cn,2000)}};if(W.WebSocket)cn();if(W.EventSource){es=new W.EventSource("/events");$6(es,"presence",e=>{if(id===gn)Br.event(3,e.data)});$6(es,"scene",e=>{if(id===gn)rd(Uint8Array.from(atob(e.data),x=>x.charCodeAt(0)))})}};$6(dc,"click",e=>{let bt=$7(e.target,"["+$8+"event],[data-kd-on-click]");if(!bt||$7(bt,"["+$8+"native]"))return;let nm=bt.dataset.shimuEvent||bt.dataset.kdOnClick;Br.event(1,nm);rd(new Uint8Array);if(ws?.readyState===1)ws.send(nm)});$5(W,mt);mt();return mt`,
				l(0), l(1), l(2), g(3), g(5), fnRef("navigation"), g(8), g(9), g(11), g(10),
			)},
		},
	}

	// ESM auto-boot guard (inlined at module bottom by emit/js).
	fnInit := &ir.Func{
		Name:       "__init",
		ExportName: "__init",
		Pub:        true,
		Targets:    ir.TargetJS,
		Uses:       usesDOM,
		Ret:        ir.TyVoid,
		Body: []ir.Stmt{
			&ir.Eval{Expr: jsRaw(
				`typeof window!=="undefined"&&$0(document,"script["+$2+"boot]")&&$1().catch(e=>console.error(e))`,
				g(3), fnRef("boot"), g(11),
			)},
		},
	}

	m.Funcs = []*ir.Func{
		fnDead,
		fnApply,
		fnBridge,
		fnLink,
		fnSwap,
		fnNav,
		fnBoot,
		fnLive,
		fnInit,
	}
	return m
}
