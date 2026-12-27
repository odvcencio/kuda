package ptx_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const elementwise = `pkg ops
@export("mix")
func mix(x: []f32, a: f32, y: []mut f32, b: f32) {
    par for i in 0..y.len {
        y[i] = x[i] * a + b
    }
}

@export("copy_values")
func copy_values(x: []f32, y: []mut f32) {
    par for i in 0..y.len {
        y[i] = x[i]
    }
}
`

func TestGroupedElementwise(t *testing.T) {
	mod := compile(t, elementwise)
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		for _, target := range []string{"sm_75", "sm_80", "sm_120"} {
			code, err := ptx.EmitWithGroups(mod, target, 32)
			if err != nil {
				t.Fatal(err)
			}
			entries := strings.Split(code, ".visible .entry ")[1:]
			if len(entries) != 4 {
				t.Fatalf("unexpected entries %d", len(entries))
			}
			for _, entry := range entries {
				name, _, _ := strings.Cut(entry, "(")
				limit := 1
				if strings.HasSuffix(name, "_grouped") {
					limit = 32
				}
				guard := strings.Index(entry, fmt.Sprintf("setp.ge.u32 %%p, %%job, %d;\n    @%%p bra kd_end;", limit))
				length := strings.Index(entry, "setp.ge.u64 %p, %index, %limit;\n    @%p bra kd_end;")
				if guard < 0 || guard > strings.Index(entry, "ld.param") || length < guard || length > strings.Index(entry, "ld.global") || length > strings.Index(entry, "st.global") {
					t.Fatalf("%s must guard descriptors and elements before access", name)
				}
				for _, part := range []string{"%ctaid.z", "%tid.y", "%tid.z", "mov.u32 %job, %ctaid.y", "mul.wide.u32 %index"} {
					if !strings.Contains(entry, part) {
						t.Fatalf("%s: missing %q", name, part)
					}
				}
			}
			for _, part := range []string{"mix_grouped(", "kd_jobs[1024]", "%job, 32, %jobs", "ld.param.u64 %base0, [%task+0]", "ld.param.f32 %f0, [%task+8]", "ld.param.u64 %base2, [%task+16]", "ld.param.f32 %f1, [%task+24]", "ld.param.u32 %n, [%task+28]"} {
				if !strings.Contains(entries[1], part) {
					t.Errorf("mix descriptor missing %q", part)
				}
			}
			for _, part := range []string{"copy_values_grouped(", "kd_jobs[768]", "%job, 24, %jobs", "ld.param.u32 %n, [%task+16]"} {
				if !strings.Contains(entries[3], part) {
					t.Errorf("copy descriptor missing %q", part)
				}
			}
			assemble(t, target, code)
		}
	}
}

func TestGroupedElementwiseLimits(t *testing.T) {
	// The base entry is legal even if its companion would collide with
	// another export. A grouped build must fail before loading any PTX.
	src := strings.Replace(elementwise, `@export("copy_values")`, `@export("mix_grouped")`, 1)
	mod := compile(t, src)
	if _, err := ptx.Emit(mod, "sm_75"); err != nil {
		t.Fatal(err)
	}
	if _, err := ptx.EmitWithGroups(mod, "sm_75", 1); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("collision: %v", err)
	}
	for _, n := range []int{14, 15} {
		var args []string
		for i := 0; i < n; i++ {
			args = append(args, fmt.Sprintf("x%d: []f32", i))
		}
		src := fmt.Sprintf("pkg ops\n@export(\"copy_one\")\nfunc copy_one(%s, y: []mut f32) {\n    par for i in 0..y.len { y[i] = x0[i] }\n}\n", strings.Join(args, ", "))
		code, err := ptx.EmitWithGroups(compile(t, src), "sm_75", 32)
		if n == 14 {
			if err != nil || !strings.Contains(code, "kd_jobs[4096]") {
				t.Fatalf("maximum batch: %v", err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "4096") || code != "" {
			t.Fatalf("oversize batch %d: %v", n, err)
		}
	}
}
