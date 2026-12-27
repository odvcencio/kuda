package js

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func moduleUsesGrants(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	return len(mod.CapBindings) > 0 || len(mod.CapInterfaces) > 0
}

func emitJSGrantRuntime(b *strings.Builder, mod *ir.Module) {
	b.WriteString("const $kdGrants = new Array(256);\n")
	b.WriteString("for (let $i = 0; $i < 256; $i++) $kdGrants[$i] = { active:false, revoked:false, retired:false, ownsFid:false, depth:0, mode:0, verbs:0, gen:0, parentSlot:-1, parentGen:0, bindingID:0, fid:0, path:\"\" };\n")
	b.WriteString("let $kdGrantNextFid = 1;\n")
	b.WriteString("const $kdCapBindings = {\n")
	for _, bind := range mod.CapBindings {
		if bind == nil {
			continue
		}
		fmt.Fprintf(b, "  %d: { id:%d, path:%q, mode:%d, verbs:%d },\n", bind.ID, bind.ID, bind.Path, uint8(bind.Mode), uint8(bind.VerbMask))
	}
	b.WriteString("};\n")
	b.WriteString("const $kdCapAdapters = (typeof globalThis !== 'undefined' && globalThis.__kudaCapAdapters) ? globalThis.__kudaCapAdapters : {};\n")
	b.WriteString(`function $kdGrantPrefixSubsumes(p, c) {
  if (!p) return c.length > 0 && c[0] === "/";
  if (p === c) return true;
  return c.length > p.length && c.startsWith(p) && (c[p.length] === "/" || p[p.length - 1] === "/");
}
function $kdGrantModeSubsumes(have, need) {
  if (need === 0 || have === need) return true;
  if (have === 5) return true;
  if (have === 4) return need >= 1 && need <= 4;
  if (have === 2 || have === 3) return need === 1;
  return false;
}
function $kdGrantValidate(slot, gen) {
  if (slot < 0 || slot >= 256 || gen === 0) return 9;
  const s = $kdGrants[slot];
  if (!s.active || s.retired || s.gen !== gen || s.revoked) return 9;
  let ps = s.parentSlot, pg = s.parentGen;
  for (let hops = 0; ps >= 0 && hops <= 8; hops++) {
    if (ps >= 256) return 9;
    const p = $kdGrants[ps];
    if (!p.active || p.retired || p.gen !== pg || p.revoked) return 9;
    ps = p.parentSlot; pg = p.parentGen;
  }
  return 0;
}
function $kdGrantAcquire(bindingID) {
  const bind = $kdCapBindings[bindingID];
  if (!bind) return { ok: false, err: 13, val: { slot: 0, gen: 0 } };
  for (let i = 0; i < 256; i++) {
    const s = $kdGrants[i];
    if (!s.active && !s.retired) {
      const ng = (s.gen + 1) >>> 0;
      if (ng === 0) { s.retired = true; continue; }
      s.active = true; s.revoked = false; s.ownsFid = true; s.depth = 0;
      s.mode = bind.mode; s.verbs = bind.verbs; s.gen = ng;
      s.parentSlot = -1; s.parentGen = 0; s.bindingID = bind.id;
      s.fid = $kdGrantNextFid++; s.path = bind.path;
      return { ok: true, err: 0, val: { slot: i, gen: ng } };
    }
  }
  return { ok: false, err: 28, val: { slot: 0, gen: 0 } };
}
function $kdGrantDelegate(parent, bindingID) {
  const ve = $kdGrantValidate(parent.slot, parent.gen);
  if (ve !== 0) return { ok: false, err: ve, val: { slot: 0, gen: 0 } };
  const bind = $kdCapBindings[bindingID];
  if (!bind) return { ok: false, err: 13, val: { slot: 0, gen: 0 } };
  const p = $kdGrants[parent.slot];
  if (p.depth >= 8) return { ok: false, err: 13, val: { slot: 0, gen: 0 } };
  if (!$kdGrantPrefixSubsumes(p.path, bind.path) || !$kdGrantModeSubsumes(p.mode, bind.mode) || ((bind.verbs & (~p.verbs & 0xff)) !== 0)) {
    return { ok: false, err: 13, val: { slot: 0, gen: 0 } };
  }
  for (let i = 0; i < 256; i++) {
    const s = $kdGrants[i];
    if (!s.active && !s.retired) {
      const ng = (s.gen + 1) >>> 0;
      if (ng === 0) { s.retired = true; continue; }
      s.active = true; s.revoked = false; s.ownsFid = false; s.depth = p.depth + 1;
      s.mode = bind.mode; s.verbs = bind.verbs; s.gen = ng;
      s.parentSlot = parent.slot; s.parentGen = parent.gen; s.bindingID = bind.id;
      s.fid = p.fid; s.path = bind.path;
      return { ok: true, err: 0, val: { slot: i, gen: ng } };
    }
  }
  return { ok: false, err: 28, val: { slot: 0, gen: 0 } };
}
function $kdGrantInvoke(h, verbBit, needMode, buf) {
  const ve = $kdGrantValidate(h.slot, h.gen);
  if (ve !== 0) return { ok: false, err: ve, val: 0 };
  const s = $kdGrants[h.slot];
  if ((s.verbs & verbBit) === 0 || !$kdGrantModeSubsumes(s.mode, needMode)) return { ok: false, err: 13, val: 0 };
  if (typeof $kdCapAdapters.dispatch !== "function") return { ok: false, err: 13, val: 0 };
  const r = $kdCapAdapters.dispatch(s.fid, verbBit, buf);
  if (!r || r.err !== 0) return { ok: false, err: (r && r.err) ? r.err : 13, val: 0 };
  return { ok: true, err: 0, val: Number(r.n || 0) };
}
function $kdGrantRevoke(h) {
  if (h.slot < 0 || h.slot >= 256 || h.gen === 0) return;
  const s = $kdGrants[h.slot];
  if (!s.active || s.retired || s.gen !== h.gen) return;
  s.revoked = true;
  let changed = true;
  while (changed) {
    changed = false;
    for (let i = 0; i < 256; i++) {
      const c = $kdGrants[i];
      if (!c.active || c.revoked || c.parentSlot < 0) continue;
      const p = $kdGrants[c.parentSlot];
      if (!p.active || p.gen !== c.parentGen || p.revoked) { c.revoked = true; changed = true; }
    }
  }
}
function $kdGrantClunk(h) {
  if (h.slot < 0 || h.slot >= 256 || h.gen === 0) return;
  const s = $kdGrants[h.slot];
  if (!s.active || s.gen !== h.gen) return;
  s.active = false; s.revoked = true;
  if (s.gen === 0xffffffff) s.retired = true;
  if (s.ownsFid) {
    for (let i = 0; i < 256; i++) {
      const c = $kdGrants[i];
      if (c.active && c.parentSlot === h.slot && c.parentGen === h.gen) c.revoked = true;
    }
    if (typeof $kdCapAdapters.close === "function") $kdCapAdapters.close(s.fid);
    s.ownsFid = false;
  }
  s.parentSlot = -1; s.parentGen = 0;
}
`)
}
