package ptx_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const rowShift = `pkg rows
@repr(c)
struct Pair { a: f32, b: f32, }

@fastmath
@export("shift_norm")
func shift_norm(x: []f32, controls: []Pair, out: []mut f32, width: f32) {
    var sum: f32 = 0.0f32
    for j in 0..x.len {
        let t = x[j] + controls[0].a
        sum = sum + t*t
    }
    let scale = 1.0f32 / math.sqrt(sum/width + 0.00001f32)
    par for i in 0..out.len {
        out[i] = (x[i] + controls[0].a) * scale + controls[0].b
    }
}
`

func TestBlockRows(t *testing.T) {
	for _, optimized := range []bool{false, true} {
		mod := compile(t, rowShift)
		if optimized {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		if code, err := ptx.EmitWithGroups(mod, "sm_75", 2); err == nil || code != "" {
			t.Fatal("unexpected implicit broadcast")
		}
		opt := ptx.Options{Groups: 5, Rows: true}
		code, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := ptx.EmitWithOptions(mod, "sm_75", opt); err != nil || again != code {
			t.Fatal("unstable output")
		}
		entries := strings.Split(code, ".visible .entry ")[1:]
		if len(entries) != 4 {
			t.Fatalf("got %d entries", len(entries))
		}
		for i, suffix := range []string{"", "_grouped", "_rows", "_rows_grouped"} {
			entry := entries[i]
			if !strings.HasPrefix(entry, "shift_norm"+suffix+"(") || strings.Count(entry, "bar.sync 0") != 2 || strings.Contains(entry, "mad.wide.u32 %base1,") || !strings.Contains(entry, "[%arg1+4]") {
				t.Fatalf("incorrect row kernel %s", suffix)
			}
			if i < 2 {
				if strings.Contains(entry, "%row") || !strings.Contains(entry, "or.b32 %extra, %extra, %job") {
					t.Fatalf("changed original entry %s", suffix)
				}
				continue
			}
			for _, s := range []string{
				"setp.ge.u32 %p, %row, %rows;\n    @%p bra kd_end;",
				"mul.wide.u32 %byteOffset, %rows, %n;\n    setp.gt.u64 %p, %byteOffset, 4611686018427387903;\n    @%p bra kd_end;",
				"mul.wide.u32 %rowStart, %row, %n;",
				"mul.lo.u64 %byteOffset, %rowStart, 4;",
				"mad.wide.u32 %arg1, %row, 8, %arg1;",
				"add.u64 %arg2, %arg2, %byteOffset;",
			} {
				if !strings.Contains(entry, s) {
					t.Fatalf("%s missing %s", suffix, s)
				}
			}
		}
		if !strings.Contains(entries[1], "kd_jobs[160]") || !strings.Contains(entries[2], ".u32 kd_rows,\n    .param .u32 kd_n") ||
			!strings.Contains(entries[3], "kd_jobs[200]") || !strings.Contains(entries[3], "%rows, [%task+28]") || !strings.Contains(entries[3], "%n, [%task+32]") {
			t.Fatal("row descriptor layout mismatch")
		}
		assemble(t, "sm_75", code)
	}
}

func TestBlockRowsOptIn(t *testing.T) {
	for _, src := range []string{normalize, sample} {
		mod := compile(t, src)
		ordinary, err := ptx.Emit(mod, "sm_75")
		if err != nil {
			t.Fatal(err)
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Rows: true})
		if err != nil || !strings.HasPrefix(code, ordinary) {
			t.Fatalf("changed ordinary entry: %v", err)
		}
		if src == normalize && !strings.Contains(code, ".entry normalize_rows(") {
			t.Fatal("missing row entry")
		}
		if src == sample && code != ordinary {
			t.Fatal("elementwise map acquired row entry")
		}
	}
}

func TestBlockRowsRejectsInvalidAccess(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"mixed", "controls[0].b", "controls[i].b"},
		{"writeable", "controls: []Pair", "controls: []mut Pair"},
		{"out_of_bounds", "controls[0].b", "controls[1].b"},
		{"fold_width", "0..x.len", "0..controls.len"},
		{"map_width", "0..out.len", "0..controls.len"},
		{"between_passes", "sum/width", "sum/controls[0].a"},
		{"cross_read", "x[i]", "x[0]"},
		{"shift", "x[i]", "x[i+1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(rowShift, tc.from, tc.to, 1)
			mod := compile(t, src)
			if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Rows: true}); err == nil || code != "" {
				t.Fatal("invalid access accepted")
			}
		})
	}
}

func TestBlockRowsReserveNames(t *testing.T) {
	for _, name := range []string{"normalize_rows", "normalize_rows_grouped"} {
		src := normalize + "\n@export(\"" + name + "\")\nfunc copy(x: []mut f32) { par for i in 0..x.len { x[i] = 2.0f32 } }\n"
		mod := compile(t, src)
		if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Groups: 2, Rows: true}); err == nil || code != "" || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("collision %s: %v", name, err)
		}
	}
}

func TestBlockRowsDescriptorLimit(t *testing.T) {
	// With 15 pointers, a float and n, the ordinary descriptor fits
	// exactly. A second count needs another eight bytes after rounding.
	var args strings.Builder
	for i := range 12 {
		fmt.Fprintf(&args, "extra%d: []f32, ", i)
	}
	src := strings.Replace(normalize, "x: []f32, width: f32, y: []mut f32, eps: f32", args.String()+"x: []f32, y: []mut f32, w: []f32, width: f32", 1)
	mod := compile(t, strings.Replace(src, " + eps", " + 0.00001f32", 1))
	if code, err := ptx.EmitWithGroups(mod, "sm_75", 32); err != nil || !strings.Contains(code, "kd_jobs[4096]") {
		t.Fatalf("ordinary limit: %v", err)
	}
	if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Groups: 32, Rows: true}); err == nil || code != "" || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("row descriptor overflow: %v", err)
	}
	if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Groups: 30, Rows: true}); err != nil || !strings.Contains(code, "kd_jobs[4080]") {
		t.Fatalf("row descriptor limit: %v", err)
	}
}

func TestBlockRowsChecksWidestRecord(t *testing.T) {
	src := strings.Replace(rowShift, "x: []f32", "x: []Pair", 1)
	src = strings.ReplaceAll(src, "x[j]", "x[j].b")
	src = strings.ReplaceAll(src, "x[i]", "x[i].b")
	code, err := ptx.EmitWithOptions(compile(t, src), "sm_75", ptx.Options{Rows: true, Groups: 2})
	if err != nil || strings.Count(code, "setp.gt.u64 %p, %byteOffset, 2305843009213693951;") != 2 {
		t.Fatalf("missing size guard for eight-byte records: %v", err)
	}
}
