package check_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
)

func checkSingleClean(t *testing.T, name, src string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	_, rep, err := check.CheckPath(p)
	if err != nil {
		t.Fatalf("%s: CheckPath error: %v", name, err)
	}
	if len(rep.Diagnostics) != 0 {
		for _, d := range rep.Diagnostics {
			t.Errorf("%s: unexpected diag %s (%d:%d): %s\n%s", name, d.Diag.Code, d.Diag.Line, d.Diag.Col, d.Diag.Message, d.Rendered)
		}
		t.Fatalf("%s: expected 0 diagnostics, got %d", name, len(rep.Diagnostics))
	}
}

func TestCheckParityGapsClosed(t *testing.T) {
	t.Run("proc_scope_builtin", func(t *testing.T) {
		checkSingleClean(t, "proc_ok.kd", `pkg p
func run_echo() -> !i32 uses /proc:exec {
    var args: [1]str = ["hi"]
    var out: [32]u8
    var n: usize = 0
    return proc.run("/bin/echo", args[0..1], b"", out[0..32], &mut n, 500)
}
`)
	})

	t.Run("iter_combinators", func(t *testing.T) {
		checkSingleClean(t, "iter_ok.kd", `pkg p
func sum_even(xs: []i64) -> i64 {
    let s = xs.iter().filter(|x| x % 2 == 0).sum()
    let c: usize = xs.iter().count()
    let ok: bool = xs.iter().any(|x| x > 0)
    let all_ok: bool = xs.iter().all(|x| x >= 0)
    if ok && all_ok && c > 0 {
        return s
    }
    return 0
}
`)
	})

	t.Run("simd_vec_compat", func(t *testing.T) {
		checkSingleClean(t, "simd_ok.kd", `pkg p
func add_vec(a: Vec<f32, 4>, b: vec4f) -> Vec<f32, 4> {
    let c: Vec<f32, 4> = a + b
    let _x: f32 = c.x
    return c
}
`)
	})

	t.Run("tuple_types", func(t *testing.T) {
		checkSingleClean(t, "tuple_ok.kd", `pkg p
func pair(a: i32, b: bool) -> (i32, bool) {
    return (a, b)
}
`)
	})

	t.Run("error_union_and_enum_struct_variant", func(t *testing.T) {
		checkSingleClean(t, "err_ok.kd", `pkg p
enum ParseErr {
    Empty,
    BadInput { code: i32 },
}
enum IoErr {
    NotFound,
}
func load(flag: bool) -> i32 ! (ParseErr | IoErr) {
    if flag {
        return ParseErr.BadInput.{ code: 7 }
    }
    return 42
}
`)
	})

	t.Run("cap_grant_interface", func(t *testing.T) {
		checkSingleClean(t, "grant_ok.kd", `pkg p
cap Store at "/store" {
    file "data": ro u64,
}
capability Reader {
    read(buf: []mut u8) -> !usize
}
func use_grant(g: Grant<Store, Reader>) {
    g.revoke()
}
func open_and_use() ! uses /store:ro {
    let g = Store_open_data_as_Reader()?
    use_grant(g)
}
`)
	})

	t.Run("bench_methods", func(t *testing.T) {
		checkSingleClean(t, "bench_ok.kd", `pkg p
@bench
func bench_noop(b: &mut Bench) {
    b.ResetTimer()
    b.StartTimer()
    b.StopTimer()
}
`)
	})
}
