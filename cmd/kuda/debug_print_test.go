package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestDebugPrintElision(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	cache := t.TempDir()
	t.Setenv("KUDA_SCRIPT_CACHE", cache)

	// 1. No capability: elided in release build, printed with --debug / -g.
	noCap := filepath.Join(dir, "nocap.kd")
	noCapSrc := `pkg nocap
func main() -> i32 {
    println("DBG_STDOUT")
    eprintln("DBG_STDERR")
    return 0
}
`
	if err := os.WriteFile(noCap, []byte(noCapSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	relBin := filepath.Join(dir, "nocap-rel")
	if err := cmdBuild([]string{"--target=c23", "-o", relBin, noCap}); err != nil {
		t.Fatalf("release build failed: %v", err)
	}
	var outBuf, errBuf bytes.Buffer
	cmd := exec.Command(relBin)
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("release run failed: %v", err)
	}
	if outBuf.Len() != 0 || errBuf.Len() != 0 {
		t.Fatalf("expected silent release binary, got stdout=%q stderr=%q", outBuf.String(), errBuf.String())
	}
	// Verify debug strings and print calls are completely stripped from the binary.
	relBytes, rerr := os.ReadFile(relBin)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if bytes.Contains(relBytes, []byte("DBG_STDOUT")) || bytes.Contains(relBytes, []byte("DBG_STDERR")) {
		t.Fatalf("expected debug print strings to be elided from release binary")
	}

	dbgBin := filepath.Join(dir, "nocap-dbg")
	if err := cmdBuild([]string{"--target=c23", "--debug", "-o", dbgBin, noCap}); err != nil {
		t.Fatalf("debug build failed: %v", err)
	}
	outBuf.Reset()
	errBuf.Reset()
	cmd = exec.Command(dbgBin)
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("debug run failed: %v", err)
	}
	if !strings.Contains(outBuf.String(), "DBG_STDOUT") || !strings.Contains(errBuf.String(), "DBG_STDERR") {
		t.Fatalf("expected debug output, got stdout=%q stderr=%q", outBuf.String(), errBuf.String())
	}

	// 2. Explicit capabilities: preserved even in release build.
	withCap := filepath.Join(dir, "withcap.kd")
	withCapSrc := `pkg withcap
func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    println("CAP_STDOUT")
    eprintln("CAP_STDERR")
    return 0
}
`
	if err := os.WriteFile(withCap, []byte(withCapSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	capBin := filepath.Join(dir, "withcap-rel")
	if err := cmdBuild([]string{"--target=c23", "-o", capBin, withCap}); err != nil {
		t.Fatalf("cap release build failed: %v", err)
	}
	outBuf.Reset()
	errBuf.Reset()
	cmd = exec.Command(capBin)
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("cap release run failed: %v", err)
	}
	if !strings.Contains(outBuf.String(), "CAP_STDOUT") || !strings.Contains(errBuf.String(), "CAP_STDERR") {
		t.Fatalf("expected capability prints in release, got stdout=%q stderr=%q", outBuf.String(), errBuf.String())
	}

	// 3. @realtime: elided even under --debug.
	rtFile := filepath.Join(dir, "rt.kd")
	rtSrc := `pkg rt
@realtime
func tick() {
    println("RT_HIDDEN")
    eprintln("RT_ERR_HIDDEN")
}
func main() -> i32 {
    tick()
    return 0
}
`
	if err := os.WriteFile(rtFile, []byte(rtSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	rtBin := filepath.Join(dir, "rt-dbg")
	if err := cmdBuild([]string{"--target=c23", "-g", "-o", rtBin, rtFile}); err != nil {
		t.Fatalf("@realtime debug build failed: %v", err)
	}
	outBuf.Reset()
	errBuf.Reset()
	cmd = exec.Command(rtBin)
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("@realtime debug run failed: %v", err)
	}
	if outBuf.Len() != 0 || errBuf.Len() != 0 {
		t.Fatalf("expected silent @realtime binary even with -g, got stdout=%q stderr=%q", outBuf.String(), errBuf.String())
	}
}
