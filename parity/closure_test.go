package parity

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

const closureParitySrc = `pkg closure_parity

var pair_calls: i64 = 0;

struct MapSlot {
    key: i64,
    state: u8,
    value: i64,
}

struct SimpleMap {
    slots: []mut MapSlot,
}

@budget(stack = 32KiB, alloc = 0)
func Total(xs: []i32, bias: i32) -> i32 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum();
}

@budget(stack = 32KiB, alloc = 0)
func CaseTotal(bias: i64) -> i64 {
    let arr: [4]i32 = [1i32, 2i32, 3i32, 4i32];
    return Total(arr[0..4], bias as i32) as i64;
}

@budget(stack = 32KiB, alloc = 0)
func CaseFold(k: i64) -> i64 {
    let arr: [4]i32 = [1i32, 2i32, 3i32, 4i32];
    return arr.iter().map(|x| (x as i64) + k).fold(10i64, |acc, x| acc + x * 2i64);
}

@budget(stack = 32KiB, alloc = 0)
func CaseReduce(empty: i64) -> i64 {
    let arr: [4]i32 = [3i32, 5i32, 2i32, 8i32];
    if empty != 0 {
        let r = arr[0..0].iter().reduce(|a, b| a + b);
        return r.unwrap_or(-1i32) as i64;
    }
    let r = arr.iter().reduce(|a, b| a + b);
    return r.unwrap_or(-1i32) as i64;
}

@budget(stack = 32KiB, alloc = 0)
func CaseAnyAllFind(target: i64) -> i64 {
    let arr: [5]i32 = [2i32, 4i32, 6i32, 8i32, 10i32];
    let has = arr.iter().any(|x| x == (target as i32));
    let even = arr.iter().all(|x| (x % 2i32) == 0i32);
    let found = arr.iter().find(|x| x > (target as i32)).unwrap_or(-1i32);
    var score: i64 = found as i64;
    if has {
        score = score + 100i64;
    }
    if even {
        score = score + 1000i64;
    }
    return score;
}

@budget(stack = 32KiB, alloc = 0)
func CaseEnumerateAfterFilter(unused: i64) -> i64 {
    let arr: [5]i32 = [1i32, 2i32, 3i32, 4i32, 5i32];
    // Filtered: [2, 4] -> enumerated: (0, 2), (1, 4) -> sum of (idx*10 + val) = 2 + 14 = 16
    return arr.iter().filter(|x| (x % 2i32) == 0i32).enumerate().fold(0i64, |acc, p| {
        let (idx, val) = p;
        acc + (idx as i64) * 10i64 + (val as i64)
    });
}

@budget(stack = 32KiB, alloc = 0)
func CaseZipShort(unused: i64) -> i64 {
    let a: [4]i32 = [1i32, 2i32, 3i32, 4i32];
    let b: [2]i32 = [10i32, 20i32];
    // Stops at shorter input: (1,10) + (2,20) => 1*10 + 2*20 = 50
    return a.iter().zip(b).fold(0i64, |acc, p| {
        let (x, y) = p;
        acc + (x as i64) * (y as i64)
    });
}

@budget(stack = 32KiB, alloc = 0)
func CaseTakeZeroNoRead(unused: i64) -> i64 {
    let arr: [4]i32 = [5i32, 6i32, 7i32, 8i32];
    var reads: i64 = 0;
    let s = arr.iter().take(0).map(|x| {
        reads = reads + 1i64;
        x
    }).sum();
    return (s as i64) * 100i64 + reads;
}

@budget(stack = 32KiB, alloc = 0)
func CaseSkipTake(unused: i64) -> i64 {
    let arr: [6]i32 = [10i32, 20i32, 30i32, 40i32, 50i32, 60i32];
    return arr.iter().skip(2).take(2).sum() as i64;
}

@budget(stack = 32KiB, alloc = 0)
func CaseCollectInto(cap: i64) -> i64 {
    let arr: [5]i32 = [1i32, 2i32, 3i32, 4i32, 5i32];
    var dst: [3]i32 = [0i32, 0i32, 0i32];
    let n = arr.iter().filter(|x| x > 1i32).collect_into(dst[0..(cap as usize)]);
    var total: i64 = (n as i64) * 100i64;
    for i in 0..3 {
        total = total + (dst[i] as i64);
    }
    return total;
}

@budget(stack = 32KiB, alloc = 0)
func CaseChunksExact(unused: i64) -> i64 {
    let arr: [5]i32 = [1i32, 2i32, 3i32, 4i32, 5i32];
    // Exact chunks of 2: [1,2] and [3,4]; remainder [5] ignored.
    return arr.chunks_exact(2).fold(0i64, |acc, c| acc + (c[0] as i64) + (c[1] as i64));
}

@budget(stack = 32KiB, alloc = 0)
func CaseLocalClosure(x: i64) -> i64 {
    let k: i32 = 7i32;
    let add_k = |v: i32| v + k;
    let direct = (|v: i32| v * 3i32)(x as i32);
    return (add_k(direct) as i64);
}

func next_pair() -> (i32, i32) {
    pair_calls = pair_calls + 1i64;
    return (11i32, 22i32);
}

@budget(stack = 32KiB, alloc = 0)
func CaseTupleDestructOnce(unused: i64) -> i64 {
    pair_calls = 0i64;
    let (a, b) = next_pair();
    return pair_calls * 1000i64 + (a as i64) + (b as i64);
}

@budget(stack = 32KiB, alloc = 0)
func CaseMapIterTombstones(unused: i64) -> i64 {
    var slots: [4]MapSlot = [
        MapSlot.{ key: 1i64, state: 0u8, value: 999i64 },
        MapSlot.{ key: 2i64, state: 1u8, value: 20i64 },
        MapSlot.{ key: 3i64, state: 2u8, value: 888i64 },
        MapSlot.{ key: 4i64, state: 1u8, value: 40i64 },
    ];
    let m = SimpleMap.{ slots: slots[0..4] };
    var acc: i64 = 0i64;
    for (k, v) in m {
        acc = acc + k + v;
    }
    return acc;
}
`

func TestWave4AFiveBackendParity(t *testing.T) {
	cases := []parityCase{
		{"CaseTotal", 2, 15, false},
		{"CaseFold", 2, 46, false},
		{"CaseReduce", 0, 18, false},
		{"CaseReduce", 1, -1, false},
		{"CaseAnyAllFind", 6, 1108, false},
		{"CaseAnyAllFind", 5, 1006, false},
		{"CaseEnumerateAfterFilter", 0, 16, false},
		{"CaseZipShort", 0, 50, false},
		{"CaseTakeZeroNoRead", 0, 0, false},
		{"CaseSkipTake", 0, 70, false},
		{"CaseCollectInto", 2, 205, false},
		{"CaseCollectInto", 3, 309, false},
		{"CaseChunksExact", 0, 10, false},
		{"CaseLocalClosure", 5, 22, false},
		{"CaseTupleDestructOnce", 0, 1033, false},
		{"CaseMapIterTombstones", 0, 66, false},
	}

	// 1. Verify @budget(stack = 32KiB, alloc = 0) and compile.
	mod64, diags, err := frontend.Compile("closure_parity.kd", []byte(closureParitySrc))
	if err != nil {
		t.Fatalf("compile (64-bit) failed: %v (diags=%+v)", err, diags)
	}
	rep, err := verify.AnalyzeFreestanding(mod64)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding failed: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("freestanding budget check failed:\n%s", rep.Format())
	}

	// 2. MIRI check
	t.Run("miri", func(t *testing.T) {
		for _, tc := range cases {
			res, err := verify.EvalMIRI(mod64, tc.name, []verify.MiriValue{{Kind: verify.MiriInt, Int: tc.arg, Ty: ir.TyI64}}, verify.MiriConfig{MaxSteps: 100000})
			if err != nil {
				t.Fatalf("MIRI %s(%d) error: %v", tc.name, tc.arg, err)
			}
			if !res.OK {
				t.Fatalf("MIRI %s(%d) failed: %+v", tc.name, tc.arg, res.Violations)
			}
			if res.Value.Int != tc.want {
				t.Fatalf("MIRI %s(%d) = %d, want %d", tc.name, tc.arg, res.Value.Int, tc.want)
			}
		}
	})

	// 3. C23 via ftlc -O3
	if ftlcPath, err := exec.LookPath("ftlc"); err == nil {
		t.Run("c23_ftlc", func(t *testing.T) {
			cMod, _, err := frontend.Compile("closure_parity.kd", []byte(closureParitySrc))
			if err != nil {
				t.Fatalf("recompile for c23 failed: %v", err)
			}
			ir.OptimizeModule(cMod, ir.OptOptions{MaxPasses: 8})
			cRes, err := c23.Emit(cMod, c23.Options{EmitMainWrapper: false, UseFibers: false})
			if err != nil {
				t.Fatalf("c23.Emit failed: %v", err)
			}
			tmp := t.TempDir()
			var drv strings.Builder
			drv.WriteString("#include <stdio.h>\n#include <stdint.h>\n")
			drv.WriteString(cRes.Source)
			drv.WriteString("\nint main(void) {\n")
			for _, tc := range cases {
				sym := cRes.FuncNames[tc.name]
				if sym == "" {
					sym = "kd_" + tc.name
				}
				fmt.Fprintf(&drv, "  printf(\"%%lld\\n\", (long long)%s(%dLL));\n", sym, tc.arg)
			}
			drv.WriteString("  return 0;\n}\n")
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
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) != len(cases) {
				t.Fatalf("expected %d lines, got %d:\n%s", len(cases), len(lines), out)
			}
			for i, tc := range cases {
				got, _ := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
				if got != tc.want {
					t.Fatalf("c23 %s(%d) = %d, want %d", tc.name, tc.arg, got, tc.want)
				}
			}
		})
	} else {
		t.Log("skipping c23_ftlc: ftlc not in PATH")
	}

	// 4. WASM32 via Node
	if nodePath, err := exec.LookPath("node"); err == nil {
		t.Run("wasm32_node", func(t *testing.T) {
			mod32, wdiags, err := frontend.CompileForTarget("closure_parity.kd", []byte(closureParitySrc), ir.TargetWasm32)
			if err != nil {
				t.Fatalf("compile (wasm32) failed: %v (diags=%+v)", err, wdiags)
			}
			ir.OptimizeModule(mod32, ir.OptOptions{MaxPasses: 8})
			wasmBytes, err := wasm32.Emit(mod32)
			if err != nil {
				t.Fatalf("wasm32.Emit failed: %v", err)
			}
			tmp := t.TempDir()
			wasmFile := filepath.Join(tmp, "mod.wasm")
			if err := os.WriteFile(wasmFile, wasmBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			var runner strings.Builder
			runner.WriteString("const fs = require('fs');\n")
			runner.WriteString("(async () => {\n")
			runner.WriteString("  const buf = fs.readFileSync(process.argv[2]);\n")
			runner.WriteString("  const { instance } = await WebAssembly.instantiate(buf, { env: {} });\n")
			runner.WriteString("  const ex = instance.exports;\n")
			for _, tc := range cases {
				fmt.Fprintf(&runner, "  console.log(String(ex.%s(%dn)));\n", tc.name, tc.arg)
			}
			runner.WriteString("})().catch(e => { console.error(e); process.exit(1); });\n")
			jsFile := filepath.Join(tmp, "run.js")
			if err := os.WriteFile(jsFile, []byte(runner.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(nodePath, jsFile, wasmFile).CombinedOutput()
			if err != nil {
				t.Fatalf("wasm32 node run failed: %v\n%s", err, out)
			}
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) != len(cases) {
				t.Fatalf("expected %d lines, got %d:\n%s", len(cases), len(lines), out)
			}
			for i, tc := range cases {
				got, _ := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
				if got != tc.want {
					t.Fatalf("wasm32 %s(%d) = %d, want %d", tc.name, tc.arg, got, tc.want)
				}
			}
		})

		// 5. JS via Node + zero arrow/generator/iterator check
		t.Run("js_node", func(t *testing.T) {
			jsMod, _, err := frontend.Compile("closure_parity.kd", []byte(closureParitySrc))
			if err != nil {
				t.Fatalf("recompile for js failed: %v", err)
			}
			ir.OptimizeModule(jsMod, ir.OptOptions{MaxPasses: 8})
			jsSrc, err := js.Emit(jsMod, js.Options{})
			if err != nil {
				t.Fatalf("js.Emit failed: %v", err)
			}
			code := string(jsSrc)
			if strings.Contains(code, "function*") || strings.Contains(code, "Symbol.iterator") {
				t.Fatalf("generated JS contains generator/iterator object:\n%s", code)
			}
			// Verify hot iterator loop bodies contain zero generated arrow functions.
			for _, part := range strings.Split(code, "while (")[1:] {
				body := strings.SplitN(part, "\n  }\n", 2)[0]
				if strings.Contains(body, "=>") {
					t.Fatalf("generated JS hot loop contains arrow function `=>`:\n%s", body)
				}
			}
			tmp := t.TempDir()
			var runner strings.Builder
			runner.WriteString(code)
			runner.WriteString("\n")
			for _, tc := range cases {
				fmt.Fprintf(&runner, "console.log(String(%s(%dn)));\n", tc.name, tc.arg)
			}
			jsFile := filepath.Join(tmp, "mod.mjs")
			if err := os.WriteFile(jsFile, []byte(runner.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(nodePath, jsFile).CombinedOutput()
			if err != nil {
				t.Fatalf("js node run failed: %v\n%s", err, out)
			}
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) != len(cases) {
				t.Fatalf("expected %d lines, got %d:\n%s", len(cases), len(lines), out)
			}
			for i, tc := range cases {
				got, _ := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
				if got != tc.want {
					t.Fatalf("js %s(%d) = %d, want %d", tc.name, tc.arg, got, tc.want)
				}
			}
		})
	} else {
		t.Log("skipping wasm32_node and js_node: node not in PATH")
	}

	// 6. GoPkg (purego) compilation & execution
	t.Run("gopkg_purego", func(t *testing.T) {
		gMod, _, err := frontend.Compile("closure_parity.kd", []byte(closureParitySrc))
		if err != nil {
			t.Fatalf("recompile for gopkg failed: %v", err)
		}
		ir.OptimizeModule(gMod, ir.OptOptions{MaxPasses: 8})
		tmp := t.TempDir()
		pkgDir := filepath.Join(tmp, "closureparity")
		if _, err := gopkg.Emit(gMod, pkgDir, gopkg.Options{PackageName: "closureparity", PureGoOnly: true}); err != nil {
			t.Fatalf("gopkg.Emit failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module example.com/cp\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var mainGo bytes.Buffer
		mainGo.WriteString("package main\nimport (\n\t\"fmt\"\n\tcp \"example.com/cp/closureparity\"\n)\nfunc main() {\n")
		for _, tc := range cases {
			fmt.Fprintf(&mainGo, "\tfmt.Println(cp.%s(%d))\n", tc.name, tc.arg)
		}
		mainGo.WriteString("}\n")
		if err := os.WriteFile(filepath.Join(tmp, "main.go"), mainGo.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", "-tags", "purego", ".")
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gopkg run failed: %v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != len(cases) {
			t.Fatalf("expected %d lines, got %d:\n%s", len(cases), len(lines), out)
		}
		for i, tc := range cases {
			got, _ := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
			if got != tc.want {
				t.Fatalf("gopkg %s(%d) = %d, want %d", tc.name, tc.arg, got, tc.want)
			}
		}
	})

	// 7. Portable backend compilation & execution
	t.Run("portable_go", func(t *testing.T) {
		pMod, _, err := frontend.Compile("closure_parity.kd", []byte(closureParitySrc))
		if err != nil {
			t.Fatalf("recompile for portable failed: %v", err)
		}
		ir.OptimizeModule(pMod, ir.OptOptions{MaxPasses: 8})
		pSrc, err := portable.EmitGoSource(pMod)
		if err != nil {
			t.Fatalf("portable.EmitGoSource failed: %v", err)
		}
		tmp := t.TempDir()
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
		var drv strings.Builder
		drv.WriteString(src)
		drv.WriteString("\nfunc main() {\n")
		for _, tc := range cases {
			prefix := "kdFn_"
			if !strings.Contains(src, "func "+prefix+tc.name+"(") {
				prefix = "kd_"
			}
			if !strings.Contains(src, "func "+prefix+tc.name+"(") {
				prefix = "kdf_"
			}
			if !strings.Contains(src, "func "+prefix+tc.name+"(") {
				prefix = ""
			}
			fmt.Fprintf(&drv, "\tfmt.Println(%s%s(%d))\n", prefix, tc.name, tc.arg)
		}
		drv.WriteString("}\n")
		if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module example.com/cp\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "main.go"), []byte(drv.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("portable run failed: %v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != len(cases) {
			t.Fatalf("expected %d lines, got %d:\n%s", len(cases), len(lines), out)
		}
		for i, tc := range cases {
			got, _ := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
			if got != tc.want {
				t.Fatalf("portable %s(%d) = %d, want %d", tc.name, tc.arg, got, tc.want)
			}
		}
	})
}
