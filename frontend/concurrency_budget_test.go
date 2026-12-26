package frontend

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestPhase11AParDataRaceFreedomKD3007(t *testing.T) {
	// Valid: disjoint writes, read-read sharing, channel sync, and atomic::* sync.
	okSrc := `
pkg par_ok

pub fn safe_par(base: i64) -> i64 {
    let mut a: i64 = 0;
    let mut b: i64 = 0;
    let mut counter: i64 = 0;
    let ch: chan<i64> = chan<i64>(4);
    par {
        {
            a = base + 1;
            atomic::add_i64(&mut counter, 1);
            ch <- a;
        }
        {
            b = base + 2;
            let _ok: bool = atomic::cas_i64(&mut counter, 0, 1);
            let _v: i64 = <-ch;
        }
    }
    return a + b + counter;
}

pub fn shadow_safe() -> i64 {
    let mut x: i64 = 10;
    par {
        {
            let x: i64 = 1;
            let _y: i64 = x + 1;
        }
        {
            x = 20;
        }
    }
    return x;
}
`
	if _, diags, err := Compile("par_ok.kd", []byte(okSrc)); err != nil {
		t.Fatalf("expected safe par blocks to pass, got err=%v diags=%+v", err, diags)
	}

	// Invalid: write-write, read-write, and mixed atomic/non-atomic conflicts -> KD3007.
	raceCases := []struct {
		name string
		src  string
	}{
		{
			name: "write_write",
			src: `pkg r1
pub fn f() -> i64 {
    let mut x: i64 = 0;
    par {
        { x = 1; }
        { x = 2; }
    }
    return x;
}`,
		},
		{
			name: "read_write",
			src: `pkg r2
pub fn f() -> i64 {
    let mut x: i64 = 0;
    let mut y: i64 = 0;
    par {
        { x = 1; }
        { y = x + 1; }
    }
    return y;
}`,
		},
		{
			name: "mixed_atomic_plain_write",
			src: `pkg r3
pub fn f() -> i64 {
    let mut x: i64 = 0;
    par {
        { atomic::add_i64(&mut x, 1); }
        { x = 9; }
    }
    return x;
}`,
		},
		{
			name: "mutable_slice_race",
			src: `pkg r4
fn fill(b: []mut u8) -> void {}
pub fn f(buf: []mut u8) -> void {
    par {
        { fill(buf); }
        { fill(buf); }
    }
}`,
		},
	}

	for _, tc := range raceCases {
		_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
		if err == nil || !hasDiagCode(diags, "KD3007") {
			t.Fatalf("%s: expected KD3007, got err=%v diags=%+v", tc.name, err, diags)
		}
	}
}

func TestPhase11ABudgetEnforcementKD3006(t *testing.T) {
	okSrc := `
pkg budget_ok

@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)
pub fn bounded_work() -> usize {
    arena outer(32KiB) {
        arena inner(16KiB) {
            let _x: []mut u8 = arena::alloc_bytes(inner, 64);
        }
        let _y: []mut u8 = arena::alloc_bytes(outer, 64);
    }
    // Sequential sibling arena resets peak (max = 48KiB <= 64KiB).
    arena second(48KiB) {
        let _z: []mut u8 = arena::alloc_bytes(second, 32);
    }
    let mut a: i64 = 0;
    let mut b: i64 = 0;
    par {
        { a = 1; }
        { b = 2; }
    }
    return (a + b) as usize;
}
`
	mod, diags, err := Compile("budget_ok.kd", []byte(okSrc))
	if err != nil {
		t.Fatalf("expected valid @budget function to pass, got err=%v diags=%+v", err, diags)
	}
	fn := mod.FuncByName("bounded_work")
	if fn == nil {
		t.Fatalf("missing bounded_work")
	}
	foundBudgetAttr := false
	for _, a := range fn.Attrs {
		if a == "budget(arena=65536,threads=4,disk_write=1048576)" {
			foundBudgetAttr = true
		}
	}
	if !foundBudgetAttr {
		t.Fatalf("expected canonical budget attr in Func.Attrs, got %v", fn.Attrs)
	}

	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "nested_arena_overflow",
			src: `pkg b1
@budget(arena = 64KiB)
pub fn over() -> void {
    arena a(48KiB) {
        arena b(32KiB) {}
    }
}`,
		},
		{
			name: "single_arena_overflow",
			src: `pkg b2
@budget(arena = 16KiB)
pub fn over() -> void {
    arena a(32KiB) {}
}`,
		},
		{
			name: "par_threads_overflow",
			src: `pkg b3
@budget(threads = 2)
pub fn over() -> void {
    let mut x: i64 = 0;
    let mut y: i64 = 0;
    let mut z: i64 = 0;
    par {
        { x = 1; }
        { y = 2; }
        { z = 3; }
    }
}`,
		},
		{
			name: "unknown_budget_key",
			src: `pkg b4
@budget(gpu = 64KiB)
pub fn over() -> void {}`,
		},
		{
			name: "zero_threads",
			src: `pkg b5
@budget(threads = 0)
pub fn over() -> void {}`,
		},
	}

	for _, tc := range badCases {
		_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
		if err == nil || !hasDiagCode(diags, "KD3006") {
			t.Fatalf("%s: expected KD3006, got err=%v diags=%+v", tc.name, err, diags)
		}
	}
}

func TestPhase11AAtomicsCancelMmapMemDiskAndTimeout(t *testing.T) {
	src := `
pkg host_prims

@budget(arena = 64KiB, threads = 2, disk_write = 1MiB)
pub fn demo(path: str) -> !i64 uses /fs:ro {
    let mut counter: i64 = 0;
    atomic::store_i64(&mut counter, 5);
    let _prev: i64 = atomic::add_i64(&mut counter, 3);
    let _sub: i64 = atomic::sub_i64(&mut counter, 1);
    let _swapped: i64 = atomic::xchg_i64(&mut counter, 10);
    let _ok: bool = atomic::cas_i64(&mut counter, 10, 12);
    atomic::fence();
    let val: i64 = atomic::load_i64(&counter);

    let tok: u64 = cancel::token();
    let _c0: bool = cancel::is_cancelled(tok);
    cancel::trigger(tok);
    let _c1: bool = cancel::is_cancelled(tok);

    let _cpus: usize = os::cpu_count();
    let _d: Duration = timeout(50ms);

    let view: []u8 = fs::mmap_ro(path)?;
    fs::munmap(view);

    let _rss: Bytes = mem::rss_bytes();
    disk::set_write_budget(1MiB);
    let _written: Bytes = disk::bytes_written();
    return val;
}
`
	mod, diags, err := Compile("host_prims.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}
	fn := mod.FuncByName("demo")
	if fn == nil {
		t.Fatalf("missing demo")
	}
	want := []string{
		"atomic::load_i64", "atomic::store_i64", "atomic::add_i64", "atomic::sub_i64",
		"atomic::cas_i64", "atomic::xchg_i64", "atomic::fence",
		"cancel::token", "cancel::trigger", "cancel::is_cancelled",
		"os::cpu_count", "timeout",
		"fs::mmap_ro", "fs::munmap",
		"mem::rss_bytes", "disk::set_write_budget", "disk::bytes_written",
	}
	for _, name := range want {
		call, ok := findCallByName(fn, name)
		if !ok {
			t.Fatalf("expected demo to call %s", name)
		}
		if call.IsExtern {
			t.Fatalf("expected %s to lower with IsExtern=false", name)
		}
	}

	if c, _ := findCallByName(fn, "mem::rss_bytes"); c.Ty.Kind != ir.TypeBytes {
		t.Fatalf("mem::rss_bytes type=%s, want Bytes", c.Ty)
	}
	if c, _ := findCallByName(fn, "disk::bytes_written"); c.Ty.Kind != ir.TypeBytes {
		t.Fatalf("disk::bytes_written type=%s, want Bytes", c.Ty)
	}
	if c, _ := findCallByName(fn, "timeout"); c.Ty.Kind != ir.TypeDuration {
		t.Fatalf("timeout type=%s, want Duration", c.Ty)
	}

	// Negative: fs::mmap_ro without /fs:ro -> KD4201.
	badMmap := `
pkg mmap_bad
pub fn bad(path: str) -> ![]u8 { return fs::mmap_ro(path); }
`
	_, diags, err = Compile("mmap_bad.kd", []byte(badMmap))
	if err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 on fs::mmap_ro without /fs:ro, got err=%v diags=%+v", err, diags)
	}

	// Negative: atomic::add_i64 with immutable &x -> KD2015.
	badAtomic := `
pkg atom_bad
pub fn bad() -> i64 {
    let x: i64 = 1;
    return atomic::add_i64(&x, 1);
}
`
	_, diags, err = Compile("atom_bad.kd", []byte(badAtomic))
	if err == nil || !strings.Contains(RenderDiagnostics([]byte(badAtomic), diags), "KD2015") {
		t.Fatalf("expected KD2015 on immutable &x in atomic::add_i64, got err=%v diags=%+v", err, diags)
	}
}
