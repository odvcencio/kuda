package frontend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

func TestSliceBorrowProof(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
	}{
		{"adjacent", "process(buf[0..512], buf[512..1024])", ""},
		{"reversed", "process(buf[600..1024], buf[0..512])", ""},
		{"boundary", "process(buf[0..mid], buf[mid..buf.len])", ""},
		{"boundary_to_n", "process(buf[0..mid], buf[mid..n])", ""},
		{"helpers", "let l = buf.split_at_mut_left(mid); let r = buf.split_at_mut_right(mid); process(r,l)", ""},
		{"assigned_mid", "var m = mid; m = n; process(buf[0..m],buf[m..n])", ""},
		{"arrays", "var data: [8]u8; process(data[0..4],data[4..8])", ""},
		{"immutable_params", "read(buf,buf)", ""},
		{"overlap", "process(buf[0..513], buf[512..1024])", "KD3002"},
		{"whole", "process(buf,buf)", "KD3002"},
		{"array_coercion", "var data: [8]u8; process(data,data)", "KD3002"},
		{"unknown", "process(buf[a..b], buf[c..d])", "KD3002"},
		{"aliases", "let alias = buf; process(alias, buf[0..mid])", "KD3002"},
		{"different_mid", "process(buf.split_at_mut_left(a), buf.split_at_mut_right(b))", "KD3002"},
		{"changed_mid", "var m = mid; let l = buf[0..m]; m = 1; process(l,buf[m..n])", "KD3002"},
		{"indirect_change", "var m = mid; let l = buf[0..m]; reset(&mut m); process(l,buf[m..n])", "KD3002"},
		{"shadowed_mid", "let l = buf[0..mid]; if true { let mid = a; process(l,buf[mid..n]); }", "KD3002"},
		{"nested_offsets", "let x = buf[2..8]; process(x[0..2],buf[2..4])", "KD3002"},
		{"readonly_overlap", "mix(buf,buf[0..mid])", "KD3002"},
		{"readonly_split", "let ro: []u8 = buf; let l = ro.split_at_mut_left(mid)", "KD3005"},
		{"arity", "let r = buf.split_at_mut_right()", "KD2040"},
		{"wrong_type", "let r = buf.split_at_mut_right(true)", "KD2015"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkBorrowFixture(t, `pkg proof
func process(a: []mut u8, b: []mut u8) {}
func read(a: []u8, b: []u8) {}
func reset(m: &mut usize) { *m = 1; }
func mix(a: []mut u8, b: []u8) {}
func f(buf: []mut u8, mid: usize, n: usize, a: usize, b: usize, c: usize, d: usize) {
    `+tc.body+`
}
`, tc.code)
		})
	}
}

func TestScopedBorrowedViews(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		bad        bool
	}{
		{"local_arrays", "func f() { var a: [8]u8; use(View.{data:a[0..8]}); }", false},
		{"references", "func f() { let x: u32 = 3; var y: u32; refs(Refs.{x:&x, y:&mut y}); }", false},
		{"assigned_input_return", "func f(buf: []mut u8) -> View { var v: View; v.data = buf; return v; }", false},
		{"arena_scalar", "func f() -> u8 { arena a(4KiB) { let v = View.{data:a.alloc(8)}; return v.data[0]; } }", false},
		{"arena_allocations", "func f() { arena a(4KiB) { let x = View.{data:arena.alloc_bytes(a,8)}; let y = View.{data:arena.alloc_bytes(a,8)}; pair(x,y); } }", false},
		{"input_return", "func f(buf: []mut u8) -> View { return View.{data:buf}; }", false},
		{"arena", "func f() { arena a(4KiB) { let tmp = a.alloc(64); use(View.{data:tmp}); } }", false},
		{"separate_fields", "func f(buf: []mut u8, mid: usize) { let p = Pair.{l:buf[0..mid], r:buf[mid..buf.len]}; process(p.l,p.r); }", false},
		{"split_views", "func f(buf: []mut u8, mid: usize) { let x = View.{data:buf.split_at_mut_left(mid)}; pair(x,View.{data:buf.split_at_mut_right(mid)}); }", false},
		{"local_return", "func f() -> View { var a: [8]u8; return View.{data:a[0..8]}; }", true},
		{"array_conversion", "func f() -> View { var a: [8]u8; let v = View.{data:a}; return v; }", true},
		{"nested_copy", "func f() -> Outer { var a: [8]u8; let v = View.{data:a}; let o = Outer.{v:v}; return o; }", true},
		{"call_result", "func f() -> View { var a: [8]u8; return wrap(a); }", true},
		{"local_refs", "func f() -> Refs { let x: u32 = 3; var y: u32; return Refs.{x:&x, y:&mut y}; }", true},
		{"global", "var g: View; func f(buf: []mut u8) { g = View.{data:buf}; }", true},
		{"arena_return", "func f() -> View { arena a(4KiB) { return View.{data:a.alloc(8)}; } }", true},
		{"call_store", "func put(v: &mut View, src: []mut u8) { v.data = src; } func f() { var x: View; arena a(4KiB) { put(&mut x,a.alloc(8)); } }", true},
		{"call_store_alias", "func put(v: &mut View, src: []mut u8) { v.data = src; } func f(buf: []mut u8) { var x: View; put(&mut x,buf); pair(x,View.{data:buf}); }", true},
		{"arena_field", "func f() { var v: View; arena a(4KiB) { v.data = a.alloc(8); } }", true},
		{"arena_struct", "func f() { arena a(4KiB) { var v = View.{data:a.alloc(8)}; arena b(4KiB) { v = View.{data:b.alloc(8)}; } } }", true},
		{"inner_block", "func f() { var v: View; if true { var a: [8]u8; v.data = a[0..8]; } }", true},
		{"write_through", "func f(v: &mut View) { var a: [8]u8; v.data = a[0..8]; }", true},
		{"field_write_return", "func f() -> View { var a: [8]u8; var v: View; v.data = a; return v; }", true},
		{"same_view", "func f(buf: []mut u8) { let x = View.{data:buf}; pair(x,x); }", true},
		{"copied_view", "func f(buf: []mut u8) { let x = View.{data:buf}; let y = x; pair(x,y); }", true},
		{"through_views", "func f(buf: []mut u8) { let x = View.{data:buf}; let y = View.{data:buf[0..2]}; pair(x,y); }", true},
		{"view_and_slice", "func f(buf: []mut u8) { let x = View.{data:buf}; process(x.data,buf); }", true},
		{"reassigned_fields", "func f(buf: []mut u8) { var p: Pair; p.l = buf; p.r = buf; }", true},
		{"stored_through_alias", "func f() -> View { var a: [8]u8; var v: View; let r = &mut v; r.data = a; return v; }", true},
		{"reassigned_branch", "func f(buf: []mut u8, b: []mut u8, flag: bool) { var x = View.{data:buf}; if flag { x = View.{data:b}; } pair(x,View.{data:buf}); }", true},
		{"conditional_return", "func f(buf: []mut u8, flag: bool) -> View { var a: [8]u8; let x = if flag { View.{data:a} } else { View.{data:buf} }; return x; }", true},
		{"two_fields", "func f(buf: []mut u8) { let p = Pair.{l:buf, r:buf}; }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := ""
			if tc.bad {
				code = "KD3002"
			}
			checkBorrowFixture(t, `pkg views
struct View { data: []mut u8 }
struct Outer { v: View }
struct Refs { x: &u32, y: &mut u32 }
struct Pair { l: []mut u8, r: []mut u8 }
func use(v: View) { v.data[0] = 1; }
func pair(x: View, y: View) {}
func process(x: []mut u8, y: []mut u8) {}
func refs(v: Refs) { *v.y = *v.x; }
func wrap(a: []mut u8) -> View { return View.{data:a}; }
`+tc.body+"\n", code)
		})
	}
}

func checkBorrowFixture(t *testing.T, src, code string) *ir.Module {
	t.Helper()
	mod, ds, err := Compile("borrow.kd", []byte(src))
	if code == "" && (err != nil || len(ds) != 0) || code != "" && (err == nil || !hasDiagCode(ds, code)) {
		t.Fatalf("want diagnostic %q, got %v\n%s", code, err, RenderDiagnostics([]byte(src), ds))
	}
	return mod
}

const drumSource = `pkg drum
struct DrumState { counters: []mut u32, phase: []mut f64 }
struct DrumTables { exp: [][2]f64, steps: []f64 }
@assert_fact(allocates == none)
func DrumHit(s: DrumState, t: DrumTables) {
    s.counters[0] = s.counters[0] + 1
    s.phase[0] = s.phase[0] + t.steps[0] * t.exp[0][1]
}
@assert_fact(allocates == none)
func process(left: []mut u8, right: []mut u8) {
    for i in 0..left.len { left[i] = 65 }
    for i in 0..right.len { right[i] = 90 }
}
@assert_fact(allocates == none)
func Run(buf: []mut u8, mid: usize, table: [][2]f64) {
    var counters: [1]u32
    var phase: [1]f64
    let steps: [1]f64 = [3.0]
    let state = DrumState.{ counters: counters[0..1], phase: phase[0..1] }
    let tables = DrumTables.{ exp: table, steps: steps[0..1] }
    DrumHit(state, tables)
    process(buf[0..mid], buf[mid..buf.len])
    buf[0] = counters[0] as u8
    buf[1] = phase[0] as u8
}
@assert_fact(allocates == none)
func Split(buf: []mut u8, mid: usize) {
    process(buf.split_at_mut_left(mid), buf.split_at_mut_right(mid))
}
`

func TestBorrowedViewBackends(t *testing.T) {
	mod := checkBorrowFixture(t, drumSource, "")
	if state := mod.StructByName("DrumState"); state == nil || len(state.Fields) != 2 || !state.Fields[0].Type.Mutable {
		t.Fatal("missing mutable DrumState fields in MIR")
	}
	if out, err := js.Emit(mod, js.Options{}); err != nil || len(out) == 0 {
		t.Errorf("js: %v", err)
	}
	if out, err := portable.EmitGoSource(mod); err != nil || len(out) == 0 {
		t.Errorf("portable: %v", err)
	}
	if files, _, err := gopkg.EmitFiles(mod, gopkg.Options{PureGoOnly: true}); err != nil || len(files) == 0 {
		t.Errorf("gopkg: %v", err)
	}
	if out, err := wasm32.Emit(mod); err != nil || len(out) == 0 {
		t.Errorf("wasm32: %v", err)
	}
}

func TestBorrowedDrumHitFTLC(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip(err)
	}
	mod := checkBorrowFixture(t, drumSource, "")
	res, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ptr := range []string{"uint8_t * restrict ptr", "uint32_t * restrict ptr", "double * restrict ptr"} {
		if !strings.Contains(res.Source, ptr) {
			t.Fatalf("missing %q", ptr)
		}
	}
	driver := fmt.Sprintf(`
#include <stdio.h>
int main(void) {
    const double row[] = {1, 7};
    const double *rows[] = {row};
    uint8_t out[16] = {0};
    %s((kd_slice_mut_u8){out,8}, 3, (kd_slice_arr2_f64){rows,1});
    %s((kd_slice_mut_u8){out+8,8}, 5);
    return fwrite(out,1,sizeof(out),stdout)==sizeof(out) ? 0 : 1;
}
`, res.FuncNames["Run"], res.FuncNames["Split"])
	dir := t.TempDir()
	c, bin, facts := filepath.Join(dir, "test.c"), filepath.Join(dir, "test"), filepath.Join(dir, "facts.json")
	if err := os.WriteFile(c, []byte(res.Source+driver), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+facts, c, "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(facts)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Functions []struct {
			Name      string
			Allocates json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	checked := map[string]bool{}
	for _, fn := range report.Functions {
		if string(fn.Allocates) == "null" {
			checked[fn.Name] = true
		}
	}
	for _, name := range []string{"Run", "DrumHit", "process", "Split"} {
		if !checked[res.FuncNames[name]] {
			t.Errorf("missing allocates: null for %s (%s), got %v", name, res.FuncNames[name], checked)
		}
	}
	got, err := exec.Command(bin).CombinedOutput()
	want := []byte("\x01\x15AZZZZZAAAAAZZZ")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("run: %v, got %x, want %x", err, got, want)
	}
	t.Logf("DrumHit, process, Run, Split: allocates: null, stdout=%x", got)
}
