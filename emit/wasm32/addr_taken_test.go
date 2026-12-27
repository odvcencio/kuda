package wasm32_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

func TestAddrTakenScalarLocalStackSpill(t *testing.T) {
	const src = `
pkg addr_taken_wasm

@target(wasm32)
func bump(p: &mut i64) {
    *p = *p + 10;
}

@target(wasm32)
func bump_u32(p: &mut u32, delta: u32) {
    *p = *p + delta;
}

@target(wasm32)
func set_flag(p: &mut bool, v: bool) {
    *p = v;
}

@target(wasm32)
@export("run")
func run() -> i64 {
    var a: i64 = 32;
    bump(&mut a);
    return a;
}

@target(wasm32)
@export("run_param")
func run_param(mut x: i64) -> i64 {
    bump(&mut x);
    return x;
}

@target(wasm32)
@export("run_multi_and_sp_restore")
func run_multi_and_sp_restore() -> i64 {
    var acc: u32 = 0u32;
    var flag: bool = false;
    for _i in 0..1000 {
        var tmp: i64 = 32;
        bump(&mut tmp);
        if tmp != 42 {
            return -1;
        }
        bump_u32(&mut acc, 1u32);
    }
    set_flag(&mut flag, true);
    if !flag || acc != 1000u32 {
        return -2;
    }
    return 42;
}
`
	mod, diags, err := frontend.Compile("addr_taken.kd", []byte(src), frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	wasmBytes, err := wasm32.Emit(mod)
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
		t.Fatalf("node required for live WASM32 verification: %v", nerr)
	}

	js := `
const fs = require("fs");
const mod = new WebAssembly.Module(fs.readFileSync(process.argv[2]));
const imports = WebAssembly.Module.imports(mod);
if (imports.length !== 0) throw new Error("expected 0 host imports, got " + imports.length);
const exp = new WebAssembly.Instance(mod).exports;
if (exp.run() !== 42n) throw new Error("run() got " + exp.run());
if (exp.run_param(32n) !== 42n) throw new Error("run_param(32n) got " + exp.run_param(32n));
if (exp.run_multi_and_sp_restore() !== 42n) throw new Error("run_multi_and_sp_restore() got " + exp.run_multi_and_sp_restore());
console.log("ADDR_TAKEN_WASM_OK imports=0");
`
	tmp := t.TempDir()
	pw := filepath.Join(tmp, "addr_taken.wasm")
	pj := filepath.Join(tmp, "check.js")
	if err := os.WriteFile(pw, wasmBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pj, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, pj, pw).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ADDR_TAKEN_WASM_OK") {
		t.Fatalf("Node WASM32 addr-taken check failed: %v\n%s", err, string(out))
	}
	t.Logf("WASM32 addr-taken OK (%d B, %s)", len(wasmBytes), strings.TrimSpace(string(out)))
}
