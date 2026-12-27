package frontend

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestProcRunCapabilityAndTypes(t *testing.T) {
	okExec := `pkg p
func Run() -> !i32 uses /proc:exec {
    let args: [1]str = ["hi"];
    var out: [64]u8;
    var n: usize = 0;
    return proc.run("/bin/echo", args[0..1], b"", out[0..64], &mut n, 1000);
}
`
	if _, diags, err := Compile("ok_exec.kd", []byte(okExec)); err != nil {
		t.Fatalf("expected uses /proc:exec to pass, got %v\n%s", err, RenderDiagnostics([]byte(okExec), diags))
	}

	okCtl := strings.Replace(okExec, "uses /proc:exec", "uses /proc:ctl", 1)
	if _, diags, err := Compile("ok_ctl.kd", []byte(okCtl)); err != nil {
		t.Fatalf("expected uses /proc:ctl to subsume /proc:exec, got %v\n%s", err, RenderDiagnostics([]byte(okCtl), diags))
	}

	// Missing capability -> KD4201.
	noCap := strings.Replace(okExec, "uses /proc:exec", "", 1)
	if _, diags, err := Compile("no_cap.kd", []byte(noCap)); err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 without /proc:exec, got err=%v diags=%+v", err, diags)
	}

	// /proc:rw MUST NOT subsume /proc:exec -> KD4201.
	rwDenied := strings.Replace(okExec, "uses /proc:exec", "uses /proc:rw", 1)
	if _, diags, err := Compile("rw_denied.kd", []byte(rwDenied)); err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 for /proc:rw (must not subsume exec), got err=%v diags=%+v", err, diags)
	}

	// /proc:ro MUST NOT subsume /proc:exec -> KD4201.
	roDenied := strings.Replace(okExec, "uses /proc:exec", "uses /proc:ro", 1)
	if _, diags, err := Compile("ro_denied.kd", []byte(roDenied)); err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 for /proc:ro, got err=%v diags=%+v", err, diags)
	}

	// Wrong arity -> KD2040.
	badArity := `pkg p
func Run() -> !i32 uses /proc:exec {
    let args: [0]str = [];
    var out: [16]u8;
    return proc.run("/bin/true", args[0..0], b"", out[0..16]);
}
`
	if _, diags, err := Compile("bad_arity.kd", []byte(badArity)); err == nil || !hasDiagCode(diags, "KD2040") {
		t.Fatalf("expected KD2040 for bad arity, got err=%v diags=%+v", err, diags)
	}

	// Verify CapMode lattice explicitly.
	if m, ok := ir.ParseCapMode("exec"); !ok || m != ir.CapExec || m.String() != "exec" {
		t.Fatalf("ParseCapMode(exec) = (%v, %v)", m, ok)
	}
	if !ir.CapCtl.Subsumes(ir.CapExec) || !ir.CapExec.Subsumes(ir.CapExec) {
		t.Fatalf("expected ctl and exec to subsume exec")
	}
	if ir.CapRW.Subsumes(ir.CapExec) || ir.CapRO.Subsumes(ir.CapExec) || ir.CapWO.Subsumes(ir.CapExec) || ir.CapStat.Subsumes(ir.CapExec) {
		t.Fatalf("non-exec modes must not subsume CapExec")
	}
}
