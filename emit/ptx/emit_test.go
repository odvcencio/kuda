package ptx_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

const sample = `pkg pointwise
@repr(c)
struct Pair { last: f32, now: f32, }

@target(ptx)
@export("advance")
func step(x: []f32, state: []mut Pair, y: []mut f32, scale: f32) {
    par for i in 0..y.len {
        let z = state[i].last * scale + x[i]
        var result: f32 = 0.0f32
        if z > 0.0f32 {
            result = math.sqrt(z) / 2.0f32
        } else {
            result = -z
        }
        y[i] = result
        state[i].last = state[i].now
        state[i].now = x[i]
    }
}

@export("offset_values")
func shift(x: []mut f32) {
    par for i in 0..x.len {
        if x[i] != 0.0f32 {
            x[i] = x[i] - 1.0f32
        }
    }
}

@export("fill_values")
func fill(x: []mut f32, y: []mut f32, z: []mut f32) {
    par for i in 0..x.len {
        x[i] = 1
        y[i] = -0.0f32
        z[i] = 0
    }
}

@target(gopkg)
@export("host_only")
func host() -> i32 { return 1 }
`

func compile(t *testing.T, src string) *ir.Module {
	t.Helper()
	mod, diags, err := frontend.CompileForTarget("pointwise.kd", []byte(src), ir.TargetPTX)
	if err != nil {
		t.Fatalf("compile: %v %v", err, diags)
	}
	return mod
}

func TestParallelKernels(t *testing.T) {
	mod := compile(t, sample)
	for _, target := range []string{"sm_75", "sm_80", "sm_120"} {
		t.Run(target, func(t *testing.T) {
			text, err := ptx.Emit(mod, target)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := ptx.Emit(mod, target); err != nil || again != text {
				t.Fatalf("non-deterministic emission: %v", err)
			}
			for _, part := range []string{".target " + target + "\n", ".entry advance(", ".entry offset_values(", ".entry fill_values(", "0f80000000", "0f00000000", "0f3F800000", ".param .f32 kd_arg3,\n    .param .u32 kd_n", "mul.wide.u32 %index", "setp.ge.u64 %p, %index, %limit", "mad.wide.u32 %base1, %i, 8, %base1", "[%base1+4]", "setp.neu.f32", "sqrt.rn.f32", "div.rn.f32", "mul.rn.f32", "add.rn.f32", "sub.rn.f32", "neg.f32", "st.global.f32"} {
				if !strings.Contains(text, part) {
					t.Errorf("missing %q", part)
				}
			}
			if strings.Contains(text, "host_only") || strings.Count(text, ".visible .entry ") != 3 {
				t.Fatal("wrong entry set")
			}
			for _, entry := range strings.Split(text, ".visible .entry ")[1:] {
				guard := strings.Index(entry, "setp.ge.u64 %p, %index, %limit;\n    @%p bra kd_end;")
				if guard < 0 {
					t.Fatal("missing length guard")
				}
				for _, op := range []string{"ld.global", "st.global"} {
					if first := strings.Index(entry, op); first >= 0 && first < guard {
						t.Fatalf("%s before length guard", op)
					}
				}
			}
			assemble(t, target, text)
		})
	}
}

func TestRejectUnsupportedKernels(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"serial", "par for", "for", "par for"},
		{"range", "0..y.len", "1..y.len", "0..slice.len"},
		{"gather", "+ x[i]", "+ x[0]", "loop index"},
		{"record", "@repr(c)", "", "@repr(c)"},
		{"outside", "par for i in 0..y.len", "let a = 1.0f32\n    par for i in 0..y.len", "one par for"},
		{"attr", `@export("advance")`, "@fastmath\n@export(\"advance\")", "attribute"},
		{"scalar", "scale: f32", "scale: f64", "expected f32"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(sample, tc.from, tc.to, 1)
			if tc.name == "scalar" {
				src = strings.Replace(src, "last * scale", "last * 2.0f32", 1)
			}
			if text, err := ptx.Emit(compile(t, src), "sm_80"); err == nil || !strings.Contains(err.Error(), tc.want) || text != "" {
				t.Fatalf("got %q, %v, want %q", text, err, tc.want)
			}
		})
	}
}

func TestRejectInvalidModule(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ir.Module)
	}{
		{"entry", func(m *ir.Module) { m.Funcs[0].ExportName = "unsafe()\n.visible" }},
		{"duplicate", func(m *ir.Module) { m.Funcs[1].ExportName = m.Funcs[0].ExportName }},
		{"empty", func(m *ir.Module) { m.Funcs = nil }},
		{"facts", func(m *ir.Module) { m.Funcs[0].AssertFacts = []ir.AssertFact{{Field: "allocates"}} }},
		{"readonly", func(m *ir.Module) { m.Funcs[0].Params[1].Type.Mutable = false }},
		{"layout", func(m *ir.Module) { m.Structs[0].Fields[0].Offset = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := compile(t, sample)
			tc.change(m)
			if text, err := ptx.Emit(m, "sm_80"); err == nil || text != "" {
				t.Fatalf("invalid module produced %q, %v", text, err)
			}
		})
	}
}

func TestRejectMalformedKernelHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ir.Module) *ir.Module
	}{
		{"nil module", func(*ir.Module) *ir.Module { return nil }},
		{"nil function", func(m *ir.Module) *ir.Module { m.Funcs = append(m.Funcs, nil); return m }},
		{"nil struct", func(m *ir.Module) *ir.Module { m.Structs[0] = nil; return m }},
		{"nil return", func(m *ir.Module) *ir.Module { m.Funcs[0].Body = append(m.Funcs[0].Body, (*ir.Return)(nil)); return m }},
		{"nil loop", func(m *ir.Module) *ir.Module { m.Funcs[0].Body[0] = (*ir.ForRange)(nil); return m }},
		{"nil start", func(m *ir.Module) *ir.Module { m.Funcs[0].Body[0].(*ir.ForRange).Start = (*ir.ConstInt)(nil); return m }},
		{"nil length", func(m *ir.Module) *ir.Module { m.Funcs[0].Body[0].(*ir.ForRange).End = (*ir.SliceLen)(nil); return m }},
		{"nil bound", func(m *ir.Module) *ir.Module {
			m.Funcs[0].Body[0].(*ir.ForRange).End.(*ir.SliceLen).Slice = (*ir.LocalGet)(nil)
			return m
		}},
		{"wrong bound type", func(m *ir.Module) *ir.Module {
			m.Funcs[0].Body[0].(*ir.ForRange).End.(*ir.SliceLen).Slice.(*ir.LocalGet).Ty = ir.TyU32
			return m
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code, err := ptx.EmitWithGroups(tc.change(compile(t, sample)), "sm_75", 3); err == nil || code != "" {
				t.Fatal("accepted invalid input or emitted partial PTX")
			}
		})
	}
}

func assemble(t *testing.T, target, text string) {
	t.Helper()
	if assembler, err := exec.LookPath("ptxas"); err == nil {
		dir := t.TempDir()
		path := filepath.Join(dir, "kernels.ptx")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), assembler, "-arch="+target, "-o", filepath.Join(dir, "kernels.cubin"), path)
		if out, err := cmd.CombinedOutput(); err != nil {
			if strings.Contains(string(out), "not defined for option 'gpu-name'") {
				t.Skipf("assembler lacks %s", target)
			}
			t.Fatalf("ptxas: %v\n%s", err, out)
		}
	}
}
