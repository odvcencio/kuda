package verify_test

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestMIRISnapshot(t *testing.T) {
	src := []byte(`pkg report
struct Pair { count:i64, samples:[3]i64 }
enum Choice { Zero, Active { id:u32, data:Pair } }
var n:i64
func Read()->Choice {
    n += 1
    let v: [3]i64 = [2,3,5]
    return .Active(7,Pair.{ count:n, samples:v })
}
`)
	mod, ds, err := frontend.Compile("report.kd", src)
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics(src, ds))
	}
	run := func(cfg verify.MiriConfig) *verify.MiriResult {
		t.Helper()
		res, err := verify.EvalMIRI(mod, "Read", nil, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	plain := run(verify.MiriConfig{})
	if !plain.OK || plain.Snapshot != nil {
		t.Fatalf("default %v", plain.Format())
	}
	full := run(verify.MiriConfig{CopyResult: true})
	if !full.OK || full.Snapshot == nil {
		t.Fatal(full.Format())
	}
	if full.Steps != plain.Steps+8 {
		t.Fatalf("steps before copy %d, after %d", plain.Steps, full.Steps)
	}
	data := full.Snapshot.Fields["data"]
	samples := data.Fields["samples"]
	if full.Snapshot.Value.AllocID != 0 || full.Snapshot.Value.EnumName != "Choice" ||
		data.Value.AllocID != 0 || samples.Value.BorrowTag != 0 || data.Fields["count"].Value.Int != 1 ||
		len(samples.Items) != 3 || samples.Items[2].Value.Int != 5 {
		t.Fatalf("invalid result %+v", full.Snapshot)
	}
	short := run(verify.MiriConfig{MaxSteps: full.Steps - 1, CopyResult: true})
	if short.OK || short.Snapshot != nil || len(short.Violations) == 0 {
		t.Fatal("returned a partial result at the step limit")
	}
}

func TestMIRISnapshotRejectsPointers(t *testing.T) {
	m := ir.NewModule("refs")
	ty := ir.RefOf(ir.TyI64, false)
	m.Funcs = []*ir.Func{{Name: "leak", Ret: ty, Params: []ir.Local{{ID: 0, Type: ty, IsParam: true}}, Body: []ir.Stmt{&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ty}}}}}
	res, err := verify.EvalMIRI(m, "leak", []verify.MiriValue{{Kind: verify.MiriPtr, Ty: ty}}, verify.MiriConfig{CopyResult: true})
	if err != nil || res.OK || res.Snapshot != nil || len(res.Violations) == 0 {
		t.Fatalf("exported pointer: %+v, %v", res, err)
	}
}
