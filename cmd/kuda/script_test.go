package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScriptShebangArgsStdinAndCache(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "script-cache")
	binDir := filepath.Dir(bin)
	env := append(os.Environ(),
		"KUDA_SCRIPT_CACHE="+cacheDir,
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)

	// Executable shebang script omitting `pkg main`, reading argv + streaming stdin.
	scriptPath := filepath.Join(tmp, "hello.kd")
	scriptSrc := `#!/usr/bin/env -S kuda run

func main() -> i32 uses /io/stdout:wo {
    let arg: str = if os.argc() > 1 { os.argv(1) } else { "none" };
    arena scratch(4KiB) {
        let data: []u8 = io.read_stdin(scratch);
        let text: str = str.from_bytes(data);
        println("arg={} stdin={} len={}", arg, text, data.len);
    }
    return 0;
}
`
	if err := os.WriteFile(scriptPath, []byte(scriptSrc), 0o755); err != nil {
		t.Fatal(err)
	}

	// Cold run via OS shebang dispatch.
	t0 := time.Now()
	cmd1 := exec.Command(scriptPath, "delta")
	cmd1.Dir = repoRoot
	cmd1.Env = env
	cmd1.Stdin = strings.NewReader("stream-payload")
	var out1, err1 bytes.Buffer
	cmd1.Stdout = &out1
	cmd1.Stderr = &err1
	if err := cmd1.Run(); err != nil {
		t.Fatalf("cold shebang exec failed: %v\nstdout=%s\nstderr=%s", err, out1.String(), err1.String())
	}
	coldDur := time.Since(t0)
	want := "arg=delta stdin=stream-payload len=14\n"
	if out1.String() != want {
		t.Fatalf("cold stdout=%q, want %q (stderr=%s)", out1.String(), want, err1.String())
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 cached script ELF, got %d (%v)", len(entries), entries)
	}
	st1, err := entries[0].Info()
	if err != nil {
		t.Fatal(err)
	}
	if perm := st1.Mode().Perm(); perm != 0o700 {
		t.Fatalf("expected cached script ELF mode 0700, got %o", perm)
	}

	// Warm cached re-run (must reuse exact cached binary without recompiling).
	t1 := time.Now()
	cmd2 := exec.Command(scriptPath, "alpha")
	cmd2.Dir = repoRoot
	cmd2.Env = env
	cmd2.Stdin = strings.NewReader("hi")
	var out2, err2 bytes.Buffer
	cmd2.Stdout = &out2
	cmd2.Stderr = &err2
	if err := cmd2.Run(); err != nil {
		t.Fatalf("warm shebang exec failed: %v\nstdout=%s\nstderr=%s", err, out2.String(), err2.String())
	}
	warmDur := time.Since(t1)
	if out2.String() != "arg=alpha stdin=hi len=2\n" {
		t.Fatalf("warm stdout=%q, unexpected", out2.String())
	}
	entries2, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries2) != 1 || entries2[0].Name() != entries[0].Name() {
		t.Fatalf("expected cache reuse with same entry, got %v vs %v", entries2, entries)
	}
	st2, err := entries2[0].Info()
	if err != nil {
		t.Fatal(err)
	}
	if !st2.ModTime().Equal(st1.ModTime()) {
		t.Fatalf("cached script binary was unexpectedly rewritten (%v -> %v)", st1.ModTime(), st2.ModTime())
	}
	t.Logf("SCRIPT_CACHE cold=%v warm=%v entry=%s size=%d B", coldDur, warmDur, entries[0].Name()[:12], st1.Size())

	// `kuda run -` reading implicit-pkg script from stdin.
	cmdStdin := exec.Command(bin, "run", "--no-cache", "-")
	cmdStdin.Dir = repoRoot
	cmdStdin.Env = env
	cmdStdin.Stdin = strings.NewReader("func main() -> i32 uses /io/stdout:wo { println(\"FROM_STDIN\"); return 0; }\n")
	var outS, errS bytes.Buffer
	cmdStdin.Stdout = &outS
	cmdStdin.Stderr = &errS
	if err := cmdStdin.Run(); err != nil {
		t.Fatalf("kuda run - failed: %v\nstderr=%s", err, errS.String())
	}
	if outS.String() != "FROM_STDIN\n" {
		t.Fatalf("kuda run - stdout=%q, want FROM_STDIN\\n", outS.String())
	}

	// A grouped import of only x.* modules must enter the package resolver.
	embedded := exec.Command(bin, "run", "--no-cache", "-")
	embedded.Dir = repoRoot
	embedded.Env = env
	embedded.Stdin = strings.NewReader(`import (
    x.web
)
func main() -> i32 {
    if web.HttpStatusOk(200) { return 0 }
    return 1
}
`)
	if out, err := embedded.CombinedOutput(); err != nil {
		t.Fatalf("run script importing x.web: %v\n%s", err, out)
	}
}

func TestEvalOneLinerAndCapFailClosed(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(t.TempDir(), "eval-cache")
	env := append(os.Environ(), "KUDA_SCRIPT_CACHE="+cacheDir)

	runEnv := func(args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = repoRoot
		cmd.Env = env
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatalf("exec %v: %v", args, err)
			}
		}
		return out.String(), errBuf.String(), code
	}

	// Bare expression auto-prints 42.
	out, errOut, code := runEnv("eval", "2 + 2 * 20")
	if code != 0 || strings.TrimSpace(out) != "42" {
		t.Fatalf("kuda eval '2 + 2 * 20' failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// `-e` alias works identically.
	out, errOut, code = runEnv("-e", "6 * 7")
	if code != 0 || strings.TrimSpace(out) != "42" {
		t.Fatalf("kuda -e '6 * 7' failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Zero ambient FS authority: fs.read_file without --uses /fs:ro MUST fail closed.
	out, errOut, code = runEnv("eval", `arena a(4KiB) { let _x = fs.read_file(a, "/etc/hostname"); }`)
	if code == 0 || (!strings.Contains(errOut, "KD4201") && !strings.Contains(errOut, "/fs")) {
		t.Fatalf("expected fail-closed capability error for fs.read_file without --uses /fs:ro, got code=%d out=%q err=%q", code, out, errOut)
	}

	// Explicitly granted --uses /fs:ro succeeds.
	out, errOut, code = runEnv("eval", "--uses", "/fs:ro,/io/stdout:wo", `if fs.exists("/etc/hosts") { println("HOSTS_OK"); }`)
	if code != 0 || strings.TrimSpace(out) != "HOSTS_OK" {
		t.Fatalf("expected eval with --uses /fs:ro to succeed, got code=%d out=%q err=%q", code, out, errOut)
	}

	// Strictly reject --uses code injection, path traversal, invalid modes, and empty entries (exit 2).
	for _, bad := range []string{
		`/io/stdout:wo { println("INJECTED_VIA_USES"); return 0; } func _dummy() -> i32`,
		`/fs/../etc:ro`,
		`/fs:exec`,
		`/io/stdout:wo,`,
	} {
		out, errOut, code = runEnv("eval", "--no-cache", "--uses", bad, "1")
		if code != 2 || strings.Contains(out, "INJECTED_VIA_USES") || !strings.Contains(errOut, "invalid --uses") {
			t.Fatalf("expected exit=2 rejection for --uses %q, got code=%d out=%q err=%q", bad, code, out, errOut)
		}
	}
}

func TestNewScriptExecutableScaffold(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	scriptPath := filepath.Join(tmp, "greet.kd")
	binDir := filepath.Dir(bin)
	env := append(os.Environ(),
		"KUDA_SCRIPT_CACHE="+cacheDir,
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)

	out, errOut, code := runKuda(t, bin, repoRoot, "new", "--script", scriptPath)
	if code != 0 {
		t.Fatalf("kuda new --script failed: code=%d out=%s err=%s", code, out, errOut)
	}
	st, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable script mode, got %o", st.Mode().Perm())
	}

	cmd := exec.Command(scriptPath, "world")
	cmd.Dir = repoRoot
	cmd.Env = env
	var runOut, runErr bytes.Buffer
	cmd.Stdout = &runOut
	cmd.Stderr = &runErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("running scaffolded script failed: %v\nstdout=%s\nstderr=%s", err, runOut.String(), runErr.String())
	}
	if runOut.String() != "hello, world\n" {
		t.Fatalf("scaffolded script stdout=%q, want %q", runOut.String(), "hello, world\n")
	}
}

func TestRuntimeFibersCLIAndCacheSeparation(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "rt-cache")
	env := append(os.Environ(), "KUDA_SCRIPT_CACHE="+cacheDir)

	prog := filepath.Join(tmp, "fib_cli.kd")
	src := `pkg fibcli

func main() -> i32 uses /io/stdout:wo {
    let ch: chan<i64> = chan<i64>(4);
    par {
        ch <- 20;
        ch <- 22;
    }
    let a: i64 = <-ch;
    let b: i64 = <-ch;
    println("FIBERS_CLI={}", a + b);
    return 0;
}
`
	if err := os.WriteFile(prog, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	runEnv := func(args ...string) (string, string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = repoRoot
		cmd.Env = env
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatalf("exec %v: %v", args, err)
			}
		}
		return out.String(), errBuf.String(), code
	}

	// Invalid --runtime exits 2 on kuda run.
	_, errOut, code := runEnv("run", "--runtime=bogus", prog)
	if code != 2 || !strings.Contains(errOut, "invalid --runtime") {
		t.Fatalf("expected exit=2 for invalid --runtime=bogus, got code=%d err=%q", code, errOut)
	}

	// Run on both fibers and pthread; verify distinct cache entries & identical output.
	fOut, fErr, code := runEnv("run", "--runtime=fibers", prog)
	if code != 0 || strings.TrimSpace(fOut) != "FIBERS_CLI=42" {
		t.Fatalf("kuda run --runtime=fibers failed: code=%d out=%q err=%q", code, fOut, fErr)
	}
	pOut, pErr, code := runEnv("run", "--runtime=pthread", prog)
	if code != 0 || strings.TrimSpace(pOut) != "FIBERS_CLI=42" {
		t.Fatalf("kuda run --runtime=pthread failed: code=%d out=%q err=%q", code, pOut, pErr)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 distinct cached ELFs (fibers + pthread), got %d", len(entries))
	}

	// Build with --runtime=fibers succeeds and produces zero-alloc smaller binary.
	fBin := filepath.Join(tmp, "fib_out")
	bOut, bErr, code := runEnv("build", "--runtime=fibers", "-o", fBin, prog)
	if code != 0 || !strings.Contains(bOut, "allocates:null") {
		t.Fatalf("kuda build --runtime=fibers failed: code=%d out=%q err=%q", code, bOut, bErr)
	}
	_, bbErr, code := runEnv("build", "--runtime=bogus", "-o", filepath.Join(tmp, "bogus"), prog)
	if code == 0 || !strings.Contains(bbErr, "invalid --runtime") {
		t.Fatalf("expected kuda build --runtime=bogus rejection, got code=%d err=%q", code, bbErr)
	}
}
