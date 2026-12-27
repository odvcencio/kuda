package parity

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

const capIfaceSrc = `pkg capiface_parity

capability ReadWriteSamples {
    read(dst: []mut u8) -> !usize;
    write(src: []u8) -> !usize
}

capability ReadSamples {
    read(dst: []mut u8) -> !usize
}

cap Samples at "/samples" {
    file "pcm": rw u8,
}

@entry("pcm")
impl ReadWriteSamples for Samples {}

@entry("pcm")
impl ReadSamples for Samples {}

@budget(stack = 32KiB, alloc = 0)
func RunCapFlow(dst: []mut u8) -> !usize uses /samples/pcm:rw {
    let parent = Samples_open_pcm_as_ReadWriteSamples()?;
    let c1: Grant<Samples, ReadSamples> = delegate(&parent)?;
    let c2: Grant<Samples, ReadSamples> = delegate(&parent)?;
    let n1 = c1.read(dst)?;
    revoke(&c1);
    let n2 = c2.read(dst)?;
    revoke(&parent);
    clunk(c1);
    clunk(c2);
    clunk(parent);
    return n1 + n2;
}
`

func TestWave4CGrantTableAcceptance(t *testing.T) {
	ns := verify.NewNamespace()
	fs := verify.NewFaultyMemFs(1, verify.FaultPolicy{})
	fs.WriteFile("samples/pcm", []byte("ABCD"))
	ns.MountMemFs("/", fs, verify.MountRepl)

	gt := verify.NewGrantTable(ns)
	rwBind := &ir.CapBinding{ID: 1, Schema: "Samples", Entry: "pcm", Interface: "RW", Path: "/samples/pcm", Mode: ir.CapRW, VerbMask: ir.VerbRead | ir.VerbWrite}
	roBind := &ir.CapBinding{ID: 2, Schema: "Samples", Entry: "pcm", Interface: "RO", Path: "/samples/pcm", Mode: ir.CapRO, VerbMask: ir.VerbRead}
	prefixTrap := &ir.CapBinding{ID: 3, Schema: "Samples2", Entry: "pcm", Interface: "RO", Path: "/samples/pcm2", Mode: ir.CapRO, VerbMask: ir.VerbRead}

	// 1. Delegate rw -> two ro children; reject write & re-escalation & prefix confusion.
	parent, errno := gt.Acquire(rwBind)
	if errno != 0 {
		t.Fatalf("Acquire parent failed: errno=%d", errno)
	}
	c1, errno := gt.Delegate(parent, roBind)
	if errno != 0 {
		t.Fatalf("Delegate c1 failed: errno=%d", errno)
	}
	c2, errno := gt.Delegate(parent, roBind)
	if errno != 0 {
		t.Fatalf("Delegate c2 failed: errno=%d", errno)
	}
	var buf [4]byte
	if _, errno := gt.Invoke(c1, "write", ir.VerbWrite, buf[:]); errno != ir.GrantErrnoDenied {
		t.Fatalf("expected write on ro child to return 13, got %d", errno)
	}
	if _, errno := gt.Delegate(c1, rwBind); errno != ir.GrantErrnoDenied {
		t.Fatalf("expected re-escalation ro->rw to return 13, got %d", errno)
	}
	if _, errno := gt.Delegate(parent, prefixTrap); errno != ir.GrantErrnoDenied {
		t.Fatalf("expected prefix confusion /samples/pcm2 under /samples/pcm to return 13, got %d", errno)
	}

	// 2. Revoke c1 -> c2 remains readable; revoke parent -> both fail (errno 9).
	if errno := gt.Revoke(c1); errno != 0 {
		t.Fatalf("Revoke c1 failed: %d", errno)
	}
	if _, errno := gt.Invoke(c1, "read", ir.VerbRead, buf[:]); errno != ir.GrantErrnoBadHandle {
		t.Fatalf("expected revoked c1 read -> 9, got %d", errno)
	}
	if _, errno := gt.Invoke(c2, "read", ir.VerbRead, buf[:]); errno != 0 {
		t.Fatalf("expected sibling c2 read to succeed, got %d", errno)
	}
	if errno := gt.Revoke(parent); errno != 0 {
		t.Fatalf("Revoke parent failed: %d", errno)
	}
	if _, errno := gt.Invoke(c2, "read", ir.VerbRead, buf[:]); errno != ir.GrantErrnoBadHandle {
		t.Fatalf("expected c2 read after parent revoke -> 9, got %d", errno)
	}
	// Clunk works even on revoked handles.
	if errno := gt.Clunk(c1); errno != 0 {
		t.Fatalf("Clunk revoked c1 failed: %d", errno)
	}
	if errno := gt.Clunk(c2); errno != 0 {
		t.Fatalf("Clunk revoked c2 failed: %d", errno)
	}
	if errno := gt.Clunk(parent); errno != 0 {
		t.Fatalf("Clunk revoked parent failed: %d", errno)
	}

	// 3. Recycle closed slot -> old generation cannot access replacement.
	repl, errno := gt.Acquire(rwBind)
	if errno != 0 {
		t.Fatalf("Acquire replacement failed: %d", errno)
	}
	if repl.Slot != parent.Slot || repl.Gen == parent.Gen {
		t.Fatalf("expected recycled slot %d with new generation, got parent=%+v repl=%+v", parent.Slot, parent, repl)
	}
	if _, errno := gt.Invoke(parent, "read", ir.VerbRead, buf[:]); errno != ir.GrantErrnoBadHandle {
		t.Fatalf("expected stale parent handle -> 9, got %d", errno)
	}
	_ = gt.Clunk(repl)

	// 4. Delegation depth bound (max 8).
	root, _ := gt.Acquire(rwBind)
	cur := root
	var chain []verify.GrantHandle
	for d := 0; d < ir.GrantMaxDepth; d++ {
		next, e := gt.Delegate(cur, roBind)
		if e != 0 {
			t.Fatalf("depth %d delegation failed: errno=%d", d+1, e)
		}
		chain = append(chain, next)
		cur = next
	}
	if _, e := gt.Delegate(cur, roBind); e != ir.GrantErrnoDenied {
		t.Fatalf("expected depth %d delegation -> 13, got %d", ir.GrantMaxDepth+1, e)
	}
	for _, h := range chain {
		_ = gt.Clunk(h)
	}
	_ = gt.Clunk(root)

	// 5. Table exhaustion (256 live -> 257th returns errno 28).
	var live []verify.GrantHandle
	for i := 0; i < ir.GrantTableSize; i++ {
		h, e := gt.Acquire(roBind)
		if e != 0 {
			t.Fatalf("slot %d acquire failed: errno=%d", i, e)
		}
		live = append(live, h)
	}
	if _, e := gt.Acquire(roBind); e != ir.GrantErrnoExhausted {
		t.Fatalf("expected 257th acquire -> 28, got %d", e)
	}
	for _, h := range live {
		_ = gt.Clunk(h)
	}

	// 6. Generation wraparound retirement (slot 0 at MaxUint32 is retired after clunk).
	gt.SetSlotGenerationForTest(0, math.MaxUint32-1)
	wrapH, e := gt.Acquire(roBind)
	if e != 0 || wrapH.Slot != 0 || wrapH.Gen != math.MaxUint32 {
		t.Fatalf("wrap acquire unexpected: h=%+v e=%d", wrapH, e)
	}
	_ = gt.Clunk(wrapH)
	nextH, e := gt.Acquire(roBind)
	if e != 0 || nextH.Slot == 0 {
		t.Fatalf("expected retired slot 0 to be skipped, got h=%+v e=%d", nextH, e)
	}
	_ = gt.Clunk(nextH)

	// 7. 100,000 zero-alloc reads with fixed table.
	gtNoAlloc := verify.NewGrantTable(nil)
	rh, e := gtNoAlloc.Acquire(roBind)
	if e != 0 {
		t.Fatalf("acquire for 100k reads failed: %d", e)
	}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	for i := 0; i < 100_000; i++ {
		n, errno := gtNoAlloc.Invoke(rh, "read", ir.VerbRead, buf[:])
		if errno != 0 || n != 4 {
			t.Fatalf("read %d failed: n=%d errno=%d", i, n, errno)
		}
	}
	runtime.ReadMemStats(&m1)
	if m1.Mallocs-m0.Mallocs != 0 {
		t.Fatalf("expected 0 heap allocs across 100,000 reads, got %d", m1.Mallocs-m0.Mallocs)
	}
	_ = gtNoAlloc.Clunk(rh)
}

func TestWave4CFiveBackendParity(t *testing.T) {
	mod64, diags, err := frontend.Compile("capiface_parity.kd", []byte(capIfaceSrc))
	if err != nil {
		t.Fatalf("compile failed: %v (diags=%+v)", err, diags)
	}
	rep, err := verify.AnalyzeFreestanding(mod64)
	if err != nil || !rep.Passed {
		t.Fatalf("freestanding budget check failed: err=%v\n%s", err, rep.Format())
	}

	// 1. C23 emission + ftlc -O3 live test
	if ftlcPath, err := exec.LookPath("ftlc"); err == nil {
		t.Run("c23_ftlc", func(t *testing.T) {
			cRes, err := c23.Emit(mod64, c23.Options{EmitMainWrapper: false, UseFibers: false})
			if err != nil {
				t.Fatalf("c23.Emit failed: %v", err)
			}
			tmp := t.TempDir()
			var drv strings.Builder
			drv.WriteString("#include <stdio.h>\n#include <stdint.h>\n")
			drv.WriteString(cRes.Source)
			sym := cRes.FuncNames["RunCapFlow"]
			if sym == "" {
				sym = "kd_RunCapFlow"
			}
			drv.WriteString(`
static uint32_t g_closes = 0;
static int32_t test_dispatch(uint32_t fid, uint8_t verb, uint8_t *buf, size_t len, size_t *out_n) {
  (void)fid; (void)verb;
  for (size_t i = 0; i < len; i++) buf[i] = (uint8_t)('A' + (i & 3));
  *out_n = len;
  return 0;
}
static void test_close(uint32_t fid) { (void)fid; g_closes++; }
int main(void) {
  kd_cap_dispatch = test_dispatch;
  kd_cap_close = test_close;
  uint8_t buf[4] = {0};
  kd_slice_mut_u8 s = { buf, 4 };
  __typeof__(` + sym + `(s)) res = ` + sym + `(s);
  printf("%d %zu %u\n", res.err, res.val, g_closes);
  // Missing adapter fails closed with 13.
  kd_cap_dispatch = NULL;
  kd_res_grant_t g = kd_grant_acquire(1);
  kd_res_grant_sz_t r = kd_grant_invoke(g.val, 4, 2, buf, 4);
  kd_grant_clunk(g.val);
  printf("%d\n", r.err);
  return 0;
}
`)
			cFile := filepath.Join(tmp, "driver.c")
			binFile := filepath.Join(tmp, "driver")
			if err := os.WriteFile(cFile, []byte(drv.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, ftlcPath, "-O3", "-o", binFile, cFile).CombinedOutput(); err != nil {
				t.Fatalf("ftlc failed: %v\n%s", err, out)
			}
			out, err := exec.CommandContext(ctx, binFile).CombinedOutput()
			if err != nil {
				t.Fatalf("c23 driver failed: %v\n%s", err, out)
			}
			got := strings.TrimSpace(string(out))
			if got != "0 8 1\n13" {
				t.Fatalf("c23 unexpected output: %q", got)
			}
		})
	}

	// 2. WASM32 emits ONLY reachable grant host imports + runs in Node
	if nodePath, err := exec.LookPath("node"); err == nil {
		t.Run("wasm32_node", func(t *testing.T) {
			mod32, wdiags, err := frontend.CompileForTarget("capiface_parity.kd", []byte(capIfaceSrc), ir.TargetWasm32)
			if err != nil {
				t.Fatalf("compile wasm32 failed: %v (%+v)", err, wdiags)
			}
			wasmBytes, err := wasm32.Emit(mod32)
			if err != nil {
				t.Fatalf("wasm32.Emit failed: %v", err)
			}
			tmp := t.TempDir()
			wasmFile := filepath.Join(tmp, "cap.wasm")
			if err := os.WriteFile(wasmFile, wasmBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			jsRunner := `
const fs = require('fs');
(async () => {
  const buf = fs.readFileSync(process.argv[2]);
  const slots = new Array(256).fill(null).map(() => ({ active:false, revoked:false, gen:0, parent:-1, pgen:0, mode:0, verbs:0 }));
  const binds = { 1: { mode: 4, verbs: 12 }, 2: { mode: 2, verbs: 4 } };
  let mem;
  const valid = (slot, gen) => {
    const s = slots[slot];
    if (!s || !s.active || s.gen !== gen || s.revoked) return 9;
    let ps = s.parent, pg = s.pgen;
    while (ps >= 0) { const p = slots[ps]; if (!p || !p.active || p.gen !== pg || p.revoked) return 9; ps = p.parent; pg = p.pgen; }
    return 0;
  };
  const env = {
    kd_grant_acquire(bid, out) {
      const b = binds[bid]; if (!b) return 13;
      const i = slots.findIndex(x => !x.active);
      if (i < 0) return 28;
      const s = slots[i]; s.active = true; s.revoked = false; s.gen++; s.parent = -1; s.pgen = 0; s.mode = b.mode; s.verbs = b.verbs;
      const dv = new DataView(mem.buffer);
      dv.setUint32(out, i, true); dv.setUint32(out+4, s.gen, true);
      return 0;
    },
    kd_grant_delegate(ps, pg, bid, out) {
      const ve = valid(ps, pg); if (ve) return ve;
      const b = binds[bid]; const p = slots[ps];
      if (!b || (b.verbs & ~p.verbs) !== 0) return 13;
      const i = slots.findIndex(x => !x.active);
      const s = slots[i]; s.active = true; s.revoked = false; s.gen++; s.parent = ps; s.pgen = pg; s.mode = b.mode; s.verbs = b.verbs;
      const dv = new DataView(mem.buffer);
      dv.setUint32(out, i, true); dv.setUint32(out+4, s.gen, true);
      return 0;
    },
    kd_grant_invoke(slot, gen, verb, ptr, len, out) {
      const ve = valid(slot, gen); if (ve) return ve;
      if ((slots[slot].verbs & verb) === 0) return 13;
      new DataView(mem.buffer).setUint32(out, len, true);
      return 0;
    },
    kd_grant_revoke(slot, gen) {
      const s = slots[slot]; if (!s || !s.active || s.gen !== gen) return;
      s.revoked = true;
      slots.forEach(c => { if (c.active && c.parent === slot && c.pgen === gen) c.revoked = true; });
    },
    kd_grant_clunk(slot, gen) {
      const s = slots[slot]; if (!s || !s.active || s.gen !== gen) return;
      s.active = false; s.revoked = true;
    },
  };
  const { instance } = await WebAssembly.instantiate(buf, { env });
  mem = instance.exports.memory;
  const res = instance.exports.RunCapFlow(4096n | (4n << 32n));
  console.log(Number(res & 0xffffffffn), Number(res >> 32n));
})().catch(e => { console.error(e); process.exit(1); });
`
			jsFile := filepath.Join(tmp, "run.js")
			if err := os.WriteFile(jsFile, []byte(jsRunner), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(nodePath, jsFile, wasmFile).CombinedOutput()
			if err != nil {
				t.Fatalf("wasm32 run failed: %v\n%s", err, out)
			}
			if strings.TrimSpace(string(out)) != "0 8" {
				t.Fatalf("wasm32 unexpected output: %q", string(out))
			}
		})

		// 3. JS backend + fail-closed missing adapter check
		t.Run("js_node", func(t *testing.T) {
			jsSrc, err := js.Emit(mod64, js.Options{})
			if err != nil {
				t.Fatalf("js.Emit failed: %v", err)
			}
			tmp := t.TempDir()
			runner := `globalThis.__kudaCapAdapters = { dispatch(fid, verb, buf) { return { err: 0, n: buf.length }; }, close(fid) {} };` + "\n" +
				string(jsSrc) + "\n" +
				`const r = RunCapFlow(new Uint8Array(4)); console.log(r.ok ? 0 : r.err, String(r.val));` + "\n"
			jsFile := filepath.Join(tmp, "mod.mjs")
			if err := os.WriteFile(jsFile, []byte(runner), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(nodePath, jsFile).CombinedOutput()
			if err != nil {
				t.Fatalf("js run failed: %v\n%s", err, out)
			}
			if strings.TrimSpace(string(out)) != "0 8" {
				t.Fatalf("js unexpected output: %q", string(out))
			}
			// Verify missing adapter fails closed with errno 13.
			runnerFail := string(jsSrc) + "\n" +
				`const r = RunCapFlow(new Uint8Array(4)); console.log(r.err);` + "\n"
			jsFail := filepath.Join(tmp, "fail.mjs")
			if err := os.WriteFile(jsFail, []byte(runnerFail), 0o644); err != nil {
				t.Fatal(err)
			}
			fout, err := exec.Command(nodePath, jsFail).CombinedOutput()
			if err != nil {
				t.Fatalf("js fail-closed run failed: %v\n%s", err, fout)
			}
			if strings.TrimSpace(string(fout)) != "13" {
				t.Fatalf("expected missing JS adapter -> 13, got %q", string(fout))
			}
		})
	}

	// 4. GoPkg (purego)
	t.Run("gopkg_purego", func(t *testing.T) {
		tmp := t.TempDir()
		pkgDir := filepath.Join(tmp, "capiface")
		if _, err := gopkg.Emit(mod64, pkgDir, gopkg.Options{PackageName: "capiface", PureGoOnly: true}); err != nil {
			t.Fatalf("gopkg.Emit failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module example.com/ci\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mainGo := `package main
import (
	"fmt"
	ci "example.com/ci/capiface"
)
func main() {
	ci.KdCapDispatch = func(fid uint32, verb uint8, buf []byte) (int, int32) { return len(buf), 0 }
	var buf [4]byte
	r := ci.RunCapFlow(buf[:])
	fmt.Printf("%d %d\n", r.Err, r.Val)
}
`
		if err := os.WriteFile(filepath.Join(tmp, "main.go"), []byte(mainGo), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", "-tags", "purego", ".")
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gopkg run failed: %v\n%s", err, out)
		}
		if strings.TrimSpace(string(out)) != "0 8" {
			t.Fatalf("gopkg unexpected output: %q", string(out))
		}
	})

	// 5. Portable backend
	t.Run("portable_go", func(t *testing.T) {
		pSrc, err := portable.EmitGoSource(mod64)
		if err != nil {
			t.Fatalf("portable.EmitGoSource failed: %v", err)
		}
		src := string(pSrc)
		if idx := strings.Index(src, "\nfunc main()"); idx >= 0 {
			src = src[:idx]
		}
		if !strings.Contains(src, `"fmt"`) {
			if strings.Contains(src, "import (\n") {
				src = strings.Replace(src, "import (\n", "import (\n\t\"fmt\"\n", 1)
			} else {
				src = strings.Replace(src, "package main\n", "package main\n\nimport \"fmt\"\n", 1)
			}
		}
		var drv bytes.Buffer
		drv.WriteString(src)
		pFn := "kdFn_RunCapFlow"
		if !strings.Contains(src, "func "+pFn+"(") {
			pFn = "kd_RunCapFlow"
		}
		if !strings.Contains(src, "func "+pFn+"(") {
			pFn = "RunCapFlow"
		}
		drv.WriteString(`
func main() {
	kdCapDispatch = func(fid uint32, verb uint8, buf []byte) (int, int32) { return len(buf), 0 }
	var buf [4]byte
	r := ` + pFn + `(buf[:])
	fmt.Printf("%d %d\n", r.Err, r.Val)
}
`)
		tmp := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module example.com/cp\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "main.go"), drv.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("portable run failed: %v\n%s", err, out)
		}
		if strings.TrimSpace(string(out)) != "0 8" {
			t.Fatalf("portable unexpected output: %q", string(out))
		}
	})
}

func TestWave4CMIRIWithNamespace(t *testing.T) {
	mod, diags, err := frontend.Compile("capiface_parity.kd", []byte(capIfaceSrc))
	if err != nil {
		t.Fatalf("compile failed: %v (diags=%+v)", err, diags)
	}
	ns := verify.NewNamespace()
	fs := verify.NewFaultyMemFs(1, verify.FaultPolicy{})
	fs.WriteFile("samples/pcm", []byte("WXYZ"))
	ns.MountMemFs("/", fs, verify.MountRepl)

	// Allocate 4-byte mutable slice inside a wrapper function for MIRI.
	wrapSrc := capIfaceSrc + `
func RunWrap() -> !usize uses /samples/pcm:rw {
    var buf: [4]u8 = [0u8, 0u8, 0u8, 0u8];
    return RunCapFlow(buf[0..4]);
}
`
	wmod, wdiags, werr := frontend.Compile("capiface_wrap.kd", []byte(wrapSrc))
	if werr != nil {
		t.Fatalf("compile wrap failed: %v (diags=%+v)", werr, wdiags)
	}
	_ = mod
	res, err := verify.EvalMIRI(wmod, "RunWrap", nil, verify.MiriConfig{
		MaxSteps:  100000,
		Namespace: ns,
	})
	if err != nil || !res.OK {
		t.Fatalf("MIRI failed: err=%v viol=%+v", err, res.Violations)
	}
	if res.Value.Discrim != 0 {
		t.Fatalf("expected Ok result (err=0), got %+v", res.Value)
	}
	_ = fmt.Sprintf("%+v", res.Value)
}
