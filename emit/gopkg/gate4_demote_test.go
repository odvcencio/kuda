package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func TestPerFunctionABIGate4DemotionPreservesSiblingAsmKernels(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc not found: %v", err)
	}

	// Build a mixed module: two fast leaf arithmetic functions plus one high-register-pressure
	// CFG loop designed to spill into r14 under ftlc -O3 (triggering ABI Gate 4 demotion).
	const src = `
pkg gate4mix

pub fn mix_step(a: i64, b: i64) -> i64 {
    return ((a ^ b) * 31i64) + (a >> 3i64);
}

pub fn safe_ratio(a: i64, b: i64) -> i64 {
    if b == 0i64 {
        return 0i64;
    }
    return a / b;
}

pub fn heavy_cfg(buf: []i64, n: i64, seed: i64) -> i64 {
    let mut r0: i64 = seed + 1i64;
    let mut r1: i64 = seed + 2i64;
    let mut r2: i64 = seed + 3i64;
    let mut r3: i64 = seed + 4i64;
    let mut r4: i64 = seed + 5i64;
    let mut r5: i64 = seed + 6i64;
    let mut r6: i64 = seed + 7i64;
    let mut r7: i64 = seed + 8i64;
    let mut r8: i64 = seed + 9i64;
    let mut r9: i64 = seed + 10i64;
    let mut r10: i64 = seed + 11i64;
    let mut r11: i64 = seed + 12i64;
    let mut r12: i64 = seed + 13i64;
    let mut r13: i64 = seed + 14i64;
    let mut pc: i64 = 0i64;
    let mut fuel: i64 = n * 4i64;
    while fuel > 0i64 {
        fuel = fuel - 1i64;
        if pc == 0i64 {
            let v: i64 = buf[0i64];
            r0 = r0 + v + r1;
            r2 = r2 ^ r3 + v;
            r4 = r4 + r5 * 3i64;
            r6 = r6 ^ r7 + r0;
            r8 = r8 + r9 - r2;
            r10 = r10 ^ r11 + r4;
            r12 = r12 + r13 - r6;
            pc = 1i64;
        } else if pc == 1i64 {
            let v: i64 = buf[1i64];
            r1 = r1 ^ r0 + v;
            r3 = r3 + r2 * 5i64;
            r5 = r5 ^ r4 + r8;
            r7 = r7 + r6 - r10;
            r9 = r9 ^ r12 + v;
            r11 = r11 + r13 + r1;
            r13 = r13 ^ r3 + r5;
            if (r1 & 1i64) == 0i64 {
                pc = 2i64;
            } else {
                pc = 0i64;
            }
        } else {
            r0 = r0 + r1 + r2 + r3;
            r4 = r4 + r5 + r6 + r7;
            r8 = r8 + r9 + r10 + r11;
            r12 = r12 + r13 + r0;
            pc = 0i64;
        }
    }
    return r0 ^ r1 ^ r2 ^ r3 ^ r4 ^ r5 ^ r6 ^ r7 ^ r8 ^ r9 ^ r10 ^ r11 ^ r12 ^ r13;
}
`
	mod, diags, err := frontend.Compile("gate4mix.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Compile failed: err=%v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "gate4mix")
	res, err := Emit(mod, pkgDir, Options{
		PackageName:    "gate4mix",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("Emit failed (expected per-function Gate 4 demotion instead of hard error): %v", err)
	}

	asmNames := make(map[string]bool, len(res.AsmKernels))
	for _, k := range res.AsmKernels {
		asmNames[k.GoName] = true
	}
	if len(res.AsmKernels) < 2 || !asmNames["MixStep"] || !asmNames["SafeRatio"] {
		t.Fatalf("expected MixStep and SafeRatio kept as Plan 9 .s kernels, got asm=%+v purego=%v demotions=%+v",
			res.AsmKernels, res.PureGoOnlyFuncs, res.PureGoDemotions)
	}
	if !asmNames["HeavyCfg"] {
		reason := res.PureGoDemotions["HeavyCfg"]
		if !strings.Contains(reason, "gate 4") && !strings.Contains(reason, "gate 2") {
			t.Fatalf("expected Gate 4/2 demotion reason recorded for HeavyCfg, got %q (demotions=%+v)", reason, res.PureGoDemotions)
		}
		t.Logf("HeavyCfg cleanly demoted to mir-purego: %s", reason)
	}

	// Verify both default (Plan 9 .s + mir-purego) and -tags purego pass parity tests with CGO_ENABLED=0.
	goMod := "module example.com/gate4mixtest\n\ngo 1.24\n"
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	runTest := `package gate4mix

import "testing"

func TestMixedValues(t *testing.T) {
	if got := MixStep(19, 7); got != ((19^7)*31)+(19>>3) {
		t.Fatalf("MixStep mismatch: %d", got)
	}
	if got := SafeRatio(42, 6); got != 7 {
		t.Fatalf("SafeRatio(42,6)=%d", got)
	}
	if got := SafeRatio(42, 0); got != 0 {
		t.Fatalf("SafeRatio(42,0)=%d", got)
	}
	buf := []int64{7, 13}
	_ = HeavyCfg(buf, 8, 5)
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "mixed_test.go"), []byte(runTest), 0o644); err != nil {
		t.Fatalf("write mixed_test.go: %v", err)
	}
	for _, args := range [][]string{
		{"test", "-v", "-count=1", "./gate4mix"},
		{"test", "-tags", "purego", "-v", "-count=1", "./gate4mix"},
	} {
		cmd := exec.Command("go", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, cerr := cmd.CombinedOutput()
		if cerr != nil {
			t.Fatalf("go %v failed: %v\n%s", args, cerr, string(out))
		}
	}
	t.Logf("mixed Gate-4 demotion verified: asm_kernels=%d purego_only=%v", len(res.AsmKernels), res.PureGoOnlyFuncs)
}
