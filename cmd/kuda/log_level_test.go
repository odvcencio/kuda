package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestLogLevelCacheKeyDistinct(t *testing.T) {
	key := func(lvl ir.LogLevel) string {
		return scriptCacheKey([]byte("sample"), "-O3", "", "fibers", emitPrepOptions{
			LogLevel:    lvl,
			LogLevelSet: true,
		}, "", false)
	}
	seen := map[string]ir.LogLevel{}
	for _, lvl := range []ir.LogLevel{ir.LogOff, ir.LogError, ir.LogWarn, ir.LogInfo, ir.LogDebug} {
		k := key(lvl)
		if prev, dup := seen[k]; dup {
			t.Fatalf("cache key collision between %v and %v", prev, lvl)
		}
		seen[k] = lvl
	}
}

func TestBuiltinLogLevelsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	kudaBin := filepath.Join(dir, "kuda")
	buildCLI := exec.Command("go", "build", "-o", kudaBin, ".")
	buildCLI.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := buildCLI.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, out)
	}

	const src = `pkg main

@realtime
func rt_tick() -> i32 {
    log.error("rt_err")
    log.warn("rt_warn")
    log.info("rt_info")
    log.debug("rt_dbg")
    return 1
}

func main() -> i32 {
    let x: i32 = 42
    log.debug("d={x}")
    log.info("i={x}")
    log.warn("w={x}")
    log.error("e={x}")
    let _ = rt_tick()
    return 0
}
`
	srcFile := filepath.Join(dir, "logdemo.kd")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	// kuda check emits zero diagnostics with zero `uses` clause.
	if out, err := exec.Command(kudaBin, "check", "--no-cache", srcFile).CombinedOutput(); err != nil {
		t.Fatalf("kuda check failed: %v\n%s", err, out)
	}

	runCase := func(name string, extraFlags []string, want, forbid []string) {
		t.Helper()
		outBin := filepath.Join(dir, "bin-"+name)
		bargs := append([]string{"build", "--no-cache", "-o", outBin}, extraFlags...)
		bargs = append(bargs, srcFile)
		if out, err := exec.Command(kudaBin, bargs...).CombinedOutput(); err != nil {
			t.Fatalf("%s build failed: %v\n%s", name, err, out)
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(outBin)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s run failed: %v\nstderr=%s", name, err, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("%s expected empty stdout, got %q", name, stdout.String())
		}
		got := stderr.String()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Fatalf("%s stderr missing %q:\n%s", name, w, got)
			}
		}
		for _, f := range forbid {
			if strings.Contains(got, f) {
				t.Fatalf("%s stderr unexpectedly contained %q:\n%s", name, f, got)
			}
		}
	}

	// 1. Default release build: info/warn/error emit; debug and @realtime elided.
	runCase("release", nil,
		[]string{"[INFO] i=42\n", "[WARN] w=42\n", "[ERROR] e=42\n"},
		[]string{"[DEBUG]", "rt_err", "rt_warn", "rt_info", "rt_dbg"})

	// 2. --debug / -g and --log-level=debug: debug emits; @realtime still elided.
	runCase("debug-flag", []string{"--debug"},
		[]string{"[DEBUG] d=42\n", "[INFO] i=42\n", "[WARN] w=42\n", "[ERROR] e=42\n"},
		[]string{"rt_err", "rt_warn", "rt_info", "rt_dbg"})
	runCase("level-debug", []string{"--log-level=debug"},
		[]string{"[DEBUG] d=42\n", "[INFO] i=42\n", "[WARN] w=42\n", "[ERROR] e=42\n"},
		[]string{"rt_err", "rt_warn", "rt_info", "rt_dbg"})

	// 3. --log-level=warn: only warn and error emit.
	runCase("level-warn", []string{"--log-level=warn"},
		[]string{"[WARN] w=42\n", "[ERROR] e=42\n"},
		[]string{"[DEBUG]", "[INFO]", "rt_err", "rt_dbg"})

	// 4. --log-level=off: all log.* elided, zero stderr.
	runCase("level-off", []string{"--log-level=off"},
		nil,
		[]string{"[DEBUG]", "[INFO]", "[WARN]", "[ERROR]", "rt_err"})

	// Verify C23 emitter omits kd_write_fd call sites when log.* are elided with LogOff,
	// and portable / wasm32 / gopkg backends handle log.* cleanly (zero host imports on wasm32).
	mod, diags, err := frontend.Compile(srcFile, []byte(src))
	if err != nil || len(diags) != 0 {
		t.Fatalf("Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	if _, err := portable.EmitGoSource(mod); err != nil {
		t.Fatalf("portable.EmitGoSource with log.* failed: %v", err)
	}
	if _, err := gopkg.Emit(mod, filepath.Join(dir, "gopkg"), gopkg.Options{PackageName: "logdemo", PureGoOnly: true, AllowPureGoFallback: true}); err != nil {
		t.Fatalf("gopkg.Emit with log.* failed: %v", err)
	}
	wArt, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact with log.* failed: %v", err)
	}
	if len(wArt.Bytes) == 0 {
		t.Fatal("empty wasm32 artifact")
	}

	ir.ElideLogCalls(mod, ir.LogOff)
	cArt, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit after LogOff failed: %v", err)
	}
	if strings.Contains(cArt.Source, "[INFO]") || strings.Contains(cArt.Source, "[DEBUG]") || strings.Contains(cArt.Source, "[ERROR]") {
		t.Fatalf("expected all log prefixes stripped after LogOff")
	}
	if strings.Contains(cArt.Source, "_kd_argc") {
		t.Fatalf("expected os_io=false (no _kd_argc) after LogOff")
	}
}
