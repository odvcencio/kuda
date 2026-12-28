package frontend_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

func TestEmbedBytesAndStrCompileTimeZeroFS(t *testing.T) {
	dir := t.TempDir()
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>`
	msg := "hello\nembedded\x21"
	if err := os.WriteFile(filepath.Join(dir, "mark.svg"), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "msg.txt"), []byte(msg), 0o600); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`pkg embeddemo
func main() -> i32 {
    let icon: []u8 = @embed_bytes("mark.svg")
    let note: str = @embed_str("msg.txt")
    if icon.len != %d { return 1 }
    if icon[0] != 60 || icon[icon.len - 1] != 62 { return 2 }
    let nb = str.as_bytes(note)
    if nb.len != %d { return 3 }
    if nb[0] != 104 || nb[5] != 10 || nb[14] != 33 { return 4 }
    return 0
}
`, len(svg), len(msg))
	entry := filepath.Join(dir, "main.kd")
	if err := os.WriteFile(entry, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	// Format round-trip preserves @embed_bytes / @embed_str.
	formatted, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if !strings.Contains(string(formatted), `@embed_bytes("mark.svg")`) || !strings.Contains(string(formatted), `@embed_str("msg.txt")`) {
		t.Fatalf("format dropped embed intrinsics:\n%s", formatted)
	}

	// Compile & verify zero runtime /fs capability.
	mod, diags, err := frontend.Compile(entry, []byte(src))
	if err != nil {
		t.Fatalf("Compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	for _, fn := range mod.Funcs {
		for _, u := range fn.Uses {
			if strings.HasPrefix(u.Path, "/fs") {
				t.Fatalf("func %s unexpectedly requires %s", fn.Name, u.Path)
			}
		}
	}

	// Incremental checker agrees on types and zero errors.
	_, cres, err := check.CheckPath(entry)
	if err != nil {
		t.Fatalf("check.CheckPath: %v", err)
	}
	if len(cres.Diagnostics) != 0 {
		t.Fatalf("check errors: %+v", cres.Diagnostics)
	}

	// WASM32 emits cleanly with zero host imports.
	wout, err := wasm32.Emit(mod)
	if err != nil {
		t.Fatalf("wasm32.Emit: %v", err)
	}
	if len(wout) == 0 {
		t.Fatal("empty wasm output")
	}

	// C23 executes cleanly with zero heap allocation.
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	run, err := c23.Run(t.Context(), mod, c23.BuildOptions{
		NoCache:    true,
		OutputPath: filepath.Join(dir, "embeddemo"),
	})
	if err != nil {
		t.Fatalf("c23.Run: %v", err)
	}
	if run.ExitCode != 0 || !run.Build.AllZeroAlloc {
		t.Fatalf("exit=%d zero_alloc=%v", run.ExitCode, run.Build.AllZeroAlloc)
	}
}

func TestEmbedSafetyRejectsTraversalAndMissing(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "bad.kd")
	cases := []struct {
		name string
		src  string
	}{
		{"bytes_traversal", `pkg p
func f() -> []u8 { return @embed_bytes("../secret.txt") }
`},
		{"str_traversal", `pkg p
func f() -> str { return @embed_str("../secret.txt") }
`},
		{"bytes_abs", `pkg p
func f() -> []u8 { return @embed_bytes("/etc/passwd") }
`},
		{"str_abs", `pkg p
func f() -> str { return @embed_str("/etc/passwd") }
`},
		{"bytes_missing", `pkg p
func f() -> []u8 { return @embed_bytes("missing.bin") }
`},
		{"str_missing", `pkg p
func f() -> str { return @embed_str("missing.txt") }
`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(entry, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, diags, err := frontend.Compile(entry, []byte(tc.src)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			} else {
				rendered := frontend.RenderDiagnostics([]byte(tc.src), diags)
				if !strings.Contains(rendered, "KD5003") {
					t.Fatalf("expected KD5003 in frontend diag, got:\n%s", rendered)
				}
			}
			_, cres, err := check.CheckPath(entry)
			if err != nil {
				t.Fatalf("check.CheckPath: %v", err)
			}
			found := false
			for _, d := range cres.Diagnostics {
				if d.Diag.Code == "KD5003" {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected KD5003 in check diags, got: %+v", cres.Diagnostics)
			}
		})
	}
}
