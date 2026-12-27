package kudac

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

const emitDriverKD = `
pub fn main() -> i32 {
    mir_reset();
    let _ti: u32 = mir_add_type(IR_TY_I64, IR_NONE, 8u32);
    let _tb: u32 = mir_add_type(IR_TY_BOOL, IR_NONE, 1u32);
    let ty_i64: u32 = IR_TY_I64;
    let ty_bool: u32 = IR_TY_BOOL;

    // fn0(x: i64) -> i64 { return ((x + 0) * 4) + (2 + 3); } -> optimized to (x << 2) + 5
    let f0: u32 = mir_add_func(1001u64, ty_i64, 1u32, 0u64, 1u32);
    let p0x: u32 = mir_add_local(f0, ty_i64, 1u8, 2001u64);
    let e_f0_l: u32 = mir_expr_binop(ty_i64, IR_OP_MUL,
        mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_local(ty_i64, p0x), mir_expr_int(ty_i64, 0i64)),
        mir_expr_int(ty_i64, 4i64));
    let e_f0_r: u32 = mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_int(ty_i64, 2i64), mir_expr_int(ty_i64, 3i64));
    let s_f0_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32,
        mir_expr_binop(ty_i64, IR_OP_ADD, e_f0_l, e_f0_r), IR_NONE, IR_NONE);
    mir_set_func_body(f0, s_f0_ret);

    // fn1(n: i64) -> i64 {
    //   let i = 0; let acc = 0;
    //   if (5 < 2) { return -1; }
    //   while (i < n) { acc = acc + fn0(i); i = i + 1; }
    //   return acc;
    //   return 999;
    // }
    let f1: u32 = mir_add_func(1002u64, ty_i64, 1u32, 0u64, 1u32);
    let p1n: u32 = mir_add_local(f1, ty_i64, 1u8, 3001u64);
    let l_i: u32 = mir_add_local(f1, ty_i64, 0u8, 3002u64);
    let l_acc: u32 = mir_add_local(f1, ty_i64, 0u8, 3003u64);

    let s_i0: u32 = mir_stmt(IR_STMT_LET, l_i, mir_expr_int(ty_i64, 0i64), IR_NONE, IR_NONE);
    let s_acc0: u32 = mir_stmt(IR_STMT_LET, l_acc, mir_expr_int(ty_i64, 0i64), IR_NONE, IR_NONE);
    let s_dead_then: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_int(ty_i64, -1i64), IR_NONE, IR_NONE);
    let s_dead_if: u32 = mir_stmt(IR_STMT_IF, 0u32,
        mir_expr_binop(ty_bool, IR_OP_LT, mir_expr_int(ty_i64, 5i64), mir_expr_int(ty_i64, 2i64)),
        s_dead_then, IR_NONE);

    let s_acc_add: u32 = mir_stmt(IR_STMT_SET, l_acc,
        mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_local(ty_i64, l_acc),
            mir_expr_call(ty_i64, f0, mir_expr_local(ty_i64, l_i), IR_NONE)),
        IR_NONE, IR_NONE);
    let s_i_inc: u32 = mir_stmt(IR_STMT_SET, l_i,
        mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_local(ty_i64, l_i), mir_expr_int(ty_i64, 1i64)),
        IR_NONE, IR_NONE);
    mir_link_stmt(s_acc_add, s_i_inc);

    let s_loop: u32 = mir_stmt(IR_STMT_WHILE, 0u32,
        mir_expr_binop(ty_bool, IR_OP_LT, mir_expr_local(ty_i64, l_i), mir_expr_local(ty_i64, p1n)),
        s_acc_add, IR_NONE);
    let s_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_local(ty_i64, l_acc), IR_NONE, IR_NONE);
    let s_dead_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_int(ty_i64, 999i64), IR_NONE, IR_NONE);

    mir_link_stmt(s_i0, s_acc0);
    mir_link_stmt(s_acc0, s_dead_if);
    mir_link_stmt(s_dead_if, s_loop);
    mir_link_stmt(s_loop, s_ret);
    mir_link_stmt(s_ret, s_dead_ret);
    mir_set_func_body(f1, s_i0);

    let st: IrOptStats = mir_optimize();
    let clen: u32 = c23_emit_module();

    println("===OPT===");
    println("FOLD={} ALG={} PRUNED={} DROPPED={}", st.folded_exprs, st.algebraic_opts, st.pruned_branches, st.dropped_stmts);
    println("===C23_BYTES===");
    let mut i: u32 = 0u32;
    while i < clen {
        println("{}", c23_byte(i));
        i = i + 1u32;
    }
    println("===C23_END===");
    let wlen: u32 = wasm_emit_module();
    println("===WASM_BYTES===");
    i = 0u32;
    while i < wlen {
        println("{}", wasm_byte(i));
        i = i + 1u32;
    }
    println("===WASM_END===");
    return 0;
}
`

func findNodeEmit(t *testing.T) string {
	t.Helper()
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		ms, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(ms) > 0 {
			return ms[len(ms)-1]
		}
	}
	t.Skip("node unavailable")
	return ""
}

func TestEmitPureKuda(t *testing.T) {
	irSrc, err := os.ReadFile("ir.kd")
	if err != nil {
		t.Fatal(err)
	}
	c23Src, err := os.ReadFile("emit_c23.kd")
	if err != nil {
		t.Fatal(err)
	}
	wasmSrc, err := os.ReadFile("emit_wasm32.kd")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Lint & standalone frontend.Compile on BOTH new pure-Kuda backends.
	for _, f := range []struct {
		name string
		src  []byte
	}{
		{"kudac/emit_c23.kd", c23Src},
		{"kudac/emit_wasm32.kd", wasmSrc},
	} {
		rep, err := lint.LintKDSource(f.name, f.src, lint.Options{})
		if err != nil {
			t.Fatalf("lint %s: %v", f.name, err)
		}
		if len(rep.Findings) != 0 {
			t.Fatalf("lint %s findings: %+v", f.name, rep.Findings)
		}
	}

	combined := make([]byte, 0, len(irSrc)+len(c23Src)+len(wasmSrc)+len(emitDriverKD)+16)
	combined = append(combined, irSrc...)
	combined = append(combined, '\n')
	combined = append(combined, c23Src...)
	combined = append(combined, '\n')
	combined = append(combined, wasmSrc...)
	combined = append(combined, '\n')
	combined = append(combined, []byte(emitDriverKD)...)

	mod, diags, err := frontend.Compile("kudac/emit_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	cRes, err := c23.Emit(mod, c23.Options{EmitMainWrapper: true, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit: %v", err)
	}
	if strings.Contains(cRes.Source, "kd_fs_") || strings.Contains(cRes.Source, "memfs") {
		t.Fatal("pure kudac emitters unexpectedly pulled OS/FS/memfs runtime")
	}

	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	tmp := t.TempDir()
	driverC := filepath.Join(tmp, "emit_driver.c")
	driverBin := filepath.Join(tmp, "emit_driver")
	factsPath := filepath.Join(tmp, "facts.json")
	_ = os.WriteFile(driverC, []byte(cRes.Source), 0o600)
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "--facts="+factsPath, driverC, "-o", driverBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc emit_driver failed: %v\n%s", err, string(out))
	}

	// 2. Verify allocates: null and syscall: null on ALL pure emitter + MIR funcs.
	rawFacts, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates any             `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &doc); err != nil {
		t.Fatal(err)
	}
	byName, err := buildSyscallMapFromRaw(rawFacts)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, fn := range doc.Functions {
		if fn.Runtime || strings.HasPrefix(fn.Name, "kd_") || strings.Contains(fn.Name, "main") {
			continue
		}
		checked++
		if fn.Allocates != nil {
			t.Fatalf("pure emitter/MIR func %s allocates: %v", fn.Name, fn.Allocates)
		}
		assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, byName)
	}
	if checked < 10 {
		t.Fatalf("expected >= 10 pure emitter/MIR funcs in facts, got %d", checked)
	}
	t.Logf("ftlc --facts: checked=%d pure funcs, zero_alloc=%d/%d, zero_syscall=%d/%d", checked, checked, checked, checked, checked)

	// 3. Run pure-Kuda dual-backend binary and extract emitted C23 + .wasm bytes!
	rawOut, err := exec.Command(driverBin).CombinedOutput()
	if err != nil {
		t.Fatalf("emit_driver exec failed: %v\n%s", err, string(rawOut))
	}
	outStr := string(rawOut)
	parseByteLines := func(block string) []byte {
		var out []byte
		for _, ln := range strings.Split(strings.TrimSpace(block), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			v, err := strconv.Atoi(ln)
			if err != nil {
				t.Fatalf("bad byte line %q: %v", ln, err)
			}
			out = append(out, byte(v))
		}
		return out
	}
	cStart := strings.Index(outStr, "===C23_BYTES===\n")
	cEnd := strings.Index(outStr, "===C23_END===")
	wStart := strings.Index(outStr, "===WASM_BYTES===\n")
	wEnd := strings.Index(outStr, "===WASM_END===")
	if cStart < 0 || cEnd <= cStart || wStart < 0 || wEnd <= wStart {
		t.Fatalf("missing markers in emit_driver output:\n%s", outStr)
	}
	emittedC := string(parseByteLines(outStr[cStart+len("===C23_BYTES===\n") : cEnd]))
	wasmBytes := parseByteLines(outStr[wStart+len("===WASM_BYTES===\n") : wEnd])
	t.Logf("EMITTED_SIZES c23=%d B wasm=%d B", len(emittedC), len(wasmBytes))

	// 4. Compile & execute PURE-KUDA-EMITTED C23 via ftlc -O3!
	genCPath := filepath.Join(tmp, "gen_with_main.c")
	genBin := filepath.Join(tmp, "gen_bin")
	genDriver := emittedC + "\n#include <stdio.h>\nint main(void) {\n" +
		"  printf(\"%lld,%lld,%lld,%lld\\n\", (long long)fn1(1), (long long)fn1(5), (long long)fn1(10), (long long)fn1(25));\n" +
		"  return 0;\n}\n"
	_ = os.WriteFile(genCPath, []byte(genDriver), 0o600)
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", genCPath, "-o", genBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on pure-Kuda emitted C23: %v\n%s\nC:\n%s", err, string(out), emittedC)
	}
	cOut, err := exec.Command(genBin).CombinedOutput()
	if err != nil {
		t.Fatalf("gen_bin exec failed: %v\n%s", err, string(cOut))
	}
	cVals := strings.TrimSpace(string(cOut))

	// 5. Execute PURE-KUDA-EMITTED .wasm live in Node (verifying 0 imports)!
	node := findNodeEmit(t)
	wasmPath := filepath.Join(tmp, "gen.wasm")
	_ = os.WriteFile(wasmPath, wasmBytes, 0o600)
	js := `
const fs = require("node:fs");
const m = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
const imps = WebAssembly.Module.imports(m);
if (imps.length !== 0) throw new Error("expected 0 imports, got " + JSON.stringify(imps));
const e = new WebAssembly.Instance(m, {}).exports;
console.log([1n, 5n, 10n, 25n].map(n => e.fn1(n).toString()).join(","));
`
	wOut, err := exec.Command(node, "-e", js, wasmPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed on pure-Kuda emitted .wasm: %v\n%s", err, string(wOut))
	}
	wVals := strings.TrimSpace(string(wOut))

	// Ground truth: sum_{i=0..n-1} (4*i + 5) = 2*n*(n-1) + 5*n => n=1:5, n=5:65, n=10:230, n=25:1325!
	const want = "5,65,230,1325"
	if cVals != want || wVals != want {
		t.Fatalf("dual-backend mismatch: want=%q c23=%q wasm=%q\nC:\n%s", want, cVals, wVals, emittedC)
	}
	t.Logf("DUAL_BACKEND_PARITY_OK want=%s c23=%s wasm=%s (0 imports, 0 Go emitter code!)", want, cVals, wVals)
}
