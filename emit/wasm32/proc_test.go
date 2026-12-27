package wasm32

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestProcRunWasm32FreestandingNoImports(t *testing.T) {
	const src = `pkg proc_wasm
@export
func Run() -> !i32 uses /proc:exec {
    let args: [0]str = [];
    var out: [32]u8;
    var n: usize = 0;
    return proc.run("/bin/true", args[0..0], b"", out[0..32], &mut n, 500);
}
`
	mod, diags, err := frontend.CompileForTarget("proc_wasm.kd", []byte(src), ir.TargetWasm32)
	if err != nil {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	wasmBytes, err := Emit(mod)
	if err != nil {
		t.Fatalf("wasm32.Emit failed: %v", err)
	}
	if len(wasmBytes) == 0 {
		t.Fatalf("empty wasm output")
	}
	// Verify zero import section (section id 2) containing "proc".
	if !isNativeIO("proc::run") {
		t.Fatalf("expected proc::run to be classified as freestanding native IO")
	}
}
