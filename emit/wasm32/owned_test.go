package wasm32

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestFrameReclamation(t *testing.T) {
	mod := ir.NewModule("ownership")
	call := func(name string) ir.Stmt { return &ir.Eval{Expr: &ir.Call{FuncName: name, Ty: ir.TyVoid}} }
	mod.Funcs = []*ir.Func{
		{Name: "leaf"},
		{Name: "first", Body: []ir.Stmt{call("second"), call("leaf")}},
		{Name: "second", Body: []ir.Stmt{call("first")}},
		{Name: "caller", Body: []ir.Stmt{call("unsafeA")}},
		{Name: "unsafeA", Body: []ir.Stmt{call("unsafeB")}},
		{Name: "unsafeB", Body: []ir.Stmt{call("unsafeA"), &ir.Defer{Body: []ir.Stmt{call("arena.alloc")}}}},
		{Name: "foreign", Body: []ir.Stmt{call("external")}},
	}
	private := privateFrames(mod)
	for _, fn := range mod.Funcs {
		want := fn.Name == "leaf" || fn.Name == "first" || fn.Name == "second"
		if private[fn.Name] != want {
			t.Errorf("reclaiming %s = %t, want %t", fn.Name, private[fn.Name], want)
		}
	}
}

func TestScalarProjectionReclaimsPrivateCall(t *testing.T) {
	const src = `pkg fields
struct Result { value: i64, ok: bool, }
func read(n: i64) -> Result {
    return Result.{ value: n, ok: n >= 0 }
}
func Run(n: usize) -> i64 {
    var total: i64 = 0
    for i in 0..n {
        if read(i as i64).ok {
            total = total + read(i as i64).value
        }
    }
    return total
}
`
	mod, diags, err := frontend.CompileForTarget("fields.kd", []byte(src), ir.TargetWasm32)
	if err != nil {
		t.Fatalf("compile: %v %v", err, diags)
	}
	code, err := Emit(mod)
	if err != nil {
		t.Fatal(err)
	}
	runNodeWasmJSON(t, code, `
import fs from "node:fs"
import assert from "node:assert/strict"
const module = new WebAssembly.Module(fs.readFileSync(process.argv[2]))
const ex = new WebAssembly.Instance(module, {}).exports
const start = ex.__kd_arena_sp.value
for (let i = 0; i < 2; i++) {
    assert.equal(ex.Run(100000), 4999950000n)
    assert.equal(ex.__kd_arena_sp.value, start)
}
console.log("{}")
`)
}
