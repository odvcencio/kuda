package stdlib_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

func TestStdlibCollectionsCheckLintC23AndWasm32(t *testing.T) {
	colBytes, err := os.ReadFile("collections.kd")
	if err != nil {
		t.Fatalf("read collections.kd: %v", err)
	}

	// 1. Parse + frontend.Check (0 diagnostics).
	_, diags, err := frontend.Compile("collections.kd", colBytes)
	if err != nil || len(diags) != 0 {
		t.Fatalf("collections.kd compile/check failed: err=%v\n%s", err, frontend.RenderDiagnostics(colBytes, diags))
	}

	// 2. Architectural Watch-Out + code quality lint (0 errors, 0 warnings, KD7003 clean).
	rep, err := lint.LintKDSource("collections.kd", colBytes, lint.Options{Strict: true, CheckArchInvariants: true})
	if err != nil {
		t.Fatalf("lint.LintKDSource error: %v", err)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		t.Fatalf("collections.kd lint failed: errors=%d warnings=%d findings=%+v", rep.Errors, rep.Warnings, rep.Findings)
	}

	// 3. Build a standalone combined driver exercising BitSet256, Ring64, Slab64 (ABA), and HashMap64.
	const driver = `
@target(c23, wasm32)
pub fn verify_all() -> i32 {
    // BitSet256: set bits across all 4 words, clear one, verify popcount and OOB safety.
    let mut bs: BitSet256 = BitSet256.{ words: [0u64, 0u64, 0u64, 0u64] };
    bitset_init(&mut bs);
    bitset_set(&mut bs, 0u32);
    bitset_set(&mut bs, 63u32);
    bitset_set(&mut bs, 64u32);
    bitset_set(&mut bs, 129u32);
    bitset_set(&mut bs, 255u32);
    bitset_set(&mut bs, 999u32); // OOB ignored
    if !bitset_has(&bs, 129u32) || bitset_count(&bs) != 5u32 {
        return 10;
    }
    bitset_clear(&mut bs, 64u32);
    if bitset_has(&bs, 64u32) || bitset_count(&bs) != 4u32 {
        return 11;
    }

    // Ring64: push 64 (full), reject 65th, pop/wrap and verify FIFO order.
    let mut rg: Ring64 = Ring64.{};
    ring_init(&mut rg);
    for i in 0..64 {
        if !ring_push(&mut rg, (i as i64) * 3 + 1) {
            return 20;
        }
    }
    if !ring_is_full(&rg) || ring_len(&rg) != 64u32 || ring_push(&mut rg, 999) {
        return 21;
    }
    let first: i64 = ring_pop(&mut rg);
    let second: i64 = ring_pop(&mut rg);
    if first != 1 || second != 4 || ring_len(&rg) != 62u32 {
        return 22;
    }
    if !ring_push(&mut rg, 7777) || ring_len(&rg) != 63u32 {
        return 23;
    }
    let mut last: i64 = 0;
    for _k in 0..63 {
        last = ring_pop(&mut rg);
    }
    if last != 7777 || ring_len(&rg) != 0u32 {
        return 24;
    }

    // Slab64: allocate, free, reallocate same slot -> verify stale GenHandle rejected (ABA-safe!).
    let mut sl: Slab64 = Slab64.{};
    slab_init(&mut sl);
    let h1: GenHandle = slab_alloc(&mut sl, 1001);
    let h2: GenHandle = slab_alloc(&mut sl, 2002);
    if !slab_has(&sl, h1) || slab_get(&sl, h1) != 1001 || slab_get(&sl, h2) != 2002 {
        return 30;
    }
    if !slab_free(&mut sl, h1) {
        return 31;
    }
    // Double free and stale read must fail.
    if slab_free(&mut sl, h1) || slab_has(&sl, h1) {
        return 32;
    }
    // Reallocate reuses slot 0 with bumped generation; h1 MUST remain invalid!
    let h3: GenHandle = slab_alloc(&mut sl, 3003);
    if h3.idx != h1.idx || h3.gen == h1.gen {
        return 33;
    }
    if slab_has(&sl, h1) || !slab_has(&sl, h3) || slab_get(&sl, h3) != 3003 {
        return 34;
    }

    // HashMap64: insert, overwrite, delete (tombstone), re-insert, probe-chain lookup.
    let mut hm: HashMap64 = HashMap64.{};
    map_init(&mut hm);
    for i in 0..40 {
        let k: u64 = (i as u64) * 17u64 + 5u64;
        if !map_put(&mut hm, k, (i as i64) * 10) {
            return 40;
        }
    }
    if hm.len != 40u32 || !map_put(&mut hm, 22u64, 999) || hm.len != 40u32 {
        return 41;
    }
    if map_get(&hm, 22u64) != 999 {
        return 42;
    }
    // Delete half the keys to force tombstones, verify remaining keys stay reachable.
    for i in 0..20 {
        let k: u64 = (i as u64) * 17u64 + 5u64;
        if !map_del(&mut hm, k) {
            return 43;
        }
    }
    if hm.len != 20u32 || map_has(&hm, 22u64) || map_del(&mut hm, 22u64) {
        return 44;
    }
    for i in 20..40 {
        let k: u64 = (i as u64) * 17u64 + 5u64;
        if !map_has(&hm, k) || map_get(&hm, k) != (i as i64) * 10 {
            return 45;
        }
    }
    // Re-insert into tombstone and confirm no duplicate count.
    if !map_put(&mut hm, 22u64, 555) || hm.len != 21u32 || map_get(&hm, 22u64) != 555 {
        return 46;
    }
    return 42;
}

@target(c23)
pub fn main() -> i32 {
    if verify_all() == 42 {
        return 0;
    }
    return 1;
}
`
	combined := string(colBytes) + driver

	// 4. Native C23 compilation via ftlc -O3 --facts (proving zero_alloc=true / allocates: null!).
	cMod, cDiags, err := frontend.Compile("collections_driver.kd", []byte(combined))
	if err != nil {
		t.Fatalf("combined C23 compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), cDiags))
	}
	if _, ferr := c23.FindFTLC(); ferr != nil {
		t.Fatalf("ftlc required for zero-alloc proof: %v", ferr)
	}
	rr, err := c23.Run(context.Background(), cMod, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "col_bin"),
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if rr.ExitCode != 0 {
		t.Fatalf("c23 collections driver failed with exit=%d stderr=%q", rr.ExitCode, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true across all collection functions, got false (facts=%s)", string(rr.Build.FactsRaw))
	}
	t.Logf("C23 collections OK: binary=%d B zero_alloc=%v user_funcs=%d", rr.Build.BinarySize, rr.Build.AllZeroAlloc, rr.Build.UserFuncCount)

	// 5. Freestanding WASM32 (0 host imports!) + live Node differential execution matching C23!
	wMod, wDiags, err := frontend.Compile("collections_driver.kd", []byte(combined), frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("combined WASM32 compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), wDiags))
	}
	wMod = wMod.DCE(ir.TargetWasm32, "verify_all")
	wasmBytes, err := wasm32.Emit(wMod)
	if err != nil {
		t.Fatalf("wasm32.Emit failed: %v", err)
	}
	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, serr := os.Stat(envNode); serr == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr != nil {
		t.Fatalf("node required for live WASM32 proof: %v", nerr)
	}
	jsCheck := `
const fs = require("fs");
const mod = new WebAssembly.Module(fs.readFileSync(process.argv[2]));
const imports = WebAssembly.Module.imports(mod);
if (imports.length !== 0) throw new Error("expected 0 host imports, got " + imports.length);
const exp = new WebAssembly.Instance(mod).exports;
const got = exp.verify_all();
if (got !== 42) throw new Error("verify_all mismatch: got " + got + " want 42");
console.log("COLLECTIONS_WASM_OK imports=0 result=" + got);
`
	tmp := t.TempDir()
	pw := filepath.Join(tmp, "collections.wasm")
	pj := filepath.Join(tmp, "run.js")
	_ = os.WriteFile(pw, wasmBytes, 0o644)
	_ = os.WriteFile(pj, []byte(jsCheck), 0o644)
	out, err := exec.Command(nodeBin, pj, pw).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "COLLECTIONS_WASM_OK") {
		t.Fatalf("Node WASM32 collections check failed: %v\n%s", err, string(out))
	}
	t.Logf("WASM32 collections OK: size=%d B %s", len(wasmBytes), strings.TrimSpace(string(out)))
}
