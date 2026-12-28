package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const product = `pkg reductions
@fastmath
@export("dot")
func dot(m: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            let a = m[i] * x[j]
            sum = sum + a
        }
        y[row] = sum
    }
}
`

const packed = `
@repr(c)
struct Four { a: f32, b: f32, c: f32, d: f32, }

@fastmath
@export("packed")
func packed(q: []u32, scales: []f32, x: []Four, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            let bits = q[i]
            let a = (((bits >> 4u32) & 15u32) as f32) * x[j].a
            let b = ((bits & 15u32) as f32) * x[j].d
            sum = sum + (a + b) * scales[i / 8]
        }
        y[row] = sum
    }
}
`

func TestRowReductions(t *testing.T) {
	mod := compile(t, product+packed)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.Emit(mod, "sm_75")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(code, "_grouped(") || strings.Count(code, ".visible .entry ") != 2 {
			t.Fatal("unexpected default exports")
		}
		for _, target := range []string{"sm_75", "sm_80", "sm_120"} {
			code, err = ptx.EmitWithGroups(mod, target, 8)
			if err != nil {
				t.Fatal(err)
			}
			again, err := ptx.EmitWithGroups(mod, target, 8)
			if err != nil || code != again {
				t.Errorf("unstable output: %v", err)
			}
			if strings.Count(code, ".visible .entry ") != 4 {
				t.Fatal("wrong grouped entry count")
			}
			for _, entry := range strings.Split(code, ".visible .entry ")[1:] {
				name := strings.SplitN(entry, "(", 2)[0]
				parts := []string{".reqntid 128, 1, 1", "%ctaid.z", "%ctaid.y", "mul.wide.u32 %row64", "setp.ge.u64 %p, %row64", "setp.gt.u64 %p, %wide", "setp.ge.u32 %p, %j, %cols", "@%p bra kd_reduce;", "ld.global", "sub.u32 %left, %cols, %j", "setp.le.u32 %p, %left, 32", "add.u32 %j, %j, 32", "kd_reduce:", "shfl.sync.down.b32 %other, %sum, 16", "shfl.sync.down.b32 %other, %sum, 1,", "setp.ne.u32 %p, %lane, 0", "st.global.f32 [%dst]"}
				tail := entry
				for _, part := range parts {
					_, rest, found := strings.Cut(tail, part)
					if !found {
						t.Fatalf("%s missing or misplaced %q", name, part)
					}
					tail = rest
				}
				if strings.Count(entry, "shfl.sync.down") != 5 || strings.Count(entry, "st.global.") != 1 || strings.Index(entry, "ld.global") < strings.Index(entry, "kd_col:") {
					t.Fatalf("unsafe row or tail in %s", name)
				}
				if strings.HasSuffix(name, "_grouped") {
					size, cols := "kd_jobs[256]", "[%task+28]"
					if name == "packed_grouped" {
						size, cols = "kd_jobs[320]", "[%task+36]"
					}
					guard := strings.Index(entry, "setp.ge.u32 %p, %extra, 8;\n    @%p bra kd_end;")
					if !strings.Contains(entry, size) || !strings.Contains(entry, cols) || guard < 0 || guard > strings.Index(entry, "ld.param.") {
						t.Fatalf("bad group ABI for %s", name)
					}
				} else if !strings.Contains(entry, ".param .u32 kd_rows,\n    .param .u32 kd_cols") {
					t.Fatalf("missing dimensions for %s", name)
				}
				if strings.HasPrefix(name, "packed") {
					for _, part := range []string{"ld.global.v4.f32", "ld.global.u32", "shr.u64 %offset, %flat, 3", "shr.u32", "cvt.rn.f32.u32", "and.b32 %u"} {
						if !strings.Contains(entry, part) {
							t.Fatalf("%s missing %s", name, part)
						}
					}
					if strings.Count(entry, "ld.global.v4.f32") != 1 || strings.Count(entry, "ld.global.u32") != 1 {
						t.Fatal("redundant packed loads")
					}
				}
			}
			assemble(t, target, code)
		}
	}
}

func TestRejectInvalidReduction(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"initial", "= 0.0f32", "= 1.0f32"},
		{"bounds", "0..x.len", "1..x.len"},
		{"cross_row", "m[i]", "m[i+1]"},
		{"wrong_length", "row * x.len", "row * y.len"},
		{"mixed", "m[i] * x[j]", "m[i] + m[j] * x[j]"},
		{"flat_vector", "x[j]", "x[i]"},
		{"recurrence", "m[i] * x[j]", "m[i] * x[j] + sum"},
		{"product", "sum = sum + a", "sum = sum * a"},
		{"column_input_in_store", "y[row] = sum", "y[row] = sum + x[row]"},
		{"shared", "m: []f32", "m: []mut f32"},
		{"read_output", "m[i] * x[j]", "m[i] * x[j] + y[row]"},
		{"non_power_of_two", "i / 8", "i / 3"},
		{"collision", `@export("packed")`, `@export("dot_grouped")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(product+packed, tc.from, tc.to, 1)
			if code, err := ptx.EmitWithGroups(compile(t, src), "sm_80", 4); err == nil || code != "" {
				t.Fatalf("accepted %s: %v", tc.name, err)
			}
		})
	}
	mod := compile(t, product)
	for _, n := range []int{-1, 33} {
		if _, err := ptx.EmitWithGroups(mod, "sm_75", n); err == nil {
			t.Errorf("accepted %d jobs", n)
		}
	}
}

func TestRejectNarrowIndices(t *testing.T) {
	const src = `pkg sum
@fastmath
@export("rows")
func rows(x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = sum + x[j]
        }
        y[row] = sum
    }
}
`
	// A 128-element slice bound narrows to -128 for an i8 loop in the
	// CPU reference. The PTX ABI cannot represent that iteration domain.
	for _, program := range []string{
		strings.Replace(src, "0..x.len", "0i8..x.len", 1),
		strings.Replace(src, "0..y.len", "0i8..y.len", 1),
		strings.Replace(sample, "0..y.len", "0i8..y.len", 1),
	} {
		mod := compile(t, program)
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			if text, err := ptx.Emit(mod, "sm_75"); err == nil || !strings.Contains(err.Error(), "usize") || text != "" {
				t.Fatalf("opt=%t: missing induction type check: %v", opt, err)
			}
		}
	}
}

// The loop reads two complete words per lane when possible. The final
// word must be protected before either address crosses the row boundary.
func TestPackedFieldReduction(t *testing.T) {
	const src = `pkg packed
@fastmath
@export("decode")
func decode(w: []u32, x: []f32, out: []mut f32) {
 par for row in 0..out.len {
  var sum: f32 = 0.0f32
  for j in 0..x.len {
   let q=w[row*x.len+j]
   let a=((q & 15u32) as f32)-8.0f32
   let b=(((q >> 4u32) & 15u32) as f32)-8.0f32
   let c=(((q >> 16u32) & 15u32) as f32)-8.0f32
   let d=(((q >> 28u32) & 15u32) as f32)-8.0f32
   sum=sum+(a+b+c+d)*x[j]
  }
  out[row]=sum
 }
}
`
	mod := compile(t, src)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.EmitWithGroups(mod, "sm_75", 5)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range strings.Split(code, ".visible .entry ")[1:] {
			if strings.Contains(entry, "cvt.rn.f32.u32") || strings.Count(entry, "shr.u32 %u") != 3 || strings.Count(entry, "or.b32 %u") != 12 {
				t.Fatal("expected one upper half per iteration and four centered fields")
			}
			tail := entry
			for _, token := range []string{"setp.ge.u32 %p, %j, %cols", "@%p bra kd_reduce;", "kd_col:", "sub.u32 %left, %cols, %j;", "setp.le.u32 %p, %left, 32;", "@%p bra kd_tail;", "ld.global.u32", "add.rn.f32 %sum, %sum", "add.u32 %j, %j, 32;", "ld.global.u32", "add.rn.f32 %sum, %sum", "setp.le.u32 %p, %left, 64;", "@%p bra kd_reduce;", "add.u32 %j, %j, 32;", "bra kd_col;", "kd_tail:", "ld.global.u32", "add.rn.f32 %sum, %sum", "kd_reduce:"} {
				_, rest, ok := strings.Cut(tail, token)
				if !ok {
					t.Fatalf("missing or misplaced %s", token)
				}
				tail = rest
			}
		}
		assemble(t, "sm_75", code)
	}
	// At 65 columns lane zero must still visit j=64 after j=0 and
	// j=32. A group index in %left would make the loop exit early.
	padded := compile(t, strings.Replace(src, "w[row*x.len+j]", "w[row*((x.len+7)/8)+j/8]", 1))
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(padded, ir.OptOptions{})
		}
		code, err := ptx.EmitWithOptions(padded, "sm_75", ptx.Options{Groups: 2, IndexedRows: true})
		if err != nil {
			t.Fatal(err)
		}
		entries := strings.Split(code, ".visible .entry ")[1:]
		if len(entries) != 3 {
			t.Fatalf("expected direct, grouped and indexed kernels, got %d", len(entries))
		}
		for _, entry := range entries {
			_, body, ok := strings.Cut(entry, "@%p bra kd_tail;")
			pair, _, end := strings.Cut(body, "setp.le.u32 %p, %left, 64;")
			if !ok || !end || strings.Contains(pair, "%left") || strings.Count(pair, ", %j, 3;") != 2 {
				t.Fatal("padded pair must preserve the remaining column count")
			}
		}
		assemble(t, "sm_75", code)
	}
	// Non-centered fields retain the ordinary conversion and original loop.
	other := compile(t, strings.ReplaceAll(src, "-8.0f32", "-8.25f32"))
	code, err := ptx.Emit(other, "sm_75")
	if err != nil || strings.Contains(code, "kd_tail:") || strings.Count(code, "cvt.rn.f32.u32") != 4 {
		t.Fatalf("unexpected fallback: %v", err)
	}
}

// Ordered rows preserve cancellation and rounding even with optimization.
// The output is only read once the last column has been processed.
func TestOrderedRowResult(t *testing.T) {
	src := `pkg ordered

@export("axpy_rows")
func apply(weights: []f32, x: []f32, scale: f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            sum = sum + weights[i] * x[j]
        }
        out[row] = out[row] + scale * sum
    }
}

@export("ordered_dot")
func ordered_dot(m: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = sum + m[row * x.len + j] * x[j]
        }
        y[row] = sum
    }
}
`
	for _, opt := range []bool{false, true} {
		mod := compile(t, src)
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.EmitWithGroups(mod, "sm_75", 5)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(code, ".visible .entry ") != 4 || strings.Contains(code, "shfl.") || strings.Contains(code, "fma.") {
			t.Fatal("unexpected ordered PTX")
		}
		for _, entry := range strings.Split(code, ".visible .entry ")[1:] {
			name := strings.SplitN(entry, "(", 2)[0]
			parts := []string{".reqntid 128, 1, 1", "mul.wide.u32 %row64, %block, 128", "cvt.u64.u32 %wide, %thread", "setp.ge.u64 %p, %row64", "mov.u32 %j, 0;", "@%p bra kd_reduce;", "kd_col:", "mul.rn.f32", "add.rn.f32 %sum, %sum,", "add.u32 %j, %j, 1;", "setp.lt.u32 %p, %j, %cols;", "@%p bra kd_col;", "kd_reduce:"}
			if strings.HasPrefix(name, "axpy_rows") {
				parts = append(parts, "mov.b64 %base3, %dst;", "ld.global.f32", "[%base3];", "mul.rn.f32", ", %sum;", "add.rn.f32", "st.global.f32 [%base3]")
			} else {
				parts = append(parts, "st.global.f32 [%dst], %sum;")
			}
			tail := entry
			for _, part := range parts {
				_, rest, found := strings.Cut(tail, part)
				if !found {
					t.Fatalf("optimized=%t %s missing or misplaced %s", opt, name, part)
				}
				tail = rest
			}
			if name == "axpy_rows_grouped" {
				for _, want := range []string{"kd_jobs[200]", "%extra, 5;", "[%task+32]", "[%task+36]", "ld.param.f32 %f0, [%task+16]", "ld.param.u64 %base3, [%task+24]"} {
					if !strings.Contains(entry, want) {
						t.Fatalf("%s missing %s", name, want)
					}
				}
			}
		}
		assemble(t, "sm_75", code)
	}
}

func TestRowResultScope(t *testing.T) {
	for _, attr := range []string{"@fastmath", "", "@deterministic"} {
		src := strings.Replace(product, "@fastmath", attr, 1)
		src = strings.Replace(src, "m: []f32", "bias: f32, gain: f32, m: []f32", 1)
		src = strings.Replace(src, "sum = sum + a", "sum = sum + a * gain", 1)
		src = strings.Replace(src, "y[row] = sum", "y[row] = (sum + bias) * gain + y[row]", 1)
		code, err := ptx.EmitWithGroups(compile(t, src), "sm_80", 3)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(code, "kd_jobs[120]") || !strings.Contains(code, "ld.param.f32 %f1, [%task+4]") || strings.Contains(code, "shfl.sync") != (attr == "@fastmath") {
			t.Fatal("invalid scalar ABI or row order")
		}
		assemble(t, "sm_80", code)
		for _, bad := range []string{"x[row]", "m[row]", "y[row+1]"} {
			malformed := strings.Replace(src, "+ y[row]", "+ "+bad, 1)
			if code, err := ptx.EmitWithGroups(compile(t, malformed), "sm_75", 3); err == nil || code != "" {
				t.Fatalf("%s accepted result with %s", attr, bad)
			}
		}
	}
}

func TestRejectInvalidRowParameterIDs(t *testing.T) {
	for _, attr := range []string{"", "@fastmath"} {
		for _, id := range []int{-1, 0, 4, 6} {
			src := strings.Replace(product, "@fastmath", attr, 1)
			src = strings.Replace(src, "y: []mut f32)", "y: []mut f32, bias: f32)", 1)
			mod := compile(t, src)
			mod.Funcs[0].Params[3].ID = id
			for _, groups := range []int{0, 5} {
				if code, err := ptx.EmitWithGroups(mod, "sm_75", groups); err == nil || code != "" {
					t.Fatalf("attr=%q groups=%d accepted scalar parameter ID %d", attr, groups, id)
				}
			}
		}
	}
}

func TestBlockRowReductions(t *testing.T) {
	src := strings.Replace(product, "y[row] = sum", "y[row] = y[row] + sum", 1) + packed
	mod := compile(t, src)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		for _, groups := range []int{0, 5} {
			code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BlockRows: true, Groups: groups})
			if err != nil {
				t.Fatal(err)
			}
			ordinary, err := ptx.EmitWithGroups(mod, "sm_75", groups)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(ordinary, "_block(") {
				t.Fatal("unexpected default block variant")
			}
			expected := 2
			if groups != 0 {
				expected = 4
			}
			count := 0
			for _, entry := range strings.Split(code, ".visible .entry ")[1:] {
				name := strings.SplitN(entry, "(", 2)[0]
				if !strings.Contains(name, "_block") {
					if !strings.Contains(ordinary, strings.TrimSpace(entry)) {
						t.Fatalf("changed %s", name)
					}
					continue
				}
				count++
				parts := []string{".reqntid 256, 1, 1", "kd_sums[32]", "%ctaid.z", "%ctaid.y", "cvt.u64.u32 %row64, %block", "setp.ge.u64 %p, %row64", "setp.gt.u64 %p, %wide", "mov.u32 %j, %thread;", "@%p bra kd_reduce;", "kd_col:", "add.rn.f32 %sum, %sum,", "setp.le.u32 %p, %left, 256", "add.u32 %j, %j, 256", "kd_reduce:", "st.shared.f32", "bar.sync 0;", "ld.shared.f32", "bar.sync 0;", "setp.ne.u32 %p, %thread, 0;", "@%p bra kd_end;", "st.global.f32"}
				tail := entry
				for _, part := range parts {
					_, rest, ok := strings.Cut(tail, part)
					if !ok {
						t.Fatalf("%s missing or misplaced %s", name, part)
					}
					tail = rest
				}
				if strings.Count(entry, "shfl.sync.down") != 10 || strings.Count(entry, "st.global.f32") != 1 {
					t.Fatalf("%s has wrong sum tree or store count", name)
				}
				if strings.HasSuffix(name, "_grouped") && (!strings.Contains(entry, "%extra, 5;") || strings.Index(entry, "ld.param.") < strings.Index(entry, "%extra, 5;")) {
					t.Fatal("missing grouped bounds check")
				}
			}
			if count != expected {
				t.Fatalf("generated %d extra entries want %d", count, expected)
			}
			assemble(t, "sm_75", code)
		}
	}
}

func TestBlockRowNames(t *testing.T) {
	opt := ptx.Options{BlockRows: true, Rows: true, Groups: 2}
	strict := compile(t, strings.Replace(product, "@fastmath", "", 1))
	code, err := ptx.EmitWithOptions(strict, "sm_80", opt)
	if err != nil || strings.Contains(code, "_block") || strings.Contains(code, "shfl.sync") {
		t.Fatalf("reassociated a strict sum: %v", err)
	}
	for _, name := range []string{"dot_block", "dot_block_grouped"} {
		src := product + strings.Replace(packed, `@export("packed")`, `@export("`+name+`")`, 1)
		if code, err := ptx.EmitWithOptions(compile(t, src), "sm_80", opt); err == nil || !strings.Contains(err.Error(), "duplicate") || code != "" {
			t.Fatalf("collision with %s: %v", name, err)
		}
	}
}
