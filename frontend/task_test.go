package frontend

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

const taskInput = "pkg app\n@wire\nstruct Input { id: u32, data: [4]u8 }\n"

func TestTaskLowering(t *testing.T) {
	const z = `@task
@budget(threads = 2, timeout = 500, arena = 1KiB)
func Zulu(x: Input) -> u32 uses /fs:ro, /clock:ro { return x.id; }
`
	const a = `@task
func Alpha(x: Input) uses /fs:ro {}
@step("load-input")
func Load() {}
@step(hz = 60, rollback = 8)
func Tick() {}
`
	compile := func(path, src string) *ir.Module {
		t.Helper()
		m, d, err := Compile(path, []byte(taskInput+src))
		if err != nil {
			t.Fatalf("%v %v", err, d)
		}
		return m
	}
	target, d, err := CompileForTarget("target.kd", []byte(taskInput+z+a), ir.TargetC23, "Zulu")
	if err != nil || len(target.Tasks) != 1 || target.Tasks[0].Name != "Zulu" {
		t.Fatalf("target task table: %v %v", err, d)
	}
	m := compile("first.kd", z+a)
	if len(m.Tasks) != 2 || !slices.Equal(m.UsesDict, []string{"/clock:ro", "/fs:ro"}) {
		t.Fatalf("tasks %v classes %v", m.Tasks, m.UsesDict)
	}
	first, last := m.Tasks[0], m.Tasks[1]
	if first.Name != "Alpha" || first.FnTableID != 1 || first.UsesMask != 2 || first.Budget.MaxThreads != 1 || first.Budget.TimeoutMillis == 0 || last.FnTableID != 2 || last.UsesMask != 3 || last != m.Funcs[0].Task {
		t.Fatalf("%+v %+v", first, last)
	}
	if last.EnvSize != 8 || last.EnvFields[1].Offset != 4 || last.RetSize != 4 || last.Budget != (ir.TaskBudget{ArenaBytes: 1024, MaxThreads: 2, TimeoutMillis: 500}) {
		t.Fatalf("%+v", last)
	}
	if m.Funcs[2].StepKey != "load-input" || m.Funcs[3].StepKey != "" || !slices.Contains(m.Funcs[3].Attrs, "step(hz=60,rollback=8)") {
		t.Fatal("step metadata lost")
	}
	if m.CodeDigest == "" || m.CodeDigest != compile("other.kd", a+z).CodeDigest || m.CodeDigest == compile("first.kd", strings.Replace(z+a, "500", "501", 1)).CodeDigest {
		t.Fatal("incorrect task digest")
	}
}

func TestTaskDiagnostics(t *testing.T) {
	const run = "@task\nfunc Run(x: Input) {}\n"
	var caps []string
	for i := range 65 {
		caps = append(caps, fmt.Sprintf("/c%d:ro", i))
	}
	for _, tc := range []struct{ code, src string }{
		{"KD8102", "pkg app\ntype BytesView = []u8\ntype Hidden = BytesView\nenum Value { Data(Hidden) }\n@wire\nstruct Input { items: [2]Value }\n" + run},
		{"KD8103", "pkg app\nlinear struct Token { id: u32 }\n@wire\nstruct Input { token: Token }\n" + run},
		{"KD8107", "pkg app\nconst Limit: i64 = -1;\n@wire\nstruct Input { id: u32 }\n@budget(threads = Limit)\n" + run},
		{"KD8102", strings.Replace(taskInput, "[4]u8", "str", 1) + run},
		{"KD8102", taskInput + "@task\nfunc Run(x: Input) -> []u8 { return x.data; }"},
		{"KD8103", strings.Replace(taskInput, "[4]u8", "Fid", 1) + run},
		{"KD8104", taskInput + "func read() uses /fs:ro {}\n@task\nfunc run(x: Input) { read(); }"},
		{"KD8105", taskInput + "@task\nfunc Run() {}"},
		{"KD8105", taskInput + "@task\nfunc Run<T>(x: T) {}"},
		{"KD8106", strings.Replace(taskInput, "[4]u8", "[65381]u8", 1) + run},
		{"KD8107", taskInput + "@budget(threads = 0)\n" + run},
		{"KD8107", taskInput + "@budget(timeout = 0)\n" + run},
		{"KD8107", taskInput + "@budget(alloc = 18446744073709551616)\n" + run},
		{"KD8108", taskInput + "@task\nfunc Run(x: Input) uses " + strings.Join(caps, ", ") + " {}"},
		{"KD2004", taskInput + "@step(\"\")\nfunc Load() {}"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			_, ds, _ := Compile("invalid.kd", []byte(tc.src))
			for _, d := range ds {
				if d.Code == tc.code {
					return
				}
			}
			t.Fatalf("missing %s in %v", tc.code, ds)
		})
	}
}
