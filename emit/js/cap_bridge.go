package js

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

// CapMask identifies which Plan 9 browser capability trees are active in a module.
type CapMask uint8

const (
	CapNav CapMask = 1 << iota // /nav (managed navigation, prefetch, view transitions)
	CapDOM                     // /dom (word-aligned binary Fid patches + 24B GSXM mailboxes + events)
	CapGPU                     // /gpu (zero-copy WebGPU buffers, pipelines, compute & render passes)
	CapAll = CapNav | CapDOM | CapGPU
)

// Binary /dom stream opcodes (4-byte word-aligned linear-memory stream).
const (
	DomOpSetText     = 0x01
	DomOpSetAttr     = 0x02
	DomOpRemoveAttr  = 0x03
	DomOpInsertNode  = 0x04
	DomOpRemoveNode  = 0x05
	DomOpAddListener = 0x06

	DomNodeHTML = 1
	DomNodeSVG  = 2
	DomNodeText = 3
)

// Binary /gpu resource & pass stream opcodes.
const (
	GpuStreamV1        = 1
	GpuStreamV2        = 2
	GpuCtlNegotiateABI = 1
	GpuCtlSubmitFrame  = 2
	GpuCtlResetEpoch   = 3
	GpuMagicV2         = 0x5550474B // KGPU, little-endian
	GpuHeaderBytesV2   = 96

	GpuResBuffer      = 0x10
	GpuResShader      = 0x11
	GpuResPipeline    = 0x12
	GpuResBindGroup   = 0x13
	GpuResTextureView = 0x14
	GpuResTexture     = 0x15
	GpuResSampler     = 0x16
	GpuResRelease     = 0x17
	GpuResSurfaceView = 0x18

	GpuOpBeginRenderPass     = 0x20
	GpuOpSetPipeline         = 0x21
	GpuOpSetBindGroup        = 0x22
	GpuOpSetVertexBuffer     = 0x23
	GpuOpDraw                = 0x24
	GpuOpEndPass             = 0x25
	GpuOpBeginComputePass    = 0x26
	GpuOpDispatch            = 0x27
	GpuOpSubmit              = 0x28
	GpuOpSetIndexBuffer      = 0x29
	GpuOpDrawIndexed         = 0x2A
	GpuOpDrawIndirect        = 0x2B
	GpuOpDrawIndexedIndirect = 0x2C
	GpuOpSetViewport         = 0x2D
	GpuOpSetScissor          = 0x2E
	GpuOpDispatchIndirect    = 0x2F
	GpuOpWriteBuffer         = 0x30
	GpuOpWriteTexture        = 0x31
	GpuOpBarrier             = 0x32
	GpuOpCopyTextureToBuffer = 0x33
	GpuOpSetStencilReference = 0x34
)

// CollectCapabilities determines the minimal Plan 9 browser capability mask required
// by mod (Dead-Capability Elimination). If mod declares no explicit browser capability
// rows or mounts, CapAll is returned so standalone generic bridges support all mounts.
func CollectCapabilities(mod *ir.Module) (CapMask, []string) {
	if mod == nil {
		return CapAll, []string{"/nav:ctl", "/dom:rw", "/gpu:rw"}
	}
	var mask CapMask
	var names []string
	seen := make(map[string]bool)
	notePath := func(p string, mode ir.CapMode) {
		switch {
		case ir.CapPrefixSubsumes("/nav", p) || ir.CapPrefixSubsumes("/dom/nav", p):
			mask |= CapNav
		case ir.CapPrefixSubsumes("/dom", p):
			mask |= CapDOM
		case ir.CapPrefixSubsumes("/gpu", p):
			mask |= CapGPU
		default:
			return
		}
		lbl := p + ":" + mode.String()
		if !seen[lbl] {
			seen[lbl] = true
			names = append(names, lbl)
		}
	}

	for _, c := range mod.Caps {
		notePath(c.MountPath, ir.CapRW)
	}
	for _, fn := range mod.Funcs {
		for _, u := range fn.Uses {
			notePath(u.Path, u.Mode)
		}
	}
	for _, ex := range mod.Externs {
		for _, u := range ex.Uses {
			notePath(u.Path, u.Mode)
		}
		switch ex.ImportMod {
		case "p9_nav":
			mask |= CapNav
		case "p9_dom":
			mask |= CapDOM
		case "p9_gpu":
			mask |= CapGPU
		case "p9":
			if mask == 0 {
				mask = CapAll
			}
		}
	}

	if mask == 0 {
		return CapAll, []string{"/nav:ctl", "/dom:rw", "/gpu:rw"}
	}
	return mask, names
}

// EmitCapBridge emits a standalone dead-capability-eliminated Plan 9 `Fid` slab
// host bridge (`/nav`, `/dom`, `/gpu`) and typed WebAssembly instantiation glue.
func EmitCapBridge(mod *ir.Module, minify bool) ([]byte, error) {
	code, _, err := synthesizeCapBridgeJS(mod, false)
	if err != nil {
		return nil, err
	}
	if minify {
		code = MinifyES2022(code)
	}
	return []byte(code), nil
}

func synthesizeCapBridgeJS(rawMod *ir.Module, iife bool) (string, []string, error) {
	mask, capList := CollectCapabilities(rawMod)
	hasNav := (mask & CapNav) != 0
	hasDOM := (mask & CapDOM) != 0
	hasGPU := (mask & CapGPU) != 0

	var wasmMod *ir.Module
	if rawMod != nil {
		wasmMod = rawMod.DCE(ir.TargetWasm32)
	}

	scratchBase := uint32(ir.DefaultHostScratchBase)
	if rawMod != nil && rawMod.HostScratchBase > 0 {
		scratchBase = rawMod.HostScratchBase
	}

	var b strings.Builder
	w := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\n", args...)
	}

	expPrefix := "export "
	if iife {
		expPrefix = ""
	}

	w("%sfunction createCapBridge(cfg = {}) {", expPrefix)
	w("  const doc = cfg.doc || globalThis.document;")
	w(`  const td = new TextDecoder("utf-8", { ignoreBOM: true });`)
	w("  const fids = [null];")
	w("  const kinds = [0];")
	w("  const fidModes = [0];")
	w("  const free = [];")
	w("  let active = 0, blockedSinks = 0, deniedCaps = 0;")
	w("  const hasOwn = Object.prototype.hasOwnProperty;")
	w(`  const MODE_ORD = new Map([["none",0],["stat",1],["ro",2],["wo",3],["rw",4],["ctl",5]]);`)
	w("  const normMode = (m) => {")
	w(`    if (typeof m === "string") return MODE_ORD.has(m.toLowerCase()) ? MODE_ORD.get(m.toLowerCase()) : 4;`)
	w("    if (m === 0) return 2; if (m === 1) return 3; if (m === 2) return 4; if (m === 3) return 5;")
	w("    return 4;")
	w("  };")
	w("  const modeSubsumes = (have, need) => need === 0 || have === need || have === 5 || (have === 4 && need <= 4) || ((have === 2 || have === 3) && need === 1);")
	w("  const normPath = (p) => {")
	w(`    if (typeof p !== "string" || p.length === 0 || p.includes("\\0") || p[0] !== "/") return "";`)
	w(`    const parts = p.split("/").filter((s) => s.length > 0 && s !== ".");`)
	w(`    for (const s of parts) if (s === "..") return "";`)
	w(`    return "/" + parts.join("/");`)
	w("  };")
	w("  const pfxSubsumes = (parent, child) => parent === \"/\" || parent === child || child.startsWith(parent + \"/\");")
	// Default allowedCaps strictly mirrors the module's declared Plan 9 uses / CapDecl rows.
	var defaultCaps []string
	if rawMod != nil {
		seenCap := make(map[string]bool)
		addDef := func(p string, m ir.CapMode) {
			k := p + ":" + m.String()
			if seenCap[k] {
				return
			}
			seenCap[k] = true
			defaultCaps = append(defaultCaps, fmt.Sprintf("[%s,%d]", strconv.Quote(p), int(m)))
		}
		for _, fn := range rawMod.Funcs {
			for _, u := range fn.Uses {
				if ir.CapPrefixSubsumes("/nav", u.Path) || ir.CapPrefixSubsumes("/dom", u.Path) || ir.CapPrefixSubsumes("/gpu", u.Path) {
					addDef(u.Path, u.Mode)
				}
			}
		}
		for _, ex := range rawMod.Externs {
			for _, u := range ex.Uses {
				if ir.CapPrefixSubsumes("/nav", u.Path) || ir.CapPrefixSubsumes("/dom", u.Path) || ir.CapPrefixSubsumes("/gpu", u.Path) {
					addDef(u.Path, u.Mode)
				}
			}
		}
		if len(defaultCaps) == 0 {
			for _, c := range rawMod.Caps {
				m := ir.CapRW
				if ir.CapPrefixSubsumes("/nav", c.MountPath) {
					m = ir.CapCtl
				}
				addDef(c.MountPath, m)
			}
		}
	}
	if len(defaultCaps) == 0 {
		if hasDOM {
			defaultCaps = append(defaultCaps, `["/dom",4]`)
		}
		if hasGPU {
			defaultCaps = append(defaultCaps, `["/gpu",4]`)
		}
		if hasNav {
			defaultCaps = append(defaultCaps, `["/nav",5]`)
		}
	}
	fmt.Fprintf(&b, "  const DEFAULT_CAPS = [%s];\n", strings.Join(defaultCaps, ","))
	w("  const capList = [];")
	w("  const capSrc = hasOwn.call(cfg, \"allowedCaps\") && Array.isArray(cfg.allowedCaps) ? cfg.allowedCaps : DEFAULT_CAPS;")
	w("  for (const entry of capSrc) {")
	w("    const rawP = Array.isArray(entry) ? entry[0] : entry?.path;")
	w("    const rawM = Array.isArray(entry) ? entry[1] : entry?.mode;")
	w("    const np = normPath(rawP);")
	w("    if (!np) continue;")
	w("    const om = typeof rawM === \"number\" && Array.isArray(entry) ? rawM : normMode(rawM);")
	w("    capList.push(Object.freeze({ path: np, mode: om }));")
	w("  }")
	w("  const checkCap = (rawPath, needMode) => {")
	w("    const np = normPath(rawPath);")
	w("    if (!np) { deniedCaps++; return false; }")
	w("    let bestLen = -1, bestMode = 0;")
	w("    for (const c of capList) {")
	w("      if (pfxSubsumes(c.path, np) && (c.path.length > bestLen || (c.path.length === bestLen && c.mode > bestMode))) {")
	w("        bestLen = c.path.length; bestMode = c.mode;")
	w("      }")
	w("    }")
	w("    if (bestLen < 0 || !modeSubsumes(bestMode, needMode)) { deniedCaps++; return false; }")
	w("    return true;")
	w("  };")
	w("  const safeURL = (raw) => {")
	w(`    if (typeof raw !== "string") return false;`)
	w(`    let probe = "";`)
	w("    for (let i = 0; i < raw.length; i++) { const c = raw.charCodeAt(i); if (c > 32 && c !== 127) probe += raw[i]; }")
	w("    if (!probe) return true;")
	w(`    if (probe.startsWith("//") || probe.startsWith("\\\\")) return false;`)
	w(`    if (probe[0] === "/" || probe.startsWith("./") || probe.startsWith("../") || probe[0] === "#" || probe[0] === "?") return true;`)
	w(`    const col = probe.indexOf(":");`)
	w("    if (col < 0) return true;")
	w(`    const sl = probe.search(/[/?#]/);`)
	w("    if (sl >= 0 && sl < col) return true;")
	w(`    const sch = probe.slice(0, col).toLowerCase();`)
	w(`    return sch === "http" || sch === "https" || sch === "mailto" || sch === "tel";`)
	w("  };")
	w("  let mem = cfg.memory || null, wasmExp = null, rawBuf = null, u8 = null, u32 = null, dv = null;")
	fmt.Fprintf(&b, "  let sp = %d;\n", scratchBase)

	w("  const sync = () => {")
	w("    if (!mem) return;")
	w("    const buf = mem.buffer;")
	w("    if (buf !== rawBuf) {")
	w("      rawBuf = buf;")
	w("      u8 = new Uint8Array(buf);")
	w("      u32 = new Uint32Array(buf);")
	w("      dv = new DataView(buf);")
	w("    }")
	w("  };")
	w(`  const decStr = (ptr, len) => len === 0 ? "" : td.decode(new Uint8Array(rawBuf, ptr, len));`)

	// 1-indexed Plan 9 Fid slab allocator & recycler (exact O(1) active tracking even with sparse SlotFids)
	w("  const allocFid = (obj, kind, mode = 4) => {")
	w("    if (free.length > 0) { const id = free.pop(); fids[id] = obj; kinds[id] = kind; fidModes[id] = mode; active++; return id; }")
	w("    fids.push(obj); kinds.push(kind); fidModes.push(mode); active++; return fids.length - 1;")
	w("  };")
	w("  const putFid = (slot, obj, kind, mode = 4) => {")
	w("    if (slot === 0) return allocFid(obj, kind, mode);")
	w("    while (fids.length < slot) { free.push(fids.length); fids.push(null); kinds.push(0); fidModes.push(0); }")
	w("    if (fids.length === slot) { fids.push(obj); kinds.push(kind); fidModes.push(mode); active++; return slot; }")
	w("    if (fids[slot] === null) { const fi = free.indexOf(slot); if (fi >= 0) free.splice(fi, 1); active++; }")
	if hasDOM {
		w("    else { dropListeners(slot); }")
	}
	w("    fids[slot] = obj; kinds[slot] = kind; fidModes[slot] = mode; return slot;")
	w("  };")

	if hasDOM {
		w(`  const SVG_NS = "http://www.w3.org/2000/svg";`)
		w(`  const BOOL_SET = new Set(["disabled","checked","selected","hidden","readonly","required","open","multiple","muted","autoplay","controls","inert"]);`)
		w(`  const URL_ATTRS = new Set(["href","src","action","formaction","poster","xlink:href","data-gosx-action","cite","background"]);`)
		w(`  const BLOCKED_TAGS = new Set(["script","iframe","object","embed","base","meta","link","applet","frame","frameset"]);`)
		w(`  const BLOCKED_ATTRS = new Set(["srcdoc","xmlns","form"]);`)
		w(`  const TAG_RE = /^[a-z][a-z0-9-]*$/;`)
		w(`  const ATTR_RE = /^[a-z_:][a-z0-9_.:-]*$/;`)
		w("  const safeTag = (t) => {")
		w(`    const s = String(t || "").trim().toLowerCase();`)
		w("    if (!s || !TAG_RE.test(s) || BLOCKED_TAGS.has(s)) { blockedSinks++; return null; }")
		w("    return s;")
		w("  };")
		w("  const safeAttr = (k) => {")
		w(`    const s = String(k || "").trim().toLowerCase();`)
		w(`    if (!s || !ATTR_RE.test(s) || s.startsWith("on") || BLOCKED_ATTRS.has(s)) { blockedSinks++; return null; }`)
		w("    return s;")
		w("  };")
		w(`  const EVT_NAMES = Object.freeze(["","click","input","change","submit","keydown","pointerdown","pointermove","pointerup"]);`)
		w("  const listeners = [];")
		w("  let savedFocus = null, savedMorph = null;")
		w("  const persistKey = (el) => el?.getAttribute?.(\"data-kd-persist\") || el?.getAttribute?.(\"data-gosx-persist\") || \"\";")
		w("  const captureMorph = (root) => {")
		w("    const ae = doc && doc.activeElement ? doc.activeElement : null;")
		w("    const win = cfg.win || globalThis;")
		w("    const persisted = new Map();")
		w("    if (root && root.querySelectorAll) {")
		w("      for (const el of root.querySelectorAll(\"[data-kd-persist],[data-gosx-persist]\")) {")
		w("        const pk = persistKey(el);")
		w("        if (pk) persisted.set(pk, el);")
		w("      }")
		w("    }")
		w("    return {")
		w("      focusEl: ae,")
		w("      focusId: ae?.id || \"\",")
		w("      selStart: typeof ae?.selectionStart === \"number\" ? ae.selectionStart : null,")
		w("      selEnd: typeof ae?.selectionEnd === \"number\" ? ae.selectionEnd : null,")
		w("      selDir: ae?.selectionDirection || undefined,")
		w("      scrollX: typeof win?.scrollX === \"number\" ? win.scrollX : 0,")
		w("      scrollY: typeof win?.scrollY === \"number\" ? win.scrollY : 0,")
		w("      persisted,")
		w("    };")
		w("  };")
		w("  const restoreMorph = (st, root) => {")
		w("    if (!st) return;")
		w("    if (st.persisted && st.persisted.size > 0 && root && root.querySelectorAll) {")
		w("      for (const slot of root.querySelectorAll(\"[data-kd-persist],[data-gosx-persist]\")) {")
		w("        const pk = persistKey(slot), prev = pk ? st.persisted.get(pk) : null;")
		w("        if (prev && prev !== slot && slot.parentNode?.replaceChild) slot.parentNode.replaceChild(prev, slot);")
		w("      }")
		w("    }")
		w("    const tgt = (st.focusEl && st.focusEl.isConnected !== false) ? st.focusEl : (st.focusId && doc?.getElementById ? doc.getElementById(st.focusId) : null);")
		w("    if (tgt && typeof tgt.focus === \"function\") {")
		w("      try { tgt.focus({ preventScroll: true }); } catch { tgt.focus(); }")
		w("      if (st.selStart !== null && st.selEnd !== null) {")
		w("        try { tgt.setSelectionRange?.(st.selStart, st.selEnd, st.selDir); } catch {}")
		w("      }")
		w("    }")
		w("    const win = cfg.win || globalThis;")
		w("    if (typeof win?.scrollTo === \"function\") {")
		w("      try { win.scrollTo({ top: st.scrollY, left: st.scrollX, behavior: \"instant\" }); } catch { win.scrollTo(st.scrollX, st.scrollY); }")
		w("    }")
		w("  };")
		w("  const dropListeners = (fd) => {")
		w("    const ls = listeners[fd];")
		w("    if (ls) { for (const r of ls) r[0].removeEventListener(r[1], r[2], r[3]); listeners[fd] = null; }")
		w("  };")
		w("  const setDomAttr = (el, k, v) => {")
		w("    const name = safeAttr(k);")
		w("    if (!name) return false;")
		w(`    if (URL_ATTRS.has(name) && !safeURL(String(v))) { blockedSinks++; return false; }`)
		w(`    if (name === "style" && /javascript:|expression\s*\(|@import|behavior\s*:/i.test(String(v))) { blockedSinks++; return false; }`)
		w(`    if (name === "value") { el.value = v; return true; }`)
		w(`    if (BOOL_SET.has(name)) { el.setAttribute(name, ""); el[name === "readonly" ? "readOnly" : name] = true; return true; }`)
		w("    el.setAttribute(name, v); return true;")
		w("  };")
		w("  const remDomAttr = (el, k) => {")
		w("    const name = safeAttr(k);")
		w("    if (!name) return false;")
		w("    el.removeAttribute(name);")
		w(`    if (name === "value") { el.value = ""; }`)
		w(`    else if (BOOL_SET.has(name)) { el[name === "readonly" ? "readOnly" : name] = false; }`)
		w("    return true;")
		w("  };")

		// Support GoSX 24-byte GSXM (0x4d585347, v1, ABIVersion=5) mailboxes directly in linear memory or Uint8Array!
		w("  const applyGsxmBytes = (view, u8v, baseOff, byteLen) => {")
		w("    if (byteLen < 24 || view.getUint32(baseOff, true) !== 0x4d585347 || view.getUint16(baseOff + 4, true) !== 1) return -22;")
		w("    const op = view.getUint16(baseOff + 6, true), payLen = view.getUint32(baseOff + 12, true);")
		w("    if (24 + payLen !== byteLen) return -22;")
		w("    if (op === 2) return 0;") // Ping
		w("    let pos = baseOff + 24;")
		w("    const rdStr = () => { const n = view.getUint32(pos, true); pos += 4; const s = n === 0 ? \"\" : td.decode(new Uint8Array(view.buffer, view.byteOffset + pos, n)); pos += n; return s; };")
		w("    if (op === 1) {") // Handshake (ABIVersion = 5)
		w("      const abi = view.getUint32(pos, true), mask = view.getUint32(pos + 4, true), mbVer = view.getUint16(pos + 8, true); pos += 10;")
		w("      const variant = rdStr(), manifestHash = rdStr();")
		w("      return abi === 5 && mbVer === 1 && variant ? mask : -22;")
		w("    }")
		w("    if (op !== 3) return -22;") // Patches
		w("    const islandID = rdStr(), count = view.getUint32(pos, true); pos += 4;")
		w("    const wrap = doc && doc.getElementById ? doc.getElementById(islandID) : null;")
		w("    if (!wrap) return 0;")
		w("    const root = wrap.firstElementChild || wrap;")
		w("    const effKids = (n) => { const out = []; for (let i = 0; i < n.childNodes.length; i++) { const c = n.childNodes[i]; if (c.nodeType === 1 || c.nodeType === 3) out.push(c); } return out; };")
		w("    const walkPath = (p) => { if (!p) return root; let cur = root; for (const seg of p.split(\"/\")) { const kids = effKids(cur); cur = kids[+seg]; if (!cur) return null; } return cur; };")
		w("    for (let i = 0; i < count; i++) {")
		w("      const kind = u8v[pos++], path = rdStr(), tag = rdStr(), text = rdStr(), attr = rdStr();")
		w("      const cc = view.getUint32(pos, true); pos += 4 + cc * 4;")
		w("      const target = walkPath(path);")
		w("      if (!target) continue;")
		w("      if (kind === 0 || kind === 9) target.textContent = text;")
		w("      else if (kind === 1 || kind === 10) setDomAttr(target, attr, text);")
		w("      else if (kind === 2 || kind === 11) remDomAttr(target, attr);")
		w("      else if (kind === 3) { const st = safeTag(tag); if (!st) continue; const el = st === \"svg\" || target.namespaceURI === SVG_NS ? doc.createElementNS(SVG_NS, st) : doc.createElement(st); if (text) el.textContent = text; target.appendChild(el); }")
		w("      else if (kind === 4) target.appendChild(doc.createTextNode(text));")
		w("      else if (kind === 5 && target.parentNode) target.parentNode.removeChild(target);")
		w("      else if (kind === 8) target.value = text;")
		w("    }")
		w("    return count;")
		w("  };")
	}

	w("  const releaseFid = (fd) => {")
	w("    if (fd <= 0 || fd >= fids.length || fids[fd] === null) return -1;")
	if hasDOM {
		w("    dropListeners(fd);")
	}
	w("    fids[fd] = null; kinds[fd] = 0; fidModes[fd] = 0; free.push(fd); active--; return 0;")
	w("  };")

	if hasDOM {
		w("  const domOpen = (parentFd, pathPtr, pathLen, flags) => {")
		w("    sync();")
		w("    const spec = decStr(pathPtr, pathLen), base = parentFd > 0 ? fids[parentFd] : doc;")
		w("    if (!base) return 0;")
		w("    const capPath = spec[0] === \"/\" ? spec : \"/dom/\" + (spec[0] === \"#\" ? spec.slice(1) : spec);")
		w("    const reqMode = flags === 0 ? 2 : 4;")
		w("    if (!checkCap(capPath, reqMode)) return -13;")
		w("    let el = null;")
		w("    if (flags === 0) el = spec[0] === \"#\" && doc.getElementById ? doc.getElementById(spec.slice(1)) : base.querySelector?.(spec);")
		w("    else if (flags === 2) { const st = safeTag(spec); el = st ? doc.createElementNS(SVG_NS, st) : null; }")
		w("    else if (flags === 3) el = doc.createTextNode(spec);")
		w("    else { const st = safeTag(spec); el = st ? doc.createElement(st) : null; }")
		w("    return el ? allocFid(el, 1, reqMode) : 0;")
		w("  };")

		w("  const domWrite = (rootFd, streamPtr, streamLen) => {")
		w("    sync();")
		w("    if (rootFd > 0 && !modeSubsumes(fidModes[rootFd] || 0, 3)) { deniedCaps++; return -13; }")
		w("    if (streamLen >= 24 && dv.getUint32(streamPtr, true) === 0x4d585347) return applyGsxmBytes(dv, u8, streamPtr, streamLen);")
		w("    let wIdx = streamPtr >>> 2, wEnd = (streamPtr + streamLen) >>> 2, count = 0;")
		w("    while (wIdx < wEnd) {")
		w("      const w0 = u32[wIdx];")
		w("      switch (w0 & 255) {")
		w("        case 1: { const n = fids[u32[wIdx + 1]]; if (n) n.textContent = decStr(u32[wIdx + 2], w0 >>> 16); wIdx += 3; break; }")
		w("        case 2: { const el = fids[u32[wIdx + 1]]; if (el) setDomAttr(el, decStr(u32[wIdx + 2], (w0 >>> 8) & 255), decStr(u32[wIdx + 3], w0 >>> 16)); wIdx += 4; break; }")
		w("        case 3: { const el = fids[u32[wIdx + 1]]; if (el) remDomAttr(el, decStr(u32[wIdx + 2], (w0 >>> 8) & 255)); wIdx += 3; break; }")
		w("        case 4: { const nk = (w0 >>> 8) & 255, lbl = decStr(u32[wIdx + 4], w0 >>> 16), par = fids[u32[wIdx + 1]], slot = u32[wIdx + 2], bef = u32[wIdx + 3]; let ch = null; if (nk === 3) ch = doc.createTextNode(lbl); else { const st = safeTag(lbl); if (st) ch = nk === 2 ? doc.createElementNS(SVG_NS, st) : doc.createElement(st); } if (ch) { putFid(slot, ch, 1, 4); if (par) { if (bef > 0 && fids[bef]) par.insertBefore(ch, fids[bef]); else par.appendChild(ch); } } wIdx += 5; break; }")
		w("        case 5: { const tid = u32[wIdx + 1], n = fids[tid]; if (n && n.parentNode) n.parentNode.removeChild(n); releaseFid(tid); wIdx += 2; break; }")
		w("        case 6: { const evC = (w0 >>> 8) & 255, fl = w0 >>> 16, tid = u32[wIdx + 1], hid = u32[wIdx + 2], el = fids[tid], evN = evC > 0 && evC < EVT_NAMES.length ? EVT_NAMES[evC] : \"\"; if (el && evN) { const cap = (fl & 2) !== 0, fn = (e) => { if ((fl & 1) !== 0 && e.preventDefault) e.preventDefault(); wasmExp?.on_dom_event?.(tid, evC, hid, e.clientX || 0, e.clientY || 0); }; el.addEventListener(evN, fn, cap); (listeners[tid] || (listeners[tid] = [])).push([el, evN, fn, cap]); } wIdx += 3; break; }")
		w("        default: return -1;")
		w("      }")
		w("      count++;")
		w("    }")
		w("    return count;")
		w("  };")

		w("  const domCtl = (fd, cmd) => {")
		w("    const root = fd > 0 ? fids[fd] : doc;")
		w("    if (cmd === 1) { savedFocus = doc && doc.activeElement; savedMorph = captureMorph(root); return 0; }")
		w("    if (cmd === 2) { if (savedMorph) { restoreMorph(savedMorph, root); savedMorph = null; } else savedFocus?.focus?.(); return 0; }")
		w("    if (cmd === 4) { const n = fids[fd]; return n && n.childNodes ? n.childNodes.length : -1; }")
		w("    return 0;")
		w("  };")
	}

	if hasGPU {
		w("  let gpuDev = cfg.gpuDevice || null, gpuBufs = cfg.gpuBuffers || [], gpuEnc = null, gpuPass = null;")
		w("  const gpuOpen = (devFd, kind, descPtr, descLen) => {")
		w("    sync();")
		w("    const dev = devFd > 0 ? fids[devFd] : gpuDev;")
		w("    if (!dev) return 0;")
		w("    const wIdx = descPtr >>> 2, w0 = descLen >= 4 ? u32[wIdx] : 0;")
		w("    switch (kind) {")
		w("      case 16: return allocFid(dev.createBuffer({ size: w0, usage: u32[wIdx + 1] }), 3);")
		w("      case 17: return allocFid(dev.createShaderModule({ code: decStr(w0, u32[wIdx + 1]) }), 4);")
		// The 4-word pipeline descriptor remains valid. An optional blend flag
		// and packed float layouts follow it (step mode, attribute count,
		// component counts). Locations advance across all vertex slots.
		w(`      case 18: {`)
		w(`        if (descLen < 16 || ((descPtr | descLen) & 3) || (descPtr >>> 0) + descLen > rawBuf.byteLength) return 0;`)
		w(`        const vsP = u32[wIdx + 1], fsP = u32[wIdx + 2], pk = u32[wIdx + 3];`)
		w(`        const vsL = pk & 255, fsL = (pk >>> 8) & 255;`)
		w(`        if (vsP + vsL > rawBuf.byteLength || (fsL !== 0 && fsP + fsL > rawBuf.byteLength)) return 0;`)
		w(`        const mod = fids[w0], vsE = decStr(vsP, vsL);`)
		w(`        if (fsL === 0) return allocFid(dev.createComputePipeline({ layout: "auto", compute: { module: mod, entryPoint: vsE } }), 4);`)
		w(`        const vertex = { module: mod, entryPoint: vsE }, target = { format: ((pk >>> 16) & 255) === 1 ? "rgba8unorm" : "bgra8unorm" };`)
		w(`        if (descLen > 16) {`)
		w(`          const end = wIdx + descLen / 4, blend = u32[wIdx + 4];`)
		w(`          if (blend > 1 || descLen < 32) return 0;`)
		w(`          if (blend) target.blend = { color: { srcFactor: "src-alpha", dstFactor: "one-minus-src-alpha" }, alpha: { srcFactor: "one", dstFactor: "one-minus-src-alpha" } };`)
		w(`          vertex.buffers = [];`)
		w(`          let location = 0;`)
		w(`          for (let i = wIdx + 5; i < end;) {`)
		w(`            if (end - i < 2 || vertex.buffers.length >= 8) return 0;`)
		w(`            const mode = u32[i++], count = u32[i++], attributes = [];`)
		w(`            if (mode > 1 || count === 0 || count > end - i || location + count > 16) return 0;`)
		w(`            let stride = 0;`)
		w(`            for (let a = 0; a < count; a++) {`)
		w(`              const n = u32[i++];`)
		w(`              if (n < 1 || n > 4) return 0;`)
		w(`              attributes.push({ shaderLocation: location++, offset: stride, format: n === 1 ? "float32" : "float32x" + n });`)
		w(`              stride += 4 * n;`)
		w(`            }`)
		w(`            vertex.buffers.push({ arrayStride: stride, stepMode: mode ? "instance" : "vertex", attributes });`)
		w(`          }`)
		w(`        }`)
		w(`        return allocFid(dev.createRenderPipeline({ layout: "auto", vertex, fragment: { module: mod, entryPoint: decStr(fsP, fsL), targets: [target] }, primitive: { topology: (pk >>> 24) === 1 ? "line-list" : "triangle-list" } }), 4);`)
		w(`      }`)
		w("      case 19: { const pl = fids[w0], pk = u32[wIdx + 4]; return allocFid(dev.createBindGroup({ layout: pl.getBindGroupLayout(pk & 65535), entries: [{ binding: pk >>> 16, resource: { buffer: fids[u32[wIdx + 1]], offset: u32[wIdx + 2], size: u32[wIdx + 3] } }] }), 4); }")
		w("      case 20: { const cv = fids[w0]; const vw = cv && cv.getContext ? cv.getContext(\"webgpu\").getCurrentTexture().createView() : dev.createTexture({ size: [1, 1], format: u32[wIdx + 1] === 1 ? \"rgba8unorm\" : \"bgra8unorm\", usage: 16 }).createView(); return allocFid(vw, 4); }")
		w("      default: return 0;")
		w("    }")
		w("  };")

		w(`  const gpuPlayer = cfg.gpuPlayer || null;
  const gpuMagicV2 = 0x%X, gpuHeaderBytesV2 = %d;
  let gpuCrcTable;
  const gpuCRC32C = (bytes) => {
    if (!gpuCrcTable) {
      gpuCrcTable = new Uint32Array(256);
      for (let i = 0; i < 256; i++) {
        let c = i;
        for (let j = 0; j < 8; j++) c = (c >>> 1) ^ ((c & 1) ? 0x82F63B78 : 0);
        gpuCrcTable[i] = c;
      }
    }
    let crc = -1;
    for (let i = 0; i < bytes.length; i++) {
      const b = i >= 56 && i < 60 ? 0 : bytes[i];
      crc = (crc >>> 8) ^ gpuCrcTable[(crc ^ b) & 255];
    }
    return ~crc >>> 0;
  };
  const validateGpuV2Header = (bytes) => {
    const n = bytes.byteLength;
    if (n < gpuHeaderBytesV2 || (n & 15) !== 0) return false;
    const h = new DataView(bytes.buffer, bytes.byteOffset, n);
    const word = (offset) => h.getUint32(offset, true);
    const bulkOffset = word(40);
    const commandEnd = gpuHeaderBytesV2 + word(36);
    return word(0) === gpuMagicV2 && h.getUint16(4, true) === %d &&
      h.getUint16(6, true) === gpuHeaderBytesV2 && word(8) === n &&
      (word(12) & ~7) === 0 && word(60) === 0 && word(32) === gpuHeaderBytesV2 &&
      bulkOffset === Math.ceil(commandEnd / 16) * 16 && bulkOffset + word(44) === n &&
      word(56) === gpuCRC32C(bytes);
  };`, GpuMagicV2, GpuHeaderBytesV2, GpuStreamV2)

		w("  const gpuWrite = (targetFd, dataPtr, dataLen, dstOff = 0) => {")
		w("    sync();")
		w("    const target = fids[targetFd]; if (!target) return -1;")
		w("    const k = kinds[targetFd];")
		w(`    if (!modeSubsumes(fidModes[targetFd] || 0, 3)) { deniedCaps++; return -13; }
    if (!u8 || (dataPtr >>> 0) !== dataPtr || (dataLen >>> 0) !== dataLen ||
        dataPtr + dataLen > u8.byteLength) return -14;
    if (k === 7 || (k === 2 && dataLen >= 4 && dv.getUint32(dataPtr, true) === gpuMagicV2)) {
      const view = u8.subarray(dataPtr, dataPtr + dataLen);
      if (!validateGpuV2Header(view)) return -22;
      if (!gpuPlayer) return -95;
      try {
        const result = gpuPlayer.replay(view, { memory: mem, ptr: dataPtr, len: dataLen });
        return typeof result === "number" && result < 0 ? result : dataLen;
      } catch { return -5; }
    }`)
		w("    if (k === 3) { gpuDev.queue.writeBuffer(target, Number(dstOff), rawBuf, dataPtr, dataLen); return dataLen; }")
		w("    if (k !== 2 || !gpuDev) return -1;")
		w("    let wIdx = dataPtr >>> 2, wEnd = (dataPtr + dataLen) >>> 2, count = 0;")
		w("    while (wIdx < wEnd) {")
		w("      const w0 = u32[wIdx];")
		w("      switch (w0 & 255) {")
		w("        case 32: { if (!gpuEnc) gpuEnc = gpuDev.createCommandEncoder(); const c = u32[wIdx + 2]; gpuPass = gpuEnc.beginRenderPass({ colorAttachments: [{ view: fids[u32[wIdx + 1]], loadOp: ((w0 >>> 8) & 255) === 1 ? \"load\" : \"clear\", storeOp: \"store\", clearValue: { r: (c & 255) / 255, g: ((c >>> 8) & 255) / 255, b: ((c >>> 16) & 255) / 255, a: (c >>> 24) / 255 } }] }); wIdx += 3; break; }")
		w("        case 33: gpuPass.setPipeline(fids[u32[wIdx + 1]]); wIdx += 2; break;")
		w("        case 34: gpuPass.setBindGroup((w0 >>> 8) & 255, fids[u32[wIdx + 1]]); wIdx += 2; break;")
		w("        case 35: gpuPass.setVertexBuffer((w0 >>> 8) & 255, fids[u32[wIdx + 1]], u32[wIdx + 2], u32[wIdx + 3]); wIdx += 4; break;")
		w("        case 36: gpuPass.draw(u32[wIdx + 1], u32[wIdx + 2], u32[wIdx + 3], u32[wIdx + 4]); wIdx += 5; break;")
		w("        case 37: gpuPass.end(); gpuPass = null; wIdx += 1; break;")
		w("        case 38: if (!gpuEnc) gpuEnc = gpuDev.createCommandEncoder(); gpuPass = gpuEnc.beginComputePass(); wIdx += 1; break;")
		w("        case 39: gpuPass.dispatchWorkgroups(u32[wIdx + 1], u32[wIdx + 2], u32[wIdx + 3]); wIdx += 4; break;")
		w("        case 40: if (gpuEnc) { gpuDev.queue.submit([gpuEnc.finish()]); gpuEnc = null; } wIdx += 1; break;")
		w("        default: return -1;")
		w("      }")
		w("      count++;")
		w("    }")
		w("    return count;")
		w("  };")

		w(`  const gpuCtl = (fd, cmd, arg = 0) => {
    if (cmd === %d) return gpuPlayer ? %d : %d;
    if (cmd === %d && gpuEnc && gpuDev) {
      gpuDev.queue.submit([gpuEnc.finish()]);
      gpuEnc = null;
      return 1;
    }
    if (cmd === %d) {
      if (!gpuPlayer?.reset) return -95;
      try {
        const result = gpuPlayer.reset(arg >>> 0);
        return typeof result === "number" && result < 0 ? result : 0;
      } catch { return -5; }
    }
    return 0;
  };`, GpuCtlNegotiateABI, GpuStreamV2, GpuStreamV1, GpuCtlSubmitFrame, GpuCtlResetEpoch)
		w("  const gpuClose = (fd) => { const o = fids[fd]; if (!o) return -1; o.destroy?.(); return releaseFid(fd); };")
	}

	if hasNav {
		w("  const navHost = cfg.nav || globalThis.__gosx_nav || null;")
		w("  const navOpen = (pPtr, pLen, fl) => { sync(); const p = decStr(pPtr, pLen); const req = normMode(fl); if (!checkCap(p, req)) return -13; return allocFid({ path: p, flags: fl }, 5, req); };")
		w("  const navCtl = (_fd, cmd, aPtr, aLen) => {")
		w("    sync();")
		w("    const url = decStr(aPtr, aLen), h = navHost || globalThis.__gosx_nav;")
		w("    if (!checkCap(\"/nav\", cmd === 1 ? 2 : 5)) return -13;")
		w("    if (!safeURL(url)) { blockedSinks++; return -13; }")
		w("    if (!h) return -1;")
		w("    if (cmd === 1) { if (h.prefetched) { if (h.prefetched instanceof Set) h.prefetched.add(url); else if (h.prefetched instanceof Map) h.prefetched.set(url, 1); else if (!hasOwn.call(Object.prototype, url)) h.prefetched[url] = 1; } return 0; }")
		w("    if (cmd === 2 || cmd === 4) { h.go?.(null, (rt) => rt.navigate?.(url, null, cmd)); return 0; }")
		w("    return -1;")
		w("  };")
	}

	// Unified 9P path dispatcher `p9` (`open`, `write`, `ctl`, `clunk`) + typed module mounts
	w("  const p9Open = (pathPtr, pathLen, mode = 0) => {")
	w("    sync();")
	w("    const p = decStr(pathPtr, pathLen);")
	w("    const req = normMode(mode);")
	w("    if (!checkCap(p, req)) return -13;")
	if hasGPU {
		w(`    if (p.startsWith("/gpu/buf/")) { const bi = +p.slice(9); return hasOwn.call(gpuBufs, bi) ? allocFid(gpuBufs[bi], 3, req) : -2; }`)
		w(`    if (p === "/gpu" || p === "/gpu/cmd") return allocFid(gpuDev || { path: p }, 2, req);`)
		w(`    if (p === "/gpu/submit") return allocFid({ path: p }, 7, req);`)
	}
	if hasDOM {
		w(`    if (p.startsWith("/dom/island/")) return allocFid({ islandPath: p }, 6, req);`)
		w(`    if (p.startsWith("/dom/#")) { const spec = p.slice(5); const el = doc?.getElementById?.(spec.slice(1)); return el ? allocFid(el, 1, req) : 0; }`)
		w(`    if (p.startsWith("/dom/")) return allocFid({ domPath: p }, 6, req);`)
	}
	if hasNav {
		w(`    if (p.startsWith("/nav") || p === "/dom/nav") return allocFid({ navPath: p, mode: req }, 5, req);`)
	}
	w("    return -2;")
	w("  };")

	w("  const p9Write = (fid, ptr, len, off = 0) => {")
	w("    sync();")
	w("    if (fid <= 0 || fid >= fids.length || fids[fid] === null) return -9;")
	w("    if (!modeSubsumes(fidModes[fid] || 0, 3)) { deniedCaps++; return -13; }")
	w("    const k = kinds[fid];")
	if hasGPU {
		w("    if (k === 2 || k === 3 || k === 7) return gpuWrite(fid, ptr, len, off);")
	}
	if hasDOM {
		w("    if (k === 1 || k === 6) return domWrite(fid, ptr, len);")
	}
	w("    return -9;")
	w("  };")

	w("  const viewSlice = (packed) => { sync(); const b = BigInt(packed); return new Uint8Array(rawBuf, Number(b & 0xffffffffn), Number(b >> 32n)); };")
	w("  const pushSlice = (src) => {")
	w("    sync();")
	w("    const bytes = typeof src === \"string\" ? new TextEncoder().encode(src) : src;")
	w("    const ptr = (sp + 7) & ~7;")
	w("    u8.set(bytes, ptr);")
	w("    sp = ptr + bytes.byteLength;")
	w("    return (BigInt(bytes.byteLength) << 32n) | BigInt(ptr);")
	w("  };")

	w("  const imports = {")
	if wasmMod != nil {
		if ops := wasm32.HostMathImports(wasmMod); len(ops) > 0 {
			w("    %q: Object.freeze({", wasm32.HostMathModule)
			for _, op := range ops {
				w("      %s: Math.%s,", op, op)
			}
			w("    }),")
		}
	}
	w("    p9: Object.freeze({ open: p9Open, write: p9Write, clunk: releaseFid, close: releaseFid }),")
	if hasNav {
		w("    p9_nav: Object.freeze({ open: navOpen, ctl: navCtl, close: releaseFid }),")
	}
	if hasDOM {
		w("    p9_dom: Object.freeze({ open: domOpen, write: domWrite, ctl: domCtl, close: releaseFid }),")
	}
	if hasGPU {
		w("    p9_gpu: Object.freeze({ open: gpuOpen, write: gpuWrite, ctl: gpuCtl, close: gpuClose }),")
	}

	// Emit any custom ExternDecl modules from wasmMod (e.g. "env")
	if wasmMod != nil && len(wasmMod.Externs) > 0 {
		byMod := make(map[string][]*ir.ExternDecl)
		var modOrder []string
		for _, ex := range wasmMod.Externs {
			mName := ex.ImportMod
			if mName == "" {
				mName = "env"
			}
			if mName == wasm32.HostMathModule {
				return "", nil, fmt.Errorf("emit/js: %q is reserved for scalar math imports", mName)
			}
			if mName == "p9" || mName == "p9_nav" || mName == "p9_dom" || mName == "p9_gpu" {
				continue
			}
			if _, ok := byMod[mName]; !ok {
				modOrder = append(modOrder, mName)
			}
			byMod[mName] = append(byMod[mName], ex)
		}
		for _, mName := range modOrder {
			fmt.Fprintf(&b, "    %s: {\n", strconv.Quote(mName))
			for _, ex := range byMod[mName] {
				imName := ex.ImportName
				if imName == "" {
					imName = ex.Name
				}
				var pNames, cArgs []string
				for i, p := range ex.Params {
					pn := fmt.Sprintf("a%d", i)
					pNames = append(pNames, pn)
					cArgs = append(cArgs, unmarshalWasmVal(pn, p.Type))
				}
				callHost := fmt.Sprintf("cfg.%s?.(%s)", imName, strings.Join(cArgs, ", "))
				if ex.Ret.Kind == ir.TypeVoid {
					fmt.Fprintf(&b, "      %s: (%s) => { %s; },\n", strconv.Quote(imName), strings.Join(pNames, ", "), callHost)
				} else {
					fmt.Fprintf(&b, "      %s: (%s) => %s,\n", strconv.Quote(imName), strings.Join(pNames, ", "), marshalJSVal(callHost, ex.Ret))
				}
			}
			b.WriteString("    },\n")
		}
	}
	w("  };")

	w("  const bindInstance = (inst) => {")
	w("    wasmExp = inst.exports || inst;")
	w("    if (wasmExp.memory) { mem = wasmExp.memory; rawBuf = null; sync(); }")
	w("    return inst;")
	w("  };")

	w("  return Object.freeze({")
	w("    imports: Object.freeze(imports),")
	w("    bindInstance,")
	w("    viewSlice,")
	w("    pushSlice,")
	if hasDOM {
		w("    mountNode: (node) => allocFid(node, 1, 4),")
		w("    applyMailbox: (bytes) => { const arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes); return applyGsxmBytes(new DataView(arr.buffer, arr.byteOffset, arr.byteLength), arr, 0, arr.byteLength); },")
		w("    preserveMorph: (root, fn) => { const st = captureMorph(root); const r = fn(); restoreMorph(st, root); return r; },")
	}
	if hasGPU {
		w("    mountGPU: (dev, bufs) => { gpuDev = dev; if (bufs) gpuBufs = bufs; return allocFid(dev, 2, 4); },")
	}
	w("    get: (fd) => (fd > 0 && fd < fids.length ? fids[fd] : null),")
	w("    stats: () => Object.freeze({ slabSize: fids.length, freeCount: free.length, activeHandles: active, blockedSinks, deniedCaps }),")
	w("    async instantiate(wasmBytes) {")
	w("      const res = await WebAssembly.instantiate(wasmBytes, imports);")
	w("      const inst = res.instance || res;")
	w("      bindInstance(inst);")
	w("      const api = { instance: inst, memory: mem, raw: wasmExp };")
	if wasmMod != nil {
		for _, fn := range wasmMod.Funcs {
			expName := fn.ExportName
			if expName == "" && fn.Pub {
				expName = fn.Name
			}
			if expName == "" {
				continue
			}
			var pNames, wArgs []string
			usesScratch := false
			for i, p := range fn.Params {
				pn := fmt.Sprintf("p%d", i)
				pNames = append(pNames, pn)
				if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeStr {
					usesScratch = true
				}
				wArgs = append(wArgs, marshalJSVal(pn, p.Type))
			}
			rawCall := fmt.Sprintf("wasmExp[%s](%s)", strconv.Quote(expName), strings.Join(wArgs, ", "))
			if usesScratch {
				fmt.Fprintf(&b, "      api[%s] = (%s) => { const s0 = sp; try { const r = %s; return %s; } finally { sp = s0; } };\n",
					strconv.Quote(expName), strings.Join(pNames, ", "), rawCall, unmarshalWasmVal("r", fn.Ret))
			} else {
				fmt.Fprintf(&b, "      api[%s] = (%s) => %s;\n",
					strconv.Quote(expName), strings.Join(pNames, ", "), unmarshalWasmVal(rawCall, fn.Ret))
			}
		}
	}
	w("      return api;")
	w("    },")
	w("  });")
	w("}")
	w("%sconst createHostBridge = createCapBridge;", expPrefix)

	w("%sasync function instantiateWasm(wasmBytes, cfg = {}) {", expPrefix)
	w("  const bridge = createCapBridge(cfg);")
	w("  const wasm = await bridge.instantiate(wasmBytes);")
	w("  return { ...wasm, bridge };")
	w("}")

	if iife {
		w("globalThis.__kuda_cap_bridge = createCapBridge;")
		w("globalThis.__kuda_instantiate_wasm = instantiateWasm;")
	}

	return b.String(), capList, nil
}

func marshalJSVal(expr string, t ir.Type) string {
	switch t.Kind {
	case ir.TypeSlice, ir.TypeStr:
		return fmt.Sprintf("pushSlice(%s)", expr)
	}
	switch t.EffectiveKind() {
	case ir.TypeU64, ir.TypeI64:
		return fmt.Sprintf("BigInt(%s ?? 0)", expr)
	case ir.TypeBool:
		return fmt.Sprintf("(%s ? 1 : 0)", expr)
	default:
		return fmt.Sprintf("(%s ?? 0)", expr)
	}
}

func unmarshalWasmVal(expr string, t ir.Type) string {
	if t.Kind == ir.TypeVoid {
		return expr
	}
	if t.Kind == ir.TypeSlice {
		return fmt.Sprintf("viewSlice(%s)", expr)
	}
	if t.Kind == ir.TypeStr {
		return fmt.Sprintf("new TextDecoder().decode(viewSlice(%s))", expr)
	}
	switch t.EffectiveKind() {
	case ir.TypeBool:
		return fmt.Sprintf("(%s !== 0)", expr)
	case ir.TypeU32, ir.TypeUsize:
		return fmt.Sprintf("(%s >>> 0)", expr)
	case ir.TypeU16:
		return fmt.Sprintf("(%s & 65535)", expr)
	case ir.TypeU8:
		return fmt.Sprintf("(%s & 255)", expr)
	default:
		return expr
	}
}
