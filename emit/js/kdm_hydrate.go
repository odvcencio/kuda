package js

import (
	"fmt"
	"strings"
)

// HydratorOptions configures EmitKDMHydrator.
type HydratorOptions struct {
	// DisableAutoBoot omits the DOMContentLoaded auto-invocation snippet.
	DisableAutoBoot bool
}

const kdmHydratorCore = `const S = new WeakSet, W = WebAssembly, G = globalThis, D = G.document, O = "data-kd-",
  A = (e, k) => e.getAttribute(O + k),
  Q = (e, k) => e?.querySelectorAll?.("[" + O + k + "]") || [],
  F = x => typeof x == "function",
  U = (r, b) => {
    try {
      let s = r.trim(), x = new URL(b), u = s && new URL(s, x);
      return u && s[0] + s[1] != "//" && u.origin == x.origin && u.protocol[0] == "h" && u.href;
    } catch {}
  };
export async function hydrateKDM(o = {}) {
  let d = o.root || D, b = o.baseHref || G.location?.href, l = [];
  for (let e of Q(d, "island")) {
    let n = A(e, "island"), u = U(A(e, "wasm"), b);
    if (!S.has(e) && n && u) {
      S.add(e);
      let w = o.createBridge({ doc: d, allowedCaps: (e.id ? [n, e.id] : [n]).map(p => ({ path: "/dom/" + p.toLowerCase(), mode: "rw" })) }),
        r = await (o.fetchFn ? o.fetchFn(u) : G.fetch(u)), m = w.imports, i;
      if (r.ok == 0) throw u;
      try { i = await W.instantiateStreaming(r, m); } catch { i = await W.instantiate(await r.arrayBuffer(), m); }
      let x = (i = i.instance).exports;
      w.bindInstance(i);
      if (F(x.init)) try {
        let p = [].concat(JSON.parse(A(e, "init") || "[]"));
        try { x.init(...p.map(v => Number.isInteger(v) ? BigInt(v) : v)); } catch { x.init(...p); }
      } catch {}
      for (let v of ["click", "input", "submit"]) {
        let k = "on-" + v;
        for (let t of Q(e, k)) {
          let h = A(t, k);
          h && Object.hasOwn(x, h) && F(x[h]) && t.addEventListener(v, e => { v == "submit" && e.preventDefault?.(); x[h](); });
        }
      }
      l.push(Object.freeze({ name: n, element: e, bridge: w, exports: x }));
    }
  }
  return l;
}
`

const kdmHydratorAutoBoot = `let g = G.__kuda_cap_bridge, k = () => hydrateKDM({ root: D, createBridge: g });
D && F(g) && (D.readyState == "loading" ? D.addEventListener("DOMContentLoaded", k) : k());
`

// EmitKDMHydrator emits the zero-innerHTML, zero-eval, prototype-safe, CSP Level 3
// ES module that hydrates server-rendered Kuda Markup (.kdm) [data-kd-island] roots
// against freestanding WASM32 binaries and the hardened Plan 9 cap_bridge.
// Returns (raw, minified, err).
func EmitKDMHydrator(opts ...HydratorOptions) (string, string, error) {
	var opt HydratorOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	var sb strings.Builder
	sb.WriteString(kdmHydratorCore)
	if !opt.DisableAutoBoot {
		sb.WriteByte('\n')
		sb.WriteString(kdmHydratorAutoBoot)
	}
	raw := sb.String()
	min := MinifyES2022(raw)
	if len(min) == 0 {
		return "", "", fmt.Errorf("emit/js: empty minified KDM hydrator")
	}
	return raw, min, nil
}
