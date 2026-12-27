package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestAlefConcurrencyAndAVX2MixedModule(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc not present on host: %v", err)
	}

	// Real Kuda (.kd) module mixing:
	//   1. A pure numeric leaf kernel lowered to NOSPLIT Plan 9 .s AVX2 (`dot_product_f32`),
	//   2. A structured Alef `par` + `chan<i64>` producer/consumer fan-out/fan-in pipeline,
	//   3. A deterministic `alt` multi-channel select with `default` arm,
	//   4. Nested `par` blocks sharing outer read-only parameters cleanly with zero races.
	const src = `
pkg alef_mixed

@assert_fact(allocates == none)
@export("dot_product_f32")
func dot_product_f32(a: []f32, b: []f32) -> f32 {
    return simd.dot32_tree_f32(a, b);
}

@export("sum_par_chan")
func sum_par_chan(n: i64) -> i64 {
    let ch1 = chan<i64>(16);
    let ch2 = chan<i64>(16);
    let out = chan<i64>(2);

    par {
        {
            var s1: i64 = 0;
            for i in 0..n {
                s1 = s1 + (i as i64);
            }
            ch1 <- s1;
        }
        {
            var s2: i64 = 0;
            for j in 0..n {
                s2 = s2 + ((j as i64) * 2);
            }
            ch2 <- s2;
        }
        {
            let a = <-ch1;
            let b = <-ch2;
            out <- (a + b);
        }
    }

    return <-out;
}

@export("alt_select_value")
func alt_select_value(pick: i64, x: i64, y: i64) -> i64 {
    let c1 = chan<i64>(1);
    let c2 = chan<i64>(1);
    if pick == 1 {
        c1 <- x;
    } else if pick == 2 {
        c2 <- y;
    }

    var res: i64 = 0;
    alt {
        v1 := <-c1 => {
            res = v1 + 100;
        }
        v2 := <-c2 => {
            res = v2 + 200;
        }
        _ => {
            res = -1;
        }
    }
    return res;
}

@export("nested_par_sum")
func nested_par_sum(n: i64) -> i64 {
    let out = chan<i64>(2);
    par {
        {
            let inner = chan<i64>(2);
            par {
                { inner <- (n * 3); }
                { inner <- (n * 5); }
            }
            let a = <-inner;
            let b = <-inner;
            out <- (a + b);
        }
        {
            out <- (n * 2);
        }
    }
    let p = <-out;
    let q = <-out;
    return p + q;
}
`
	mod, diags, err := frontend.CompileForTarget("alef_mixed.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("frontend.CompileForTarget failed: %v\ndiags=%+v", err, diags)
	}

	outDir := filepath.Join(t.TempDir(), "alefmixed")
	res, err := Emit(mod, outDir, Options{
		PackageName:    "alefmixed",
		ModulePath:     "example.com/alefmixed",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("gopkg.Emit failed: %v", err)
	}

	// Verify pure numeric leaf STILL compiles to NOSPLIT Plan 9 .s AVX2 while concurrent funcs route to Go runtime!
	if len(res.AsmKernels) != 1 || res.AsmKernels[0].GoName != "DotProductF32" {
		t.Fatalf("expected exactly DotProductF32 in AsmKernels, got %+v (purego=%v)", res.AsmKernels, res.PureGoOnlyFuncs)
	}
	if !res.AsmKernels[0].UsesYMM || !res.AsmKernels[0].HasVZeroUp || res.AsmKernels[0].FrameBytes != 0 {
		t.Fatalf("unexpected AVX2/ABI metrics for DotProductF32: %+v", res.AsmKernels[0])
	}
	if len(res.PureGoOnlyFuncs) != 3 {
		t.Fatalf("expected 3 concurrent funcs routed to pure-Go scheduler path, got %v", res.PureGoOnlyFuncs)
	}

	// Verify "sync" is imported in generated MIR file (ParBlock present).
	mirSrc, err := os.ReadFile(filepath.Join(outDir, "alefmixed_mir_purego.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mirSrc), `"sync"`) || !strings.Contains(string(mirSrc), "sync.WaitGroup") || !strings.Contains(string(mirSrc), "select {") {
		t.Fatalf("expected sync.WaitGroup and select in generated purego file:\n%s", string(mirSrc))
	}

	// Add behavioral + goroutine-leak test inside the generated Go package:
	const concTest = `package alefmixed

import (
	"math"
	"runtime"
	"testing"
	"time"
)

func TestAlefConcurrencyAndAVX2(t *testing.T) {
	// 1. AVX2 Plan 9 .s kernel check
	const N = 16384
	a := make([]float32, N)
	b := make([]float32, N)
	var wantDot float64
	for i := 0; i < N; i++ {
		a[i] = float32((i%19)-9) * 0.25
		b[i] = float32((i%11)-5) * 0.5
		wantDot += float64(a[i]) * float64(b[i])
	}
	if got := DotProductF32(a, b); math.Abs(float64(got)-wantDot) > 1e-2 {
		t.Fatalf("DotProductF32 mismatch: got=%v want=%v", got, wantDot)
	}

	baseG := runtime.NumGoroutine()

	// 2. Repeated par + chan<i64> producer/consumer runs
	for trial := 0; trial < 50; trial++ {
		n := int64(trial + 10)
		want := 3 * (n * (n - 1) / 2)
		if got := SumParChan(n); got != want {
			t.Fatalf("trial %d SumParChan(%d): got=%d want=%d", trial, n, got, want)
		}
		if got := NestedParSum(n); got != 10*n {
			t.Fatalf("trial %d NestedParSum(%d): got=%d want=%d", trial, n, got, 10*n)
		}
	}

	// 3. Deterministic alt select + default arm
	if got := AltSelectValue(1, 42, 99); got != 142 {
		t.Fatalf("AltSelectValue(1): got=%d want=142", got)
	}
	if got := AltSelectValue(2, 42, 99); got != 299 {
		t.Fatalf("AltSelectValue(2): got=%d want=299", got)
	}
	if got := AltSelectValue(0, 42, 99); got != -1 {
		t.Fatalf("AltSelectValue(0): got=%d want=-1", got)
	}

	// 4. Verify zero leaked goroutines after structured par scopes exit
	time.Sleep(5 * time.Millisecond)
	if afterG := runtime.NumGoroutine(); afterG > baseG {
		t.Fatalf("goroutine leak detected: base=%d after=%d", baseG, afterG)
	}
}
`
	if err := os.WriteFile(filepath.Join(outDir, "conc_e2e_test.go"), []byte(concTest), 0o644); err != nil {
		t.Fatal(err)
	}

	runGo := func(extraEnv []string, args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = outDir
		cmd.Env = append(append(append([]string{}, os.Environ()...), "GOWORK=off"), extraEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v (%v) failed: %v\n%s\n--- GENERATED MIR ---\n%s", args, extraEnv, err, string(out), string(mirSrc))
		}
		return string(out)
	}

	runGo([]string{"CGO_ENABLED=0"}, "vet", "./...")
	runGo([]string{"CGO_ENABLED=0"}, "test", "-v", "-count=1", "./...")
	raceOut := runGo([]string{"CGO_ENABLED=1"}, "test", "-race", "-v", "-count=1", "./...")
	t.Logf("generated package -race output:\n%s", raceOut)
	runGo([]string{"CGO_ENABLED=0", "GOOS=wasip1", "GOARCH=wasm"}, "build", "./...")
	runGo([]string{"CGO_ENABLED=0", "GOOS=darwin", "GOARCH=arm64"}, "build", "./...")
}

// TestChanWithoutParOmitsSyncImport proves "sync" is NOT imported unless ParBlock is emitted.
func TestChanWithoutParOmitsSyncImport(t *testing.T) {
	const src = `
pkg chan_only

@export("alt_only")
func alt_only(x: i64) -> i64 {
    let ch = chan<i64>(1);
    ch <- x;
    var r: i64 = 0;
    alt {
        v := <-ch => { r = v + 1; }
        _ => { r = -1; }
    }
    return r;
}
`
	mod, diags, err := frontend.CompileForTarget("chan_only.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("frontend.CompileForTarget failed: %v\ndiags=%+v", err, diags)
	}
	outDir := filepath.Join(t.TempDir(), "chanonly")
	if _, err := Emit(mod, outDir, Options{
		PackageName:         "chanonly",
		ModulePath:          "example.com/chanonly",
		AllowPureGoFallback: true,
	}); err != nil {
		t.Fatalf("Emit failed: %v", err)
	}
	mirSrc, err := os.ReadFile(filepath.Join(outDir, "chanonly_mir_purego.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mirSrc), `"sync"`) {
		t.Fatalf("expected unused \"sync\" import to be omitted when no ParBlock is emitted:\n%s", string(mirSrc))
	}
	cmd := exec.Command("go", "vet", "./...")
	cmd.Dir = outDir
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go vet chanonly failed: %v\n%s", err, string(out))
	}
}

func TestPhase11BAtomicsCancelTimeoutAndBudgetParity(t *testing.T) {
	const src = `
pkg phase11_conc

@export("pure_add")
func pure_add(a: i64, b: i64) -> i64 {
    return a + b;
}

@budget(threads = 2, disk_write = 1MiB)
@export("par_atomics_and_cancel")
func par_atomics_and_cancel() -> i64 {
    var counter: i64 = 0;
    let tok: u64 = cancel.token();
    par {
        {
            atomic.add_i64(&mut counter, 10);
            atomic.add_i64(&mut counter, 5);
        }
        {
            atomic.add_i64(&mut counter, 7);
            cancel.trigger(tok);
        }
    }
    atomic.fence();
    let prev_sub: i64 = atomic.sub_i64(&mut counter, 2);
    let _swapped: i64 = atomic.xchg_i64(&mut counter, prev_sub);
    let _ok: bool = atomic.cas_i64(&mut counter, 22, 42);
    if cancel.is_cancelled(tok) {
        return atomic.load_i64(&counter);
    }
    return -1;
}

@export("alt_timeout_stub")
func alt_timeout_stub() -> i64 {
    return 0;
}

@export("host_budget_info")
func host_budget_info() -> u64 {
    disk.set_write_budget(64KiB);
    let cpus: usize = os.cpu_count();
    let rss: Bytes = mem.rss_bytes();
    let written: Bytes = disk.bytes_written();
    if cpus > 0 && rss.as_u64() > 0 && written.as_u64() == 0 {
        return cpus as u64;
    }
    return 0;
}
`
	mod, diags, err := frontend.CompileForTarget("phase11_conc.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("frontend.CompileForTarget failed: %v\ndiags=%+v", err, diags)
	}
	// Replace stub with canonical ir.AltArm timeout(15ms) IR matching verify/ and emit/c23/.
	chTy := ir.ChanOf(ir.TyI64)
	altFn := &ir.Func{
		Name:    "alt_timeout_check",
		Pub:     true,
		Targets: ir.TargetGoPkg,
		Ret:     ir.TyI64,
		Locals: []ir.Local{
			{ID: 0, Name: "ch", RawName: "ch", Type: chTy},
			{ID: 1, Name: "v", RawName: "v", Type: ir.TyI64},
			{ID: 2, Name: "res", RawName: "res", Type: ir.TyI64},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ChanMake{Ty: chTy, Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 1}}},
			&ir.AltBlock{
				Arms: []ir.AltArm{
					{
						IsRecv:  true,
						BindID:  1,
						Channel: &ir.LocalGet{LocalID: 0, Ty: chTy},
						Body:    []ir.Stmt{&ir.LocalSet{LocalID: 2, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}}},
					},
					{
						Channel: &ir.Call{FuncName: "timeout", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyDuration, Val: 15_000_000}}, Ty: ir.TyDuration},
						Body:    []ir.Stmt{&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 777}}},
					},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
		},
	}
	mod.Funcs = append(mod.Funcs, altFn)
	files, res, err := EmitFiles(mod, Options{
		PackageName:         "phase11conc",
		ModulePath:          "example.com/phase11conc",
		AllowPureGoFallback: true,
	})
	if err != nil {
		t.Fatalf("EmitFiles failed: %v", err)
	}
	t.Logf("asm_kernels=%d purego_only=%v", len(res.AsmKernels), res.PureGoOnlyFuncs)

	audit, err := attest.AuditGoPkg(files)
	if err != nil || !audit.OK || audit.Summary["godoc_complete"] != true || len(audit.Findings) != 0 {
		t.Fatalf("AuditGoPkg failed: ok=%v err=%v summary=%+v findings=%+v", audit.OK, err, audit.Summary, audit.Findings)
	}

	outDir := filepath.Join(t.TempDir(), "phase11conc")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const testSrc = `package phase11conc

import (
	"testing"
	"time"
)

func TestPhase11BGeneratedRuntime(t *testing.T) {
	if got := PureAdd(19, 23); got != 42 {
		t.Fatalf("PureAdd = %d, want 42", got)
	}
	for i := 0; i < 20; i++ {
		if got := ParAtomicsAndCancel(); got != 42 {
			t.Fatalf("trial %d ParAtomicsAndCancel = %d, want 42", i, got)
		}
	}
	t0 := time.Now()
	if got := AltTimeoutCheck(); got != 777 {
		t.Fatalf("AltTimeoutCheck = %d, want 777", got)
	}
	if time.Since(t0) < 10*time.Millisecond {
		t.Fatalf("AltTimeoutCheck fired too quickly: %v", time.Since(t0))
	}
	if got := HostBudgetInfo(); got == 0 {
		t.Fatalf("HostBudgetInfo returned 0")
	}
}
`
	if err := os.WriteFile(filepath.Join(outDir, "phase11_generated_test.go"), []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		env  []string
		args []string
	}{
		{[]string{"CGO_ENABLED=0"}, []string{"vet", "./..."}},
		{[]string{"CGO_ENABLED=1"}, []string{"test", "-race", "-v", "-count=1", "./..."}},
	} {
		cmd := exec.Command("go", tc.args...)
		cmd.Dir = outDir
		cmd.Env = append(append(append([]string{}, os.Environ()...), "GOWORK=off"), tc.env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v (%v) failed: %v\n%s", tc.args, tc.env, err, string(out))
		}
	}
}
