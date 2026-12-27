package c23_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func TestMNFibersCrossPlatformCompileAndAudit(t *testing.T) {
	info := c23.DetectToolchains()
	if info.Zig == "" {
		t.Skip("zig cc unavailable for ARM64/macOS M:N fiber cross-compilation")
	}

	const src = `
pkg mn_xplat
pub func main() -> i32 {
    let ch: chan<i64> = chan<i64>(4)
    var got: i64 = 0
    par {
        { ch <- 42 }
        { got = <-ch }
    }
    if got == 42 { return 0 }
    return 1
}
`
	mod, diags, err := frontend.Compile("mn_xplat.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile(mn_xplat.kd): %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	targets := []struct {
		plat    c23.Platform
		kind    string
		archKey string
		archVal string
	}{
		{c23.Platform{OS: "linux", Arch: "amd64"}, "elf64", "machine", "EM_X86_64"},
		{c23.Platform{OS: "linux", Arch: "arm64"}, "elf64", "machine", "EM_AARCH64"},
		{c23.Platform{OS: "darwin", Arch: "amd64"}, "macho64", "cpu", "CpuAmd64"},
		{c23.Platform{OS: "darwin", Arch: "arm64"}, "macho64", "cpu", "CpuArm64"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	tmpDir := t.TempDir()

	for _, workers := range []int{1, 4} {
		for _, tc := range targets {
			emitOpts := c23.DefaultOptions()
			emitOpts.UseFibers = true
			emitOpts.FiberWorkers = workers
			outPath := filepath.Join(tmpDir, fmt.Sprintf("mn_w%d_%s_%s", workers, tc.plat.OS, tc.plat.Arch))
			res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
				Platform:   tc.plat,
				Compiler:   c23.CompilerZig,
				OptLevel:   "-O3",
				OutputPath: outPath,
				Static:     tc.plat.OS == "linux",
				EmitOpts:   &emitOpts,
			})
			if err != nil {
				t.Fatalf("BuildNative(w=%d, %s) failed: %v", workers, tc.plat, err)
			}
			cSrc := string(res.CSource)
			wantMarker := fmt.Sprintf("KD_FIBER_WORKER_THREADS = %du", workers)
			if !strings.Contains(cSrc, "KD_FIBER_RUNTIME_INCLUDED") || !strings.Contains(cSrc, wantMarker) {
				t.Fatalf("w=%d %s missing expected fiber runtime marker %q", workers, tc.plat, wantMarker)
			}
			if workers == 1 {
				assertNoPthreadRuntime(t, cSrc)
			} else if !strings.Contains(cSrc, "pthread_create") {
				t.Fatalf("w=%d %s expected multi-worker pthread_create", workers, tc.plat)
			}

			bin, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("read %s: %v", outPath, err)
			}
			audit, err := attest.AuditBinaryAuto(bin)
			if err != nil || !audit.OK {
				t.Fatalf("AuditBinaryAuto(w=%d, %s): err=%v audit=%+v", workers, tc.plat, err, audit)
			}
			if audit.Kind != tc.kind {
				t.Fatalf("w=%d %s kind=%q, want %q", workers, tc.plat, audit.Kind, tc.kind)
			}
			if gotArch, _ := audit.Summary[tc.archKey].(string); gotArch != tc.archVal {
				t.Fatalf("w=%d %s %s=%q, want %q", workers, tc.plat, tc.archKey, gotArch, tc.archVal)
			}
			if tc.plat.OS == "linux" {
				if dt, _ := audit.Summary["dt_needed_count"].(int); dt != 0 {
					t.Fatalf("w=%d %s expected static ELF dt_needed_count=0, got %d", workers, tc.plat, dt)
				}
			}
			t.Logf("mn_xplat w=%d %-12s kind=%-7s arch=%-10s size=%d B compile=%s",
				workers, tc.plat, audit.Kind, tc.archVal, res.SizeBytes, res.Duration.Round(time.Millisecond))
		}
	}
}

func TestMNFibersARM64BTIAndAppleSiliconABIDisasm(t *testing.T) {
	info := c23.DetectToolchains()
	if info.Zig == "" {
		t.Skip("zig cc unavailable")
	}

	const harness = `
static kd_fiber_sched_t s;
static kd_fiber_chan_t ch;
static uint32_t ring[4];
static uint64_t results[8];

static void work(kd_fiber_sched_t *sched, void *arg) {
    uint64_t *p = (uint64_t *)arg;
    double fp = (double)(*p) + 0.5;
    kd_fiber_yield(sched);
    *p = (uint64_t)(fp * 2.0);
    uint32_t v = (uint32_t)(*p);
    (void)kd_fiber_chan_send(sched, &ch, &v);
}

int main(void) {
    kd_fiber_init(&s);
    kd_fiber_chan_init(&ch, (uint8_t *)ring, 4, sizeof(uint32_t));
    for (unsigned i = 0; i < 4; ++i) {
        results[i] = i + 1u;
        if (kd_fiber_spawn(&s, work, &results[i]) < 0) return 1;
    }
    kd_fiber_run(&s);
    kd_fiber_chan_destroy(&ch);
    kd_fiber_shutdown(&s);
    return 0;
}
`
	tmpDir := t.TempDir()
	cPath := filepath.Join(tmpDir, "mn_abi.c")
	src := c23.EmitFiberRuntimeC23(c23.FiberBudget{MaxFibers: 16, StackBytes: 4096, WorkerThreads: 4}) + harness
	if err := os.WriteFile(cPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	objdump, _ := exec.LookPath("llvm-objdump")
	for _, tc := range []struct {
		name  string
		tgt   string
		extra []string
		arm64 bool
	}{
		{"linux-arm64-bti", "aarch64-linux-musl", []string{"-O3", "-mcpu=neoverse_n2", "-mbranch-protection=standard"}, true},
		{"darwin-arm64-m1", "aarch64-macos", []string{"-O3", "-mcpu=apple_m1"}, true},
		{"darwin-amd64", "x86_64-macos", []string{"-O3"}, false},
		{"linux-amd64", "x86_64-linux-musl", []string{"-O3"}, false},
	} {
		objPath := filepath.Join(tmpDir, tc.name+".o")
		args := append([]string{"cc", "-target", tc.tgt, "-std=gnu23", "-Wall", "-Wextra", "-Werror", "-c", cPath, "-o", objPath}, tc.extra...)
		if out, err := exec.Command("zig", args...).CombinedOutput(); err != nil {
			t.Fatalf("%s compile failed: %v\n%s", tc.name, err, string(out))
		}
		if objdump == "" {
			continue
		}
		disRaw, err := exec.Command(objdump, "-d", objPath).CombinedOutput()
		if err != nil {
			t.Fatalf("%s llvm-objdump failed: %v", tc.name, err)
		}
		swapAsm := extractFuncDisasm(string(disRaw), "kd_fiber_swap")
		if swapAsm == "" {
			t.Fatalf("%s missing kd_fiber_swap symbol in disassembly", tc.name)
		}
		if tc.arm64 {
			for _, reg := range []string{"x19", "x20", "x21", "x22", "x23", "x24", "x25", "x26", "x27", "x28", "x29", "x30", "d8", "d9", "d10", "d11", "d12", "d13", "d14", "d15", "sp"} {
				if !strings.Contains(swapAsm, reg) {
					t.Fatalf("%s kd_fiber_swap missing callee-saved %s:\n%s", tc.name, reg, swapAsm)
				}
			}
			if strings.Contains(swapAsm, "x18") {
				t.Fatalf("%s kd_fiber_swap must never touch Apple Silicon reserved x18:\n%s", tc.name, swapAsm)
			}
			if strings.Contains(swapAsm, "br\tx30") || strings.Contains(swapAsm, "br x30") {
				t.Fatalf("%s kd_fiber_swap should use ret instead of br x30 for BTI compatibility:\n%s", tc.name, swapAsm)
			}
			if !strings.Contains(swapAsm, "\tret") {
				t.Fatalf("%s kd_fiber_swap missing ret terminator:\n%s", tc.name, swapAsm)
			}
			if strings.Contains(swapAsm, "xzr") {
				t.Fatalf("%s kd_fiber_swap should use str/ldr x28 rather than xzr pair:\n%s", tc.name, swapAsm)
			}
		} else {
			for _, reg := range []string{"%rbp", "%rbx", "%r12", "%r13", "%r14", "%r15", "%rsp"} {
				if !strings.Contains(swapAsm, reg) {
					t.Fatalf("%s kd_fiber_swap missing callee-saved %s:\n%s", tc.name, reg, swapAsm)
				}
			}
		}
		t.Logf("%-16s kd_fiber_swap ABI check OK (%d insn lines)", tc.name, strings.Count(swapAsm, "\n"))
	}
}

func extractFuncDisasm(dis, funcName string) string {
	lines := strings.Split(dis, "\n")
	var out []string
	capturing := false
	for _, ln := range lines {
		if strings.Contains(ln, "<"+funcName+">:") || strings.Contains(ln, "<_"+funcName+">:") {
			capturing = true
			out = append(out, ln)
			continue
		}
		if capturing {
			if strings.TrimSpace(ln) == "" || (strings.HasSuffix(strings.TrimSpace(ln), ">:") && !strings.Contains(ln, funcName)) {
				break
			}
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}
