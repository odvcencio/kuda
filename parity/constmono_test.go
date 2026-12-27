package parity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

const constMonoSrc = `pkg constmono

@requires(N >= 1)
struct ArrayVec<T, const N: usize> {
    data: [N]T,
    len: u32,
}

func (v: &mut ArrayVec<T, N>) push(val: T) -> bool {
    if v.len >= (N as u32) {
        return false
    }
    v.data[v.len as usize] = val
    v.len = v.len + 1u32
    return true
}

func (v: &mut ArrayVec<T, N>) pop() -> ?T {
    if v.len == 0u32 {
        return none
    }
    v.len = v.len - 1u32
    return some(v.data[v.len as usize])
}

@requires(N >= 1)
struct Ring<T, const N: usize> {
    data: [N]T,
    head: u32,
    len: u32,
}

func (r: &mut Ring<T, N>) push(val: T) -> bool {
    let capacity: u32 = N as u32
    if r.len >= capacity {
        return false
    }
    var tail: u32 = r.head + r.len
    if (capacity & (capacity - 1u32)) == 0u32 {
        tail = tail & (capacity - 1u32)
    } else if tail >= capacity {
        tail = tail % capacity
    }
    r.data[tail as usize] = val
    r.len = r.len + 1u32
    return true
}

func (r: &mut Ring<T, N>) pop() -> ?T {
    let capacity: u32 = N as u32
    if r.len == 0u32 {
        return none
    }
    let val: T = r.data[r.head as usize]
    var next: u32 = r.head + 1u32
    if (capacity & (capacity - 1u32)) == 0u32 {
        next = next & (capacity - 1u32)
    } else if next >= capacity {
        next = 0u32
    }
    r.head = next
    r.len = r.len - 1u32
    return some(val)
}

@requires(N >= 1)
struct BitSet<const N: usize> {
    words: [1 + (N - 1) / 64]u64,
}

func (bs: &mut BitSet<N>) set(bit: usize) {
    if bit >= N {
        return
    }
    let w: usize = bit >> 6
    bs.words[w] = bs.words[w] | (1u64 << ((bit & 63) as u64))
}

func (bs: &BitSet<N>) test(bit: usize) -> bool {
    if bit >= N {
        return false
    }
    let w: usize = bit >> 6
    return (bs.words[w] & (1u64 << ((bit & 63) as u64))) != 0u64
}

func (bs: &mut BitSet<N>) union(other: &BitSet<N>) {
    let num_words: usize = 1 + (N - 1) / 64
    for i in 0..num_words {
        bs.words[i] = bs.words[i] | other.words[i]
    }
    let rem: u64 = (N % 64) as u64
    if rem != 0u64 {
        bs.words[num_words - 1] = bs.words[num_words - 1] & ((1u64 << rem) - 1u64)
    }
}

@budget(stack = 32KiB, alloc = 0)
func ConstMonoCheck() -> i64 {
    var a8: ArrayVec<u32, 8>
    var a16: ArrayVec<u32, 16>
    var a16h: ArrayVec<u32, 0x10>
    var a16e: ArrayVec<u32, {8 + 8}>
    for i in 0..8 {
        let _ok1: bool = a8.push((i as u32) + 1u32)
        let _ok2: bool = a16.push((i as u32) * 2u32)
    }
    let _ok3: bool = a16h.push(10u32)
    let _ok4: bool = a16e.push(20u32)
    let v8: u32 = a8.pop() ?? 0u32
    let v16: u32 = a16.pop() ?? 0u32
    let vh: u32 = a16h.pop() ?? 0u32
    let ve: u32 = a16e.pop() ?? 0u32

    var r7: Ring<u32, 7>
    var rsum: u32 = 0u32
    for i in 0..40 {
        let _p: bool = r7.push((i as u32) + 3u32)
        if i >= 5 {
            rsum = rsum + (r7.pop() ?? 0u32)
        }
    }

    var b1: BitSet<65>
    var b2: BitSet<65>
    b1.set(63)
    b2.set(64)
    b2.words[1] = 0xffffffffffffffffu64
    b1.union(&b2)
    var bbits: i64 = 0
    if b1.test(63) && b1.test(64) && b1.words[1] == 1u64 {
        bbits = 100
    }

    return (v8 as i64) + (v16 as i64) + (vh as i64) + (ve as i64) + (rsum as i64) + bbits
}
`

func TestConstGenericFiveBackendParity(t *testing.T) {
	mod, diags, err := frontend.Compile("constmono.kd", []byte(constMonoSrc))
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(constMonoSrc), diags))
	}

	// Verify canonical specialization and concrete layouts before backends.
	if sd := mod.StructByName("ArrayVec__u32__16"); sd == nil || sd.Size != 68 {
		t.Fatalf("ArrayVec__u32__16 missing or wrong size: %+v", sd)
	}
	if sd := mod.StructByName("BitSet__65"); sd == nil || sd.Size != 16 {
		t.Fatalf("BitSet__65 missing or wrong size: %+v", sd)
	}
	av16Count := 0
	for _, sd := range mod.Structs {
		if sd.Name == "ArrayVec__u32__16" {
			av16Count++
		}
	}
	if av16Count != 1 {
		t.Fatalf("expected 1 canonical ArrayVec__u32__16, got %d", av16Count)
	}

	// Verify freestanding budget: 32KiB stack, alloc=0.
	rep, err := verify.AnalyzeFreestanding(mod)
	if err != nil || !rep.Passed || rep.AllocBytes != 0 {
		t.Fatalf("freestanding budget failed: err=%v\n%s", err, rep.Format())
	}

	// Reference: MIRI.
	res, err := verify.EvalMIRI(mod, "ConstMonoCheck", nil, verify.MiriConfig{
		MaxSteps:       500_000,
		StrictOverflow: true,
		StrictAliasing: true,
	})
	if err != nil || !res.OK {
		t.Fatalf("MIRI failed: err=%v violations=%+v", err, res.Violations)
	}
	want := res.Value.Int
	if want == 0 {
		t.Fatalf("unexpected zero result from ConstMonoCheck")
	}

	// 1. C23 backend.
	t.Run("c23", func(t *testing.T) {
		ftlc, err := c23.FindFTLC()
		if err != nil {
			t.Skipf("ftlc not found: %v", err)
		}
		art, err := c23.Emit(mod, c23.Options{})
		if err != nil {
			t.Fatalf("c23.Emit: %v", err)
		}
		for _, wantAssert := range []string{
			`_Static_assert(sizeof(kd_ArrayVec__u32__16) == 68`,
			`_Static_assert(sizeof(kd_BitSet__65) == 16`,
			`_Static_assert(offsetof(kd_ArrayVec__u32__16, len) == 64`,
		} {
			if !strings.Contains(art.Source, wantAssert) {
				t.Fatalf("c23 missing %q", wantAssert)
			}
		}
		bin := filepath.Join(t.TempDir(), "constmono")
		driver := art.Source + `
#include <stdio.h>
int main(void) { printf("%lld", (long long)constmono_ConstMonoCheck()); return 0; }
`
		if _, err := c23.BuildCSource(context.Background(), driver, c23.BuildOptions{FTLCPath: ftlc, OutputPath: bin, NoCache: true}); err != nil {
			t.Fatalf("BuildCSource: %v", err)
		}
		out, err := exec.Command(bin).Output()
		if err != nil {
			t.Fatalf("c23 run: %v", err)
		}
		if got := strings.TrimSpace(string(out)); got != fmt.Sprint(want) {
			t.Fatalf("c23 got %s, want %d", got, want)
		}
	})

	// 2. WASM32 backend.
	t.Run("wasm32", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node not available")
		}
		art, err := wasm32.EmitArtifact(mod)
		if err != nil {
			t.Fatalf("wasm32.EmitArtifact: %v", err)
		}
		wasmPath := filepath.Join(t.TempDir(), "constmono.wasm")
		if err := os.WriteFile(wasmPath, art.Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf(`const fs=require("fs");(async()=>{const {instance}=await WebAssembly.instantiate(fs.readFileSync(%q),{env:{}});console.log(instance.exports.ConstMonoCheck().toString());})();`, wasmPath)
		out, err := exec.Command(node, "-e", script).Output()
		if err != nil {
			t.Fatalf("wasm32 run: %v", err)
		}
		if got := strings.TrimSpace(string(out)); got != fmt.Sprint(want) {
			t.Fatalf("wasm32 got %s, want %d", got, want)
		}
	})

	// 3. GoPkg backend (purego).
	t.Run("gopkg", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := gopkg.Emit(mod, dir, gopkg.Options{
			PackageName: "constmono",
			ModulePath:  "example.com/constmono",
			PureGoOnly:  true,
		}); err != nil {
			t.Fatalf("gopkg.Emit: %v", err)
		}
		cmdDir := filepath.Join(dir, "cmd", "run")
		if err := os.MkdirAll(cmdDir, 0o755); err != nil {
			t.Fatal(err)
		}
		driver := fmt.Sprintf(`package main
import (
	"fmt"
	"example.com/constmono"
)
func main() { fmt.Print(constmono.%s()) }
`, gopkg.ExportGoName("ConstMonoCheck"))
		if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte(driver), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", "-tags", "purego", "./cmd/run")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gopkg run: %v\n%s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != fmt.Sprint(want) {
			t.Fatalf("gopkg got %s, want %d", got, want)
		}
	})

	// 4. Portable Go backend.
	t.Run("portable", func(t *testing.T) {
		src, err := portable.EmitGoSource(mod)
		if err != nil {
			t.Fatalf("portable.EmitGoSource: %v", err)
		}
		srcStr := string(src)
		if !strings.Contains(srcStr, "[16]uint32") || !strings.Contains(srcStr, "[2]uint64") {
			t.Fatalf("portable output missing concrete fixed arrays")
		}
		// Replace the stub main() generated by portable.EmitGoSource to print ConstMonoCheck().
		idx := strings.LastIndex(srcStr, "\nfunc main()")
		if idx < 0 {
			t.Fatalf("portable output missing func main()")
		}
		callName := "kd_constmono_ConstMonoCheck"
		if !strings.Contains(srcStr, "func "+callName+"(") {
			for _, line := range strings.Split(srcStr, "\n") {
				if strings.HasPrefix(line, "func ") && strings.Contains(line, "ConstMonoCheck(") {
					name := strings.TrimPrefix(line, "func ")
					callName = name[:strings.IndexByte(name, '(')]
					break
				}
			}
		}
		runSrc := srcStr[:idx] + fmt.Sprintf("\nfunc main() { fmt.Print(%s()) }\n", callName)
		if !strings.Contains(runSrc, `"fmt"`) {
			runSrc = strings.Replace(runSrc, "package main\n", "package main\nimport \"fmt\"\n", 1)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/p\n\ngo 1.24\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(runSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("portable run: %v\n%s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != fmt.Sprint(want) {
			t.Fatalf("portable got %s, want %d", got, want)
		}
	})

	// 5. JavaScript backend.
	t.Run("js", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node not available")
		}
		src, err := js.Emit(mod, js.Options{})
		if err != nil {
			t.Fatalf("js.Emit: %v", err)
		}
		jsPath := filepath.Join(t.TempDir(), "constmono.mjs")
		if err := os.WriteFile(jsPath, append(src, []byte("\nconsole.log(ConstMonoCheck().toString());\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(node, jsPath).CombinedOutput()
		if err != nil {
			t.Fatalf("js run: %v\n%s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != fmt.Sprint(want) {
			t.Fatalf("js got %s, want %d", got, want)
		}
	})
}
