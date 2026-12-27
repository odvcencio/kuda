package verify_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

const guardDiv = `pkg guarded
pub func safe_div(buf: []i64, idx: usize, denom: i64) -> i64 {
    guard idx < buf.len else { return 0; }
    guard denom != 0 else { return 0; }
    return buf[idx] / denom;
}
`

func TestGuardElision(t *testing.T) {
	const bounds = "guard idx < buf.len else { return 0; }"
	const div = "guard denom != 0 else { return 0; }"
	for _, tc := range []struct {
		name, src  string
		index, div bool
	}{
		{"unsigned", guardDiv, true, true},
		{"signed", strings.Replace(strings.Replace(guardDiv, "idx: usize", "idx: i64", 1), "guard idx <", "guard idx >= 0 && idx <", 1), true, true},
		{"noBounds", strings.Replace(guardDiv, bounds, "", 1), false, true},
		{"noDiv", strings.Replace(guardDiv, div, "", 1), true, false},
		{"weakBounds", strings.Replace(guardDiv, "idx <", "idx <=", 1), false, true},
		{"weakDiv", strings.Replace(guardDiv, "denom !=", "denom >=", 1), true, false},
		{"nested", strings.Replace(guardDiv, bounds, "if idx >= buf.len { if denom == 1 { return 0; } else { return 1; } }", 1), true, true},
		{"changedIndex", strings.Replace(strings.Replace(guardDiv, "idx: usize", "i: usize", 1), bounds, "var idx: usize = i; "+bounds+" idx = buf.len;", 1), false, true},
		{"changedDiv", strings.Replace(strings.Replace(guardDiv, "denom: i64", "d: i64", 1), div, "var denom: i64 = d; "+div+" denom = 0;", 1), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := compileBridgeFixture(t, tc.src, 8)
			res, err := verify.OptimizeWithContractProofs(mod)
			if err != nil {
				t.Fatal(err)
			}
			fn := mod.FuncByName("safe_div")
			bin := fn.Body[len(fn.Body)-1].(*ir.Return).Val.(*ir.Binary)
			get := bin.Left.(*ir.IndexGet)
			if get.CheckElided != tc.index || bin.CheckElided != tc.div {
				t.Fatalf("index=%t div=%t hints=%+v\n%s", get.CheckElided, bin.CheckElided, res.Hints, res.Report.Format())
			}
			c, err := c23.Emit(mod, c23.DefaultOptions())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(c.Source, "kd_trap(2)") == tc.index || strings.Contains(c.Source, "kd_trap(3)") == tc.div {
				t.Fatalf("unexpected traps:\n%s", c.Source)
			}
			if !tc.index || !tc.div {
				wm := compileBridgeFixture(t, tc.src, 4)
				if _, err := verify.OptimizeWithContractProofs(wm); err != nil {
					t.Fatal(err)
				}
				wasm, err := wasm32.Emit(wm)
				if err != nil {
					t.Fatal(err)
				}
				if n := bytes.Count(wasm, wasmTrap); n != 1 {
					t.Fatalf("expected one explicit WASM trap, got %d", n)
				}
			}
			t.Logf("bounds=%t div=%t elided=%d", get.CheckElided, bin.CheckElided, res.Stats.GuardsElided)
		})
	}
}

// if (empty block type), unreachable, end.
var wasmTrap = []byte{0x04, 0x40, 0x00, 0x0b}

func TestGuardElisionWASM(t *testing.T) {
	m := compileBridgeFixture(t, guardDiv, 4)
	before, err := wasm32.Emit(m)
	if err != nil {
		t.Fatal(err)
	}
	res, err := verify.OptimizeWithContractProofs(m)
	if err != nil {
		t.Fatal(err)
	}
	after, err := wasm32.Emit(m)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("WASM %d -> %d bytes, explicit traps %d -> %d, elided=%d", len(before), len(after), bytes.Count(before, wasmTrap), bytes.Count(after, wasmTrap), res.Stats.GuardsElided)
	if len(before) <= len(after) || bytes.Count(before, wasmTrap) != 2 || bytes.Contains(after, wasmTrap) {
		t.Fatalf("before=%x after=%x", before, after)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip(err)
	}
	const js = `
for(const file of process.argv.slice(1)){
 const e=new WebAssembly.Instance(new WebAssembly.Module(require("fs").readFileSync(file))).exports;
 const buf=1024n | (2n<<32n);
 new DataView(e.memory.buffer).setBigInt64(1032,84n,true);
 for (const [i,d,v] of [[1,2n,42n],[1,-3n,-28n],[1,0n,0n],[2,2n,0n],[-1,1n,0n]]) {
    if (e.safe_div(buf,i,d)!==v) throw Error(file+" "+i+" "+d);
 }
}
console.log(process.version);
`
	a, b := filepath.Join(t.TempDir(), "a.wasm"), filepath.Join(t.TempDir(), "b.wasm")
	for path, data := range map[string][]byte{a: before, b: after} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(node, "-e", js, a, b).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Logf("Node %s", out)
}

func TestGuardLoopStoreAndModulo(t *testing.T) {
	const src = `pkg guarded
pub func fill(buf: []mut i64, n: usize, d: i64) -> void {
    for i in 0..n {
        guard i < buf.len else { break; }
        guard d != 0 else { continue; }
        buf[i] = buf[i] % d;
    }
}
`
	m := compileBridgeFixture(t, src, 8)
	res, err := verify.OptimizeWithContractProofs(m)
	if err != nil {
		t.Fatal(err)
	}
	loop := m.FuncByName("fill").Body[0].(*ir.ForRange)
	set := loop.Body[2].(*ir.IndexSet)
	mod := set.Val.(*ir.Binary)
	if !set.CheckElided || !mod.CheckElided || !mod.Left.(*ir.IndexGet).CheckElided || res.Stats.GuardsElided != 3 || !res.Report.AllProven() {
		t.Fatalf("hints=%+v\n%s", res.Hints, res.Report.Format())
	}
	t.Logf("bounds=%d total=%d", res.Stats.ProvenBounds, res.Stats.GuardsElided)
}

func TestGuardHavoc(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   int
		loop bool
	}{
		{"slice", 0, false}, {"index", 1, false}, {"denom", 2, false}, {"loopSlice", 0, true}, {"loopDiv", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := compileBridgeFixture(t, guardDiv, 8)
			fn := m.FuncByName("safe_div")
			ret := fn.Body[2].(*ir.Return)
			bin := ret.Val.(*ir.Binary)
			get := bin.Left.(*ir.IndexGet)
			p := fn.Params[tc.id]
			addr := &ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: p.ID, Ty: p.Type}, Ty: ir.PtrOf(p.Type, true)}
			write := &ir.Eval{Expr: &ir.Call{FuncName: "replace", Args: []ir.Expr{addr}, IsExtern: true, Ty: ir.TyVoid}}
			if tc.loop {
				fn.Body[2] = &ir.While{Cond: &ir.ConstBool{Val: true}, Body: []ir.Stmt{&ir.Eval{Expr: bin}, write}}
			} else {
				fn.Body = append(fn.Body[:2], write, ret)
			}
			res, err := verify.OptimizeWithContractProofs(m)
			if err != nil {
				t.Fatal(err)
			}
			if get.CheckElided != (tc.id == 2) || bin.CheckElided != (tc.id != 2) {
				t.Fatalf("index=%v div=%v hints=%v", get.CheckElided, bin.CheckElided, res.Hints)
			}
		})
	}
}

func TestGuardLoopMutation(t *testing.T) {
	const src = `pkg guarded
pub func f(xs: []i64, ys: []i64, idx: usize, d: i64) -> i64 {
    var buf: []i64 = xs;
    var denom: i64 = d;
    guard idx < buf.len && denom != 0 else { return 0; }
    var total: i64 = 0;
    for i in 0..2 {
        total = total + buf[idx] / denom;
        buf = ys;
        denom = 0;
    }
    return total;
}
`
	m := compileBridgeFixture(t, src, 8)
	res, err := verify.OptimizeWithContractProofs(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, hint := range res.Hints {
		if hint.Op == "slice_bounds" || hint.Op == "div_non_zero" {
			t.Fatalf("loop-carried mutation retained proof: %+v", hint)
		}
	}
}
