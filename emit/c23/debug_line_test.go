package c23

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func debugLineModule(t *testing.T, root string) *ir.Module {
	t.Helper()
	src := []byte(`pkg demo
func helper(n: i32) -> i32 {
    var i: i32 = 0
    while i < n {
        if i == 2 {
            return i
        } else {
            i = i + 1
        }
    }
    return 0
}
func main() -> i32 {
    return helper(1)
}
`)
	mod, diags, err := frontend.Compile(filepath.Join(root, "pkg", "math.kd"), src)
	if err != nil {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	return mod
}

func TestDebugLineDirectives(t *testing.T) {
	root := t.TempDir()
	mod := debugLineModule(t, root)
	for _, tc := range []struct {
		root, name string
		debug      bool
	}{
		{root, "pkg/math.kd", true},
		{root, "pkg/math.kd", false},
		{"", "math.kd", true},
		{filepath.Join(root, "other"), "math.kd", true},
	} {
		opts := DefaultOptions()
		opts.Debug, opts.SourceRoot = tc.debug, tc.root
		result, err := Emit(mod, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range []int{2, 3, 4, 5, 6, 8, 11, 13, 14} {
			want := fmt.Sprintf("#line %d %q\n", line, tc.name)
			if !strings.Contains(result.Source, want) {
				t.Errorf("missing %s", want)
			}
		}
		for _, line := range strings.Split(result.Source, "\n") {
			if strings.HasPrefix(line, "#line ") && strings.Contains(line, filepath.ToSlash(root)) {
				t.Errorf("absolute location: %s", line)
			}
		}
	}
}

func TestDebugLineDWARF(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skip(err)
	}
	for _, tool := range []string{"readelf", "nm", "addr2line"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	run := func(tool string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", tool, err, out)
		}
		return string(out)
	}
	root := t.TempDir()
	mod := debugLineModule(t, root)
	opts := DefaultOptions()
	opts.SourceRoot = root
	opts.EmitLineDirectives = false
	bin := filepath.Join(root, "debug")
	res, err := Build(t.Context(), mod, BuildOptions{Debug: true, OutputPath: bin, EmitOptions: &opts})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Debug || opts.EmitLineDirectives {
		t.Fatal("Build mutated emission options")
	}
	if res.Receipt == nil || res.Receipt.Target != "c23-ftlc-O0" {
		t.Fatalf("expected -O0 debug receipt, got %+v", res.Receipt)
	}
	sections := run("readelf", "-S", bin)
	if !strings.Contains(sections, ".debug_line") || !strings.Contains(sections, ".debug_info") {
		t.Fatal(sections)
	}
	decoded := run("readelf", "--debug-dump=decodedline", bin)
	locations := make(map[string]string)
	for _, row := range strings.Split(decoded, "\n") {
		fields := strings.Fields(row)
		if len(fields) >= 3 && fields[0] == "pkg/math.kd" {
			locations[strings.TrimPrefix(fields[2], "0x")] = fields[1]
		}
	}
	symbols := map[string]string{}
	for _, row := range strings.Split(run("nm", bin), "\n") {
		if fields := strings.Fields(row); len(fields) == 3 {
			symbols[fields[2]] = fields[0]
		}
	}
	for name, line := range map[string]int{"helper": 2, "main": 13} {
		symbol := res.FuncNames[name]
		addr := symbols[symbol]
		if addr == "" {
			t.Fatalf("missing %q for %s", symbol, name)
		}
		if locations[strings.TrimLeft(addr, "0")] != fmt.Sprint(line) {
			t.Errorf("missing decoded line %d for %s at %s:\n%s", line, symbol, addr, decoded)
		}
		got := strings.TrimSpace(run("addr2line", "-e", bin, "-f", addr))
		t.Logf("%s: %s", addr, got)
		if !strings.HasPrefix(got, symbol+"\n") || !strings.HasSuffix(got, fmt.Sprintf("pkg/math.kd:%d", line)) {
			t.Errorf("unexpected location for %s: %s\n%s", symbol, got, decoded)
		}
	}
	release := filepath.Join(root, "release")
	if _, err := Build(t.Context(), mod, BuildOptions{OutputPath: release}); err != nil {
		t.Fatal(err)
	}
	if sections := run("readelf", "-S", release); strings.Contains(sections, ".debug_line") || strings.Contains(sections, ".debug_info") {
		t.Fatal(sections)
	}
}
