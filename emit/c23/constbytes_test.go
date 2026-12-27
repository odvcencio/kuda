package c23_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func TestConstBytesReturnStaticLifetime(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	const src = `
pkg constbytes_lifetime

func dot() -> []u8 {
    return b"."
}

func raw_nul_hex() -> []u8 {
    return b"\x00a\xff0"
}

func clobber_stack() -> u64 {
    var buf: [256]u8
    var sum: u64 = 0
    for i in 0..256 {
        buf[i] = 0xAAu8
        sum = sum + (buf[i] as u64)
    }
    return sum
}

pub func main() -> i32 {
    let d = dot()
    let r = raw_nul_hex()
    let _ = clobber_stack()
    if d.len != 1 || d[0] != 0x2Eu8 { return 1 }
    if r.len != 4 || r[0] != 0x00u8 || r[1] != 0x61u8 || r[2] != 0xFFu8 || r[3] != 0x30u8 { return 2 }
    println("CONSTBYTES_STATIC_OK")
    return 0
}
`
	mod, diags, err := frontend.Compile("constbytes_lifetime.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run, err := c23.Run(ctx, mod, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "constbytes_lifetime"),
		OptLevel:   "-O3",
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if strings.Contains(run.Build.CSource, "(const uint8_t[])") {
		t.Fatalf("emitted dangling stack compound literal for ConstBytes")
	}
	if run.ExitCode != 0 || !strings.Contains(run.Stdout, "CONSTBYTES_STATIC_OK") || !run.Build.AllZeroAlloc {
		t.Fatalf("unexpected result: exit=%d zero_alloc=%v stdout=%q stderr=%q",
			run.ExitCode, run.Build.AllZeroAlloc, run.Stdout, run.Stderr)
	}
}
