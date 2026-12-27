package c23_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

const procRunLiveSrc = `pkg proc_live

func main() -> i32 uses /proc:exec {
    var out: [512]u8
    var n: usize = 0

    // 1) Echo stdin -> stdout via /bin/cat (zero shell).
    let lit_args: [1]str = ["$HOME;echo PWN"]
    let r1 = proc.run("/bin/cat", lit_args[0..0], b"hello-kuda-proc\n", out[0..512], &mut n, 2000)
    if r1.err != 0 || r1.val != 0 || n != 16 { return 1 }
    if out[0] != 104 || out[14] != 99 || out[15] != 10 { return 2 }

    // 2) Shell metacharacters stay literal (proves direct execv, never /bin/sh).
    let r2 = proc.run("/bin/echo", lit_args[0..1], b"", out[0..512], &mut n, 2000)
    if r2.err != 0 || r2.val != 0 || n != 15 { return 3 }
    if out[0] != 36 || out[1] != 72 || out[5] != 59 { return 4 }

    // 3) Non-zero exit code + merged stderr captured.
    let bad_args: [1]str = ["/nonexistent_kuda_proc_run_probe_xyz"]
    let r3 = proc.run("/bin/ls", bad_args[0..1], b"", out[0..512], &mut n, 2000)
    if r3.err != 0 || r3.val == 0 || n == 0 { return 5 }

    // 4) Strict timeout kill returns ETIMEDOUT (110).
    let sleep_args: [1]str = ["5"]
    let r4 = proc.run("/bin/sleep", sleep_args[0..1], b"", out[0..512], &mut n, 120)
    if r4.err != 110 { return 6 }

    // 5) Missing binary returns child exit 127.
    let r5 = proc.run("/no/such/binary/kuda_probe", lit_args[0..0], b"", out[0..512], &mut n, 2000)
    if r5.err != 0 || r5.val != 127 { return 7 }

    return 0
}
`

func TestProcRunLiveSubprocess(t *testing.T) {
	mod, diags, err := frontend.Compile("proc_live.kd", []byte(procRunLiveSrc))
	if err != nil {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(procRunLiveSrc), diags))
	}

	// Verify emitted C contains zero shell invocations and uses fork+execv.
	res, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	if strings.Contains(res.Source, "/bin/sh") || !strings.Contains(res.Source, "execv(") {
		t.Fatalf("expected zero-shell fork+execv implementation")
	}

	// 1) Test with system C compiler (gcc/clang).
	cc := ""
	for _, cand := range []string{"gcc", "clang", "cc"} {
		if p, err := exec.LookPath(cand); err == nil {
			cc = p
			break
		}
	}
	if cc != "" {
		t.Run("cc", func(t *testing.T) {
			dir := t.TempDir()
			cPath := filepath.Join(dir, "proc_live.c")
			binPath := filepath.Join(dir, "proc_live")
			if err := os.WriteFile(cPath, []byte(res.Source+"\nint main(void) { return (int)proc_live_main(); }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(cc, "-std=gnu2x", "-O1", "-o", binPath, cPath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("cc build failed: %v\n%s", err, string(out))
			}
			t0 := time.Now()
			run := exec.Command(binPath)
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("proc_live (cc) failed: %v\n%s", err, string(out))
			}
			if elapsed := time.Since(t0); elapsed > 2*time.Second {
				t.Fatalf("timeout kill took too long: %v", elapsed)
			}
		})
	}

	// 2) Test with ftlc (if available).
	if ftlc, err := c23.FindFTLC(); err == nil {
		t.Run("ftlc", func(t *testing.T) {
			dir := t.TempDir()
			binPath := filepath.Join(dir, "proc_live_ftlc")
			t0 := time.Now()
			_, err := c23.Build(t.Context(), mod, c23.BuildOptions{
				FTLCPath:   ftlc,
				OutputPath: binPath,
			})
			if err != nil {
				t.Fatalf("ftlc build failed: %v", err)
			}
			run := exec.Command(binPath)
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("proc_live (ftlc) failed: %v\n%s", err, string(out))
			}
			if elapsed := time.Since(t0); elapsed > 5*time.Second {
				t.Fatalf("ftlc build+run took too long: %v", elapsed)
			}
		})
	}
}

func TestProcRunFreestandingReturnsEOPNOTSUPP(t *testing.T) {
	mod, diags, err := frontend.Compile("proc_live.kd", []byte(procRunLiveSrc))
	if err != nil {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(procRunLiveSrc), diags))
	}
	src, err := c23.EmitFreestandingC23(mod, c23.FreestandingOptions{})
	if err != nil {
		t.Fatalf("EmitFreestandingC23 failed: %v", err)
	}
	if !strings.Contains(string(src), "KD_NO_PROC") || !strings.Contains(string(src), "95") {
		t.Fatalf("expected freestanding proc.run stub returning errno 95 (EOPNOTSUPP)")
	}
}
