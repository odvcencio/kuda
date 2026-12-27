package kudac

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/bootstrap/ddc"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

// This path must work even on a machine without a C compiler or a copy
// of the generated grammar file. Exercise the bytes used by the release.
func TestDirectCompiler(t *testing.T) {
	host, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	grammarBytes, err := ddc.EncodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	src, err := DriverSource(nil, grammarBytes)
	if err != nil {
		t.Fatal(err)
	}
	rebuild, err := DriverSource(os.DirFS("."), grammarBytes)
	if err != nil || !bytes.Equal(rebuild, src) {
		t.Fatalf("distributed sources disagree with embedded compiler: %v", err)
	}
	if _, err = DriverSource(os.DirFS(t.TempDir()), grammarBytes); err == nil {
		t.Fatal("missing sources accepted")
	}
	t.Setenv("PATH", t.TempDir())
	mod, ds, err := frontend.CompileForTarget("driver.kd", src, ir.TargetNative)
	if err != nil || len(ds) > 0 {
		t.Fatalf("compiler frontend: %v (%v)", err, ds)
	}
	ir.OptimizeModule(mod)
	bin, err := native.Emit(mod, host)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "kudac"+host.ExeSuffix())
	if err = os.WriteFile(path, bin.Image, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(code int, match string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = dir
		got, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || !strings.Contains(string(got), match) {
			t.Fatalf("kudac %v: got %s (%v), want status %d containing %q", args, got, err, code, match)
		}
	}
	write("answer.kd", "pkg answer\nfunc main() -> i32 { return 6 * 7 }\n")
	write("bad.kd", "pkg bad\nfunc main( {\n")
	// The built-in grammar has precedence over arbitrary working directory
	// files. An explicit override is validated and cannot silently fall back.
	write("kuda.gtsv3raw", "not a grammar")
	run(0, "pure-Kuda", "version")
	run(0, `"ok":true`, "check", "--json", "answer.kd")
	run(0, `"ok":true`, "lint", "--json", "answer.kd")
	run(0, `"ok":true`, "verify", "--json", "answer.kd")
	run(0, "func main", "fmt", "answer.kd")
	run(1, "KD1001", "check", "--json", "bad.kd")
	run(2, "invalid grammar", "check", "answer.kd", "kuda.gtsv3raw")
	run(2, "missing input", "check", "missing.kd")
	run(0, "", "build", "answer.kd", "answer.c")
	got, err := os.ReadFile(filepath.Join(dir, "answer.c"))
	if err != nil || !bytes.Contains(got, []byte("42")) {
		t.Fatalf("answer: %q (%v)", got, err)
	}
	run(1, "", "build", "bad.kd", "answer.c")
	saved, err := os.ReadFile(filepath.Join(dir, "answer.c"))
	if err != nil || !bytes.Equal(saved, got) {
		t.Fatal("failed build changed a previous output")
	}
}
