package frontend_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestV0101ParenDerefAssignAndStrLenParity(t *testing.T) {
	const src = `pkg v0101_reg

func SetU64(mut x: &mut u64) {
    (*x) = 7u64
}

func BumpU64Deep(mut x: &mut u64) {
    ((*x)) += 3u64
}

func SetI64(mut x: &mut i64) {
    (*x) = -9i64
}

func SetI32(mut x: &mut i32) {
    (*x) = 42i32
}

func StrLenOf(s: str) -> usize {
    return str.len(s)
}

func main() -> i32 {
    var a: u64 = 0u64
    var b: i64 = 0i64
    var c: i32 = 0i32
    SetU64(&mut a)
    BumpU64Deep(&mut a)
    SetI64(&mut b)
    SetI32(&mut c)
    let n: usize = StrLenOf("hello-delta")
    if a == 10u64 && b == -9i64 && c == 42i32 && n == 11usize {
        println("V0101_OK u64={} i64={} i32={} len={}", a, b, c, n)
        return 0
    }
    return 1
}
`
	mod, diags, err := frontend.Compile("v0101_reg.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Compile failed: err=%v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	for _, fnName := range []string{"SetU64", "BumpU64Deep", "SetI64", "SetI32"} {
		fn := mod.FuncByName(fnName)
		if fn == nil || len(fn.Body) == 0 {
			t.Fatalf("missing lowered body for %s", fnName)
		}
		if _, ok := fn.Body[0].(*ir.MemStore); !ok {
			t.Fatalf("expected %s body[0] to be *ir.MemStore, got %T", fnName, fn.Body[0])
		}
	}

	// Verify check/ accepts str.len(s) and parenthesized deref assignment with 0 diagnostics.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "v0101_reg.kd"), []byte(src), 0o600); err != nil {
		t.Fatalf("write tmp: %v", err)
	}
	idx, cres, err := check.CheckPath(dir)
	if err != nil {
		t.Fatalf("check.CheckPath: %v", err)
	}
	defer idx.Layer.Close()
	if len(cres.Diagnostics) != 0 {
		t.Fatalf("expected 0 check diagnostics, got %+v", cres.Diagnostics)
	}

	// 1. Live C23 execution (ftlc -O3 --facts, zero_alloc=true).
	if ftlcPath, ferr := c23.FindFTLC(); ferr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		emitOpts := c23.DefaultOptions()
		rr, rerr := c23.Run(ctx, mod, c23.BuildOptions{
			FTLCPath:    ftlcPath,
			OutputPath:  filepath.Join(t.TempDir(), "v0101_reg"),
			EmitOptions: &emitOpts,
		})
		if rerr != nil {
			t.Fatalf("c23.Run failed: %v", rerr)
		}
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "V0101_OK u64=10 i64=-9 i32=42 len=11" {
			t.Fatalf("unexpected C23 result: exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if rr.Build.Receipt != nil {
			for _, f := range rr.Build.Receipt.Functions {
				if f.Effects.Allocates != nil {
					t.Fatalf("expected zero-alloc fn %s, got allocates=%+v", f.Name, f.Effects.Allocates)
				}
			}
		}
		t.Logf("C23 OK: ELF=%d B zero_alloc=true stdout=%q", rr.Build.BinarySize, strings.TrimSpace(rr.Stdout))
	}

	// 2. Live WASM32 execution via Node.
	wmod, wdiags, werr := frontend.CompileForTarget("v0101_reg.kd", []byte(src), ir.TargetWasm32, "SetU64", "BumpU64Deep", "SetI64", "SetI32", "StrLenOf")
	if werr != nil || len(wdiags) > 0 {
		t.Fatalf("CompileForTarget(wasm32) failed: err=%v\n%s", werr, frontend.RenderDiagnostics([]byte(src), wdiags))
	}
	wres, werr := wasm32.Emit(wmod)
	if werr != nil {
		t.Fatalf("wasm32.Emit failed: %v", werr)
	}
	if nodeBin, nerr := exec.LookPath("node"); nerr == nil {
		tmp := t.TempDir()
		pw := filepath.Join(tmp, "v0101.wasm")
		pj := filepath.Join(tmp, "run.js")
		if err := os.WriteFile(pw, wres, 0o644); err != nil {
			t.Fatalf("write wasm: %v", err)
		}
		js := `const fs = require("fs");
const exp = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const dv = new DataView(exp.memory.buffer);
const enc = new TextEncoder().encode("hello-delta");
new Uint8Array(exp.memory.buffer, 2048, enc.length).set(enc);
const packedStr = BigInt(2048) | (BigInt(enc.length) << 32n);
dv.setBigUint64(1024, 0n, true);
dv.setBigInt64(1032, 0n, true);
dv.setInt32(1040, 0, true);
exp.SetU64(1024);
exp.BumpU64Deep(1024);
exp.SetI64(1032);
exp.SetI32(1040);
const a = dv.getBigUint64(1024, true);
const b = dv.getBigInt64(1032, true);
const c = dv.getInt32(1040, true);
const n = exp.StrLenOf(packedStr);
if (a !== 10n || b !== -9n || c !== 42 || n !== 11) {
  throw new Error("mismatch: " + a + "," + b + "," + c + "," + n);
}
console.log("WASM_V0101_OK");`
		if err := os.WriteFile(pj, []byte(js), 0o644); err != nil {
			t.Fatalf("write js: %v", err)
		}
		out, oerr := exec.Command(nodeBin, pj, pw).CombinedOutput()
		if oerr != nil || !strings.Contains(string(out), "WASM_V0101_OK") {
			t.Fatalf("Node wasm32 failed: %v\n%s", oerr, string(out))
		}
		t.Logf("WASM32 OK: %d B", len(wres))
	}

	// 3. GoPkg emission & live execution.
	gmod, gdiags, gerr := frontend.CompileForTarget("v0101_reg.kd", []byte(src), ir.TargetGoPkg, "SetU64", "BumpU64Deep", "SetI64", "SetI32", "StrLenOf")
	if gerr != nil || len(gdiags) > 0 {
		t.Fatalf("CompileForTarget(gopkg) failed: err=%v\n%s", gerr, frontend.RenderDiagnostics([]byte(src), gdiags))
	}
	files, _, gerr := gopkg.EmitFiles(gmod, gopkg.Options{PackageName: "v0101reg"})
	if gerr != nil {
		t.Fatalf("gopkg.EmitFiles failed: %v", gerr)
	}
	gdir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(gdir, name), content, 0o600); err != nil {
			t.Fatalf("write gopkg %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(gdir, "go.mod"), []byte("module example.com/v0101reg\ngo 1.24\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	goTestSrc := `package v0101reg

import "testing"

func TestParenDerefAndStrLen(t *testing.T) {
	var a uint64
	var b int64
	var c int32
	SetU64(&a)
	BumpU64Deep(&a)
	SetI64(&b)
	SetI32(&c)
	if a != 10 {
		t.Fatalf("u64=%d want 10", a)
	}
	if b != -9 {
		t.Fatalf("i64=%d want -9", b)
	}
	if c != 42 {
		t.Fatalf("i32=%d want 42", c)
	}
	if got := StrLenOf("hello-delta"); got != 11 {
		t.Fatalf("len=%d want 11", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(gdir, "v0101_test.go"), []byte(goTestSrc), 0o600); err != nil {
		t.Fatalf("write v0101_test.go: %v", err)
	}
	cmd := exec.Command("go", "test", "-count=1", ".")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, oerr := cmd.CombinedOutput(); oerr != nil {
		t.Fatalf("gopkg go test failed: %v\n%s", oerr, string(out))
	}

	// 4. Negative immutability checks through parenthesized targets (KD3005).
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"paren_imm_ref", "pkg bad\nfunc F(ro: &u64) { (*ro) = 1u64 }\n"},
		{"paren_imm_let", "pkg bad\nfunc F() { let x: u64 = 0u64\n (x) = 1u64 }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, bdiags, berr := frontend.Compile(tc.name+".kd", []byte(tc.src)); berr == nil || !hasDiagCode(bdiags, "KD3005") {
				t.Fatalf("expected KD3005 for %s, got err=%v diags=%+v", tc.name, berr, bdiags)
			}
		})
	}
}

func TestV0101TailTryVoidAndParenIndexField(t *testing.T) {
	const src = `pkg v0101_tail

struct Cell {
    v: i64,
}

func step(x: i32) -> !void {
    if x == 0 {
        fail 22
    }
}

func get_i32(x: i32) -> !i32 {
    if x == 0 {
        fail 33
    }
    return x
}

func RunVoid(a: i32, b: i32) -> !void {
    step(a)?
    step(b)?
}

func RunNonVoidInVoid(x: i32) -> !void {
    get_i32(x)?
}

func RunVal(x: i32) -> !i32 {
    get_i32(x)?
}

func ParenIndexField() -> i64 {
    var arr: [2]Cell = [Cell.{ v: 10 }, Cell.{ v: 1 }]
    (arr[0]).v += 5
    return arr[0].v
}

func main() -> i32 {
    let r1 = RunVoid(1, 0)
    let r2 = RunVoid(0, 1)
    let r3 = RunVoid(1, 1)
    let r4 = RunNonVoidInVoid(0)
    let r5 = RunNonVoidInVoid(9)
    let r6 = RunVal(0)
    let r7 = RunVal(7)
    let pv = ParenIndexField()
    if r1.err == 22 && r2.err == 22 && r3.err == 0 && r4.err == 33 && r5.err == 0 && r6.err == 33 && r7.err == 0 && r7.val == 7 && pv == 15 {
        println("TAIL_TRY_OK pv={}", pv)
        return 0
    }
    println("TAIL_TRY_FAIL r1={} r2={} r3={} r4={} r5={} r6={} r7e={} r7v={} pv={}", r1.err, r2.err, r3.err, r4.err, r5.err, r6.err, r7.err, r7.val, pv)
    return 1
}
`
	mod, diags, err := frontend.Compile("v0101_tail.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Compile failed: err=%v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	// 1. Live C23 execution (ftlc -O3 --facts, zero_alloc=true).
	if ftlcPath, ferr := c23.FindFTLC(); ferr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		emitOpts := c23.DefaultOptions()
		rr, rerr := c23.Run(ctx, mod, c23.BuildOptions{
			FTLCPath:    ftlcPath,
			OutputPath:  filepath.Join(t.TempDir(), "v0101_tail"),
			EmitOptions: &emitOpts,
		})
		if rerr != nil {
			t.Fatalf("c23.Run failed: %v", rerr)
		}
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "TAIL_TRY_OK pv=15" {
			t.Fatalf("unexpected C23 result: exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if rr.Build.Receipt != nil {
			for _, f := range rr.Build.Receipt.Functions {
				if f.Effects.Allocates != nil {
					t.Fatalf("expected zero-alloc fn %s, got allocates=%+v", f.Name, f.Effects.Allocates)
				}
			}
		}
		t.Logf("C23 tail-try OK: ELF=%d B zero_alloc=true stdout=%q", rr.Build.BinarySize, strings.TrimSpace(rr.Stdout))
	}

	// 2. Live WASM32 execution via Node.
	wmod, wdiags, werr := frontend.CompileForTarget("v0101_tail.kd", []byte(src), ir.TargetWasm32, "RunVoid", "RunNonVoidInVoid", "RunVal", "ParenIndexField")
	if werr != nil || len(wdiags) > 0 {
		t.Fatalf("CompileForTarget(wasm32) failed: err=%v\n%s", werr, frontend.RenderDiagnostics([]byte(src), wdiags))
	}
	wres, werr := wasm32.Emit(wmod)
	if werr != nil {
		t.Fatalf("wasm32.Emit failed: %v", werr)
	}
	if nodeBin, nerr := exec.LookPath("node"); nerr == nil {
		tmp := t.TempDir()
		pw := filepath.Join(tmp, "tail.wasm")
		pj := filepath.Join(tmp, "run.js")
		if err := os.WriteFile(pw, wres, 0o644); err != nil {
			t.Fatalf("write wasm: %v", err)
		}
		js := `const fs = require("fs");
const exp = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const errOf = (r) => Number(BigInt(r) & 0xffffffffn);
const valOf = (r) => Number(BigInt(r) >> 32n);
if (errOf(exp.RunVoid(1, 0)) !== 22) throw new Error("RunVoid(1,0)");
if (errOf(exp.RunVoid(0, 1)) !== 22) throw new Error("RunVoid(0,1)");
if (errOf(exp.RunVoid(1, 1)) !== 0) throw new Error("RunVoid(1,1)");
if (errOf(exp.RunNonVoidInVoid(0)) !== 33) throw new Error("RunNonVoidInVoid(0)");
if (errOf(exp.RunNonVoidInVoid(9)) !== 0) throw new Error("RunNonVoidInVoid(9)");
if (errOf(exp.RunVal(0)) !== 33) throw new Error("RunVal(0)");
const ok7 = exp.RunVal(7);
if (errOf(ok7) !== 0 || valOf(ok7) !== 7) throw new Error("RunVal(7)");
if (Number(exp.ParenIndexField()) !== 15) throw new Error("ParenIndexField");
console.log("WASM_TAIL_TRY_OK");`
		if err := os.WriteFile(pj, []byte(js), 0o644); err != nil {
			t.Fatalf("write js: %v", err)
		}
		out, oerr := exec.Command(nodeBin, pj, pw).CombinedOutput()
		if oerr != nil || !strings.Contains(string(out), "WASM_TAIL_TRY_OK") {
			t.Fatalf("Node wasm32 failed: %v\n%s", oerr, string(out))
		}
		t.Logf("WASM32 tail-try OK: %d B", len(wres))
	}

	// 3. GoPkg emission & live execution.
	gmod, gdiags, gerr := frontend.CompileForTarget("v0101_tail.kd", []byte(src), ir.TargetGoPkg, "RunVoid", "RunNonVoidInVoid", "RunVal", "ParenIndexField")
	if gerr != nil || len(gdiags) > 0 {
		t.Fatalf("CompileForTarget(gopkg) failed: err=%v\n%s", gerr, frontend.RenderDiagnostics([]byte(src), gdiags))
	}
	files, _, gerr := gopkg.EmitFiles(gmod, gopkg.Options{PackageName: "v0101tail"})
	if gerr != nil {
		t.Fatalf("gopkg.EmitFiles failed: %v", gerr)
	}
	gdir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(gdir, name), content, 0o600); err != nil {
			t.Fatalf("write gopkg %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(gdir, "go.mod"), []byte("module example.com/v0101tail\ngo 1.24\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	goTestSrc := `package v0101tail

import "testing"

func TestTailTryAndParenIndexField(t *testing.T) {
	if r := RunVoid(1, 0); r.Err != 22 {
		t.Fatalf("RunVoid(1,0).Err=%d want 22", r.Err)
	}
	if r := RunVoid(0, 1); r.Err != 22 {
		t.Fatalf("RunVoid(0,1).Err=%d want 22", r.Err)
	}
	if r := RunVoid(1, 1); r.Err != 0 {
		t.Fatalf("RunVoid(1,1).Err=%d want 0", r.Err)
	}
	if r := RunNonVoidInVoid(0); r.Err != 33 {
		t.Fatalf("RunNonVoidInVoid(0).Err=%d want 33", r.Err)
	}
	if r := RunNonVoidInVoid(9); r.Err != 0 {
		t.Fatalf("RunNonVoidInVoid(9).Err=%d want 0", r.Err)
	}
	if r := RunVal(0); r.Err != 33 {
		t.Fatalf("RunVal(0).Err=%d want 33", r.Err)
	}
	if r := RunVal(7); r.Err != 0 || r.Val != 7 {
		t.Fatalf("RunVal(7)=%+v want Err=0 Val=7", r)
	}
	if got := ParenIndexField(); got != 15 {
		t.Fatalf("ParenIndexField=%d want 15", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(gdir, "tail_test.go"), []byte(goTestSrc), 0o600); err != nil {
		t.Fatalf("write tail_test.go: %v", err)
	}
	cmd := exec.Command("go", "test", "-count=1", ".")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, oerr := cmd.CombinedOutput(); oerr != nil {
		t.Fatalf("gopkg go test failed: %v\n%s", oerr, string(out))
	}
}
