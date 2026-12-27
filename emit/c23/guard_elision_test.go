package c23_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

func TestGuardElisionNative(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	const src = `pkg guarded
pub func safe_div(buf: []i64, idx: usize, denom: i64) -> i64 {
    guard idx < buf.len else { return 0; }
    guard denom != 0 else { return 0; }
    return buf[idx] / denom;
}
pub func main() -> i32 {
    let buf: [2]i64 = [3, 84];
    if safe_div(buf, 1, 2) != 42 { return 1; }
    if safe_div(buf, 2, 2) != 0 { return 2; }
    if safe_div(buf, 0, 0) != 0 { return 3; }
    return 0;
}
`
	m, d, err := frontend.Compile("guarded.kd", []byte(src))
	if err != nil {
		t.Fatal(err, frontend.RenderDiagnostics([]byte(src), d))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, want := range []int{1, 0} {
		if want == 0 {
			res, err := verify.OptimizeWithContractProofs(m)
			if err != nil {
				t.Fatal(err)
			}
			if res.Stats.GuardsElided != 2 {
				t.Fatalf("stats=%+v", res.Stats)
			}
		}
		run, err := c23.Run(ctx, m, c23.BuildOptions{NoCache: true})
		if err != nil {
			t.Fatal(err)
		}
		b := run.Build
		if run.ExitCode != 0 || !b.AllZeroAlloc {
			t.Fatalf("exit=%d stderr=%s zero alloc=%v", run.ExitCode, run.Stderr, b.AllZeroAlloc)
		}
		for _, trap := range []string{"kd_trap(2)", "kd_trap(3)"} {
			if n := strings.Count(b.CSource, trap); n != want {
				t.Fatalf("%s count=%d want %d", trap, n, want)
			}
		}
		t.Logf("explicit traps=%d ELF=%d B zero_alloc=%t", 2*want, b.BinarySize, b.AllZeroAlloc)
	}
}
