package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestPlan9AsmStubEscapesRegisterNamedParams(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc not found: %v", err)
	}

	const src = `
pkg regnames

struct Graph {
    Count: i32,
    Weight: i64,
}

// Register-passing path (6 GP args) with names that collide with Go Plan 9 amd64
// registers (g=R14, ax, di, r8), pseudo-register (sp), and return slot (ret).
@export("reg_args_sum")
func reg_args_sum(g: i32, sp: i32, ax: i32, di: i32, r8: i32, ret: i32) -> i32 {
    return g * 3 + sp * 5 + ax * 7 + di * 11 + r8 * 13 + ret * 17
}

// ABI0 frame-pointer LEAQ path (>6 GP args) where slot 0 is named g.
@export("frame_args_sum")
func frame_args_sum(g: i32, fp: i32, sb: i32, pc: i32, bx: i32, cx: i32, dx: i32) -> i32 {
    return g * 2 + fp * 3 + sb * 5 + pc * 7 + bx * 11 + cx * 13 + dx * 17
}

// Pointer-to-struct parameter named g (matches Eusocia kernel Schedule(g: &Graph, ...)).
@export("read_graph_score")
func read_graph_score(g: &Graph, b: &mut Graph, lanes: i32) -> i64 {
    let score = (g.Count + lanes) as i64 + g.Weight
    b.Count = g.Count + lanes
    b.Weight = score
    return score
}
`

	mod, diags, err := frontend.CompileForTarget("regnames.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("frontend.CompileForTarget failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	outDir := filepath.Join(t.TempDir(), "regnames")
	res, err := Emit(mod, outDir, Options{
		PackageName:    "regnames",
		ModulePath:     "example.com/regnames",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("Emit failed: %v", err)
	}
	if len(res.AsmKernels) != 3 {
		t.Fatalf("expected 3 ftlc -O3 asm kernels, got %d (purego=%v demotions=%+v)",
			len(res.AsmKernels), res.PureGoOnlyFuncs, res.PureGoDemotions)
	}

	// Verify non-zero struct-pointer reads/writes match between asm and purego.
	const graphTest = `package regnames

import "testing"

func TestReadGraphScoreNonZero(t *testing.T) {
	in := Graph{Count: 17, Weight: 1000}
	var gotB, wantB Graph
	got := ReadGraphScore(&in, &gotB, 9)
	want := PureGoReadGraphScore(&in, &wantB, 9)
	if got != want || got != 1026 || gotB != wantB {
		t.Fatalf("ReadGraphScore mismatch: got=(%d,%+v) want=(%d,%+v)", got, gotB, want, wantB)
	}
}
`
	if err := os.WriteFile(filepath.Join(outDir, "graph_score_test.go"), []byte(graphTest), 0o644); err != nil {
		t.Fatalf("write graph_score_test.go: %v", err)
	}

	runGo := func(envExtra []string, args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = outDir
		cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
		cmd.Env = append(cmd.Env, envExtra...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v (env=%v) failed: %v\n%s", args, envExtra, err, string(out))
		}
	}

	runGo([]string{"CGO_ENABLED=0"}, "build", "./...")
	runGo([]string{"CGO_ENABLED=0"}, "vet", "./...")
	runGo([]string{"CGO_ENABLED=0"}, "test", "-count=1", "./...")
	runGo([]string{"CGO_ENABLED=0"}, "test", "-tags", "purego", "-count=1", "./...")
	runGo([]string{"CGO_ENABLED=1"}, "test", "-race", "-count=1", "./...")
}
