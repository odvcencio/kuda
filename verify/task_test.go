package verify

import (
	"fmt"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestTaskAttenuation(t *testing.T) {
	b := ir.TaskBudget{MaxThreads: 1, TimeoutMillis: 10}
	child := &ir.Func{Name: "read", Uses: []ir.UsesRow{{Path: "/fs/a/file", Mode: ir.CapRO}}}
	call := &ir.Call{FuncName: "read"}
	env := ir.Type{Kind: ir.TypeStruct, Name: "Input"}
	root := &ir.Func{Name: "root", Params: []ir.Local{{Type: env}}, Ret: ir.TyVoid, Body: []ir.Stmt{&ir.Eval{Expr: call}}}
	spec := &ir.TaskSpec{Name: "root", EnvType: env, EnvAlign: 1, RetType: ir.TyVoid, Budget: b, Uses: []string{"/fs/a:ro"}}
	m := &ir.Module{Structs: []*ir.StructDef{{Name: "Input", Repr: ir.ReprWire, Align: 1}}, Funcs: []*ir.Func{root, child}, Tasks: []*ir.TaskSpec{spec}}
	want := func(code string) {
		t.Helper()
		fs := VerifyModuleTasks(m, []string{"/fs:rw"}, b)
		if code == "" && len(fs) == 0 {
			return
		}
		if len(fs) != 1 || fs[0].Code != code {
			t.Fatalf("want %q got %+v", code, fs)
		}
	}
	want("")
	child.Uses[0].Mode = ir.CapRW
	want("KD8104")
	child.Uses = nil
	m.Tasks = append(m.Tasks, spec)
	want("KD8107")
	m.Tasks = m.Tasks[:1]
	call.IsExtern = true
	want("KD8105")
	root.Body = []ir.Stmt{&ir.Eval{Expr: &ir.HostCallValue{}}}
	want("KD8105")
	root.Body = nil
	spec.EnvFields = []ir.TaskField{{Type: ir.TyStr}}
	want("KD8102")
	spec.EnvFields[0].Type = ir.TyFid
	want("KD8103")
	spec.EnvFields = nil
	spec.EnvSize = 65536
	m.Structs[0].Size = 65536
	want("KD8106")
	spec.EnvSize = 0
	m.Structs[0].Size = 0
	for i := range 65 {
		m.UsesDict = append(m.UsesDict, fmt.Sprint(i))
	}
	want("KD8108")
}
