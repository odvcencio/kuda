package verify

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func rtTestCall(name string) ir.Stmt { return &ir.Eval{Expr: &ir.Call{FuncName: name}} }
func rtTestReport(t *testing.T, fns ...*ir.Func) *RealtimeReport {
	t.Helper()
	r, err := VerifyRealtime(&ir.Module{Funcs: fns})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRealtimeDSP(t *testing.T) {
	src := []byte(`pkg dsp
func Scale(x: f32) -> f32 { return x*x }
@realtime
@budget(stack = 1KiB)
func Render(dst: []mut f32) {
    for i in 0..dst.len { dst[i] = Scale(dst[i]) }
}
`)
	mod, ds, err := frontend.Compile("dsp.kd", src)
	if err != nil {
		t.Fatal(ds, err)
	}
	r, err := VerifyRealtime(mod)
	if err != nil || !r.Passed || r.CheckedFuncs != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	mod.FuncByName("Scale").Locals = append(mod.FuncByName("Scale").Locals, ir.Local{Type: ir.ArrayOf(ir.TyF32, 512)})
	r, err = VerifyRealtime(mod)
	if err != nil || r.Passed || !strings.Contains(r.Format(), "Render -> Scale (stack budget exceeded:") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestRealtimeChain(t *testing.T) {
	fs := []ir.UsesRow{{Path: "/fs/samples"}}
	a := &ir.Func{Name: "Render", Attrs: []string{"@realtime"}, Uses: fs, Body: []ir.Stmt{rtTestCall("ProcessEffects")}}
	b := &ir.Func{Name: "ProcessEffects", Uses: fs, Body: []ir.Stmt{&ir.Defer{Body: []ir.Stmt{rtTestCall("UpdatePreset")}}}}
	c := &ir.Func{Name: "UpdatePreset", Body: []ir.Stmt{&ir.Return{Val: &ir.TryExpr{Operand: &ir.Call{FuncName: "LoadFile"}}}}}
	d := &ir.Func{Name: "LoadFile", Uses: fs, Body: []ir.Stmt{rtTestCall("fs::read_file")}}
	dead := &ir.Func{Name: "Unreachable", Body: []ir.Stmt{rtTestCall("malloc")}}
	const want = "realtime contract violation: Render -> ProcessEffects -> UpdatePreset -> LoadFile (blocking filesystem access)"
	for _, r := range []*RealtimeReport{rtTestReport(t, a, b, c, d, dead), rtTestReport(t, dead, d, c, b, a)} {
		if r.Passed || r.CheckedFuncs != 4 || r.Format() != want {
			t.Fatal(r)
		}
	}
}
func TestRealtimeEffects(t *testing.T) {
	for _, test := range []struct {
		name string
		stmt ir.Stmt
		want string
	}{
		{"heap", rtTestCall("heap::alloc"), rtHeap},
		{"lock", rtTestCall("pthread_mutex_lock"), rtLock},
		{"network", rtTestCall("net::dial"), rtNet},
		{"poll", rtTestCall("net::poll"), rtNet},
		{"entropy", rtTestCall("rand::fill"), rtBlock},
		{"syscall", rtTestCall("syscall"), rtBlock},
		{"init", rtTestCall("runtime.init"), rtInit},
		{"unknown", rtTestCall("some_plugin"), "unverified callee: some_plugin"},
		{"indirect", &ir.Eval{Expr: &ir.HostCallValue{}}, rtIndirect},
		{"par", &ir.ParBlock{}, rtSpawn},
		{"parallel range", &ir.ForRange{Parallel: true}, rtSpawn},
		{"channel", &ir.SendStmt{}, rtChannel},
		{"cycle", rtTestCall("Render"), "recursion cycle"},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := rtTestReport(t, &ir.Func{Name: "Render", Attrs: []string{"realtime"}, Body: []ir.Stmt{rtTestCall("Helper")}}, &ir.Func{Name: "Helper", Body: []ir.Stmt{test.stmt}})
			if r.Passed || len(r.Violations) != 1 || r.Violations[0].Reason != test.want {
				t.Fatal(r)
			}
			if test.name == "cycle" && !strings.Contains(r.Format(), "Render -> Helper -> Render") {
				t.Fatal(r)
			}
		})
	}
}

func TestRealtimePeakUsesDeepestLivePath(t *testing.T) {
	a := &ir.Func{Name: "Root", Attrs: []string{"realtime", "budget(stack=96B)"}, Body: []ir.Stmt{
		rtTestCall("Leaf"), rtTestCall("Deep"), &ir.ArenaBlock{Capacity: &ir.ConstInt{Val: 64}, Body: []ir.Stmt{rtTestCall("Leaf")}},
		&ir.ArenaBlock{Capacity: &ir.ConstInt{Val: 64}},
	}}
	b := &ir.Func{Name: "Deep", Body: []ir.Stmt{rtTestCall("Leaf")}}
	c := &ir.Func{Name: "Leaf"}
	if r := rtTestReport(t, a, b, c); !r.Passed {
		t.Fatal(r)
	}
	a.Attrs[1] = "budget(stack=95B)"
	if r := rtTestReport(t, a, b, c); r.Format() != "realtime contract violation: Root -> Leaf (stack budget exceeded: 96 B > 95 B)" {
		t.Fatal(r)
	}
}

func TestRealtimePlan9PathsAndExternCapabilities(t *testing.T) {
	mod := ir.NewModule("audio")
	mod.Externs = []*ir.ExternDecl{{Name: "IO", Uses: []ir.UsesRow{{Path: "/net/tcp"}, {Path: "/fs/temp"}}}}
	mod.Funcs = []*ir.Func{
		{Name: "Render", Attrs: []string{"realtime"}, Body: []ir.Stmt{
			rtTestCall("Connect"),
			&ir.Eval{Expr: &ir.Call{FuncName: "IO", IsExtern: true}},
		}},
		{Name: "Connect", Body: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "plan9.open", Args: []ir.Expr{&ir.ConstStr{Val: "/net/audio"}}}}}},
	}
	const want = `realtime contract violation: Render (blocking filesystem access)
realtime contract violation: Render (blocking network access)
realtime contract violation: Render -> Connect (blocking network access)`
	for i := 0; i < 4; i++ {
		report, err := VerifyRealtime(mod)
		if err != nil || report.Format() != want {
			t.Fatalf("%v: %s", err, report.Format())
		}
	}
}
