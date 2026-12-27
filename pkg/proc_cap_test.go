package pkg

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func TestManifestCapabilitiesProcExec(t *testing.T) {
	const src = `pkg proc_app
func main() -> i32 uses /proc:exec {
    let args: [1]str = ["ok"];
    var out: [32]u8;
    var n: usize = 0;
    let r = proc.run("/bin/echo", args[0..1], b"", out[0..32], &mut n, 500);
    return r.val;
}
`
	mod, diags, err := frontend.Compile("main.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	// Allowed when manifest grants /proc:exec.
	if errs := ValidateCapabilities(mod, &Manifest{Capabilities: []string{"/proc:exec"}}); len(errs) != 0 {
		t.Fatalf("expected /proc:exec allowed, got %v", errs)
	}
	// Allowed when manifest grants /proc:ctl.
	if errs := ValidateCapabilities(mod, &Manifest{Capabilities: []string{"/proc:ctl"}}); len(errs) != 0 {
		t.Fatalf("expected /proc:ctl allowed, got %v", errs)
	}
	// Denied when manifest grants only /proc:rw or /fs:ro.
	if errs := ValidateCapabilities(mod, &Manifest{Capabilities: []string{"/proc:rw"}}); len(errs) == 0 {
		t.Fatalf("expected KD4202 when manifest grants only /proc:rw")
	}
	if errs := ValidateCapabilities(mod, &Manifest{Capabilities: []string{"/fs:ro"}}); len(errs) == 0 {
		t.Fatalf("expected KD4202 when manifest grants only /fs:ro")
	}
}
