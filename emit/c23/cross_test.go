package c23_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func loadHelloCell(t *testing.T) *ir.Module {
	t.Helper()
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "hello_cell.kd"))
	if err != nil {
		t.Fatalf("read examples/hello_cell.kd: %v", err)
	}
	mod, diags, err := frontend.Compile("hello_cell.kd", srcBytes)
	if err != nil {
		t.Fatalf("frontend.Compile(hello_cell.kd): %v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}
	return mod
}

func loadKdgrep(t *testing.T) *ir.Module {
	t.Helper()
	mod, _, err := pkg.CompileProject(filepath.Join("..", "..", "examples", "kdgrep", "kuda.toml"))
	if err != nil {
		t.Fatalf("pkg.CompileProject(examples/kdgrep): %v", err)
	}
	return mod
}

func TestFourCompilerParityLinuxAMD64(t *testing.T) {
	info := c23.DetectToolchains()
	compilers := []struct {
		kind c23.CompilerKind
		path string
	}{
		{c23.CompilerFTLC, info.FTLC},
		{c23.CompilerZig, info.Zig},
		{c23.CompilerClang, info.Clang},
		{c23.CompilerGCC, info.GCC},
	}

	mod := loadKdgrep(t)
	tmpDir := t.TempDir()
	sampleFile := filepath.Join(tmpDir, "haystack.txt")
	if err := os.WriteFile(sampleFile, []byte("first kuda line\r\nsecond skip\nthird kuda hit\n"), 0o644); err != nil {
		t.Fatalf("write haystack: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var wantOut string
	built := 0
	for _, tc := range compilers {
		if tc.path == "" {
			t.Logf("skip %s: not installed", tc.kind)
			continue
		}
		outPath := filepath.Join(tmpDir, "kdgrep_"+string(tc.kind))
		res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
			Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
			Compiler:   tc.kind,
			OutputPath: outPath,
			EmitFacts:  tc.kind == c23.CompilerFTLC,
			Static:     tc.kind == c23.CompilerFTLC || tc.kind == c23.CompilerZig,
		})
		if err != nil {
			t.Fatalf("BuildNative(%s) failed: %v", tc.kind, err)
		}
		if tc.kind == c23.CompilerFTLC && !res.ZeroAlloc {
			t.Fatalf("ftlc kdgrep expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
		}

		cmd := exec.CommandContext(ctx, outPath, "kuda", sampleFile)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s kdgrep failed: %v stdout=%q stderr=%q", tc.kind, err, outBuf.String(), errBuf.String())
		}
		if built == 0 {
			wantOut = outBuf.String()
			wantExpected := sampleFile + ":1: first kuda line\n" + sampleFile + ":3: third kuda hit\nmatches=2\n"
			if wantOut != wantExpected {
				t.Fatalf("%s stdout=%q, want %q", tc.kind, wantOut, wantExpected)
			}
		} else if outBuf.String() != wantOut {
			t.Fatalf("%s stdout=%q differs from baseline %q", tc.kind, outBuf.String(), wantOut)
		}
		built++
		t.Logf("linux/amd64 %-5s: size=%d B compile=%s zero_alloc=%v sha=%s",
			tc.kind, res.SizeBytes, res.Duration.Round(time.Millisecond), res.ZeroAlloc, res.SHA256[:12])
	}
	if built < 4 {
		t.Logf("note: tested %d/4 compilers on this host", built)
	}
}

func TestSixPlatformNativeCrossCompileAndAudit(t *testing.T) {
	info := c23.DetectToolchains()
	if info.Zig == "" {
		t.Skip("zig cc unavailable for 6-platform cross-compilation")
	}

	helloMod := loadHelloCell(t)
	grepMod := loadKdgrep(t)
	tmpDir := t.TempDir()

	wantArch := map[string]struct {
		kind    string
		archKey string
		archVal string
	}{
		"linux/amd64":   {"elf64", "machine", "EM_X86_64"},
		"linux/arm64":   {"elf64", "machine", "EM_AARCH64"},
		"darwin/arm64":  {"macho64", "cpu", "CpuArm64"},
		"darwin/amd64":  {"macho64", "cpu", "CpuAmd64"},
		"windows/amd64": {"pe32+", "machine", "IMAGE_FILE_MACHINE_AMD64"},
		"windows/arm64": {"pe32+", "machine", "IMAGE_FILE_MACHINE_ARM64"},
	}

	apps := []struct {
		name string
		mod  *ir.Module
	}{
		{"hello_cell", helloMod},
		{"kdgrep", grepMod},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	for _, app := range apps {
		for _, plat := range c23.DefaultReleaseMatrix() {
			outPath := filepath.Join(tmpDir, app.name+"_"+plat.OS+"_"+plat.Arch+plat.ExeSuffix())
			res, err := c23.BuildNative(ctx, app.mod, c23.NativeBuildOptions{
				Platform:   plat,
				Compiler:   c23.CompilerAuto,
				OutputPath: outPath,
				EmitFacts:  true,
				Static:     true,
			})
			if err != nil {
				t.Fatalf("BuildNative(%s, %s) failed: %v", app.name, plat, err)
			}
			bin, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("read %s: %v", outPath, err)
			}
			audit, err := attest.AuditBinaryAuto(bin)
			if err != nil {
				t.Fatalf("AuditBinaryAuto(%s, %s) failed: %v", app.name, plat, err)
			}
			if !audit.OK {
				t.Fatalf("AuditBinaryAuto(%s, %s) NOT OK: findings=%+v summary=%+v", app.name, plat, audit.Findings, audit.Summary)
			}
			exp := wantArch[plat.String()]
			if audit.Kind != exp.kind {
				t.Fatalf("%s/%s kind=%q, want %q", app.name, plat, audit.Kind, exp.kind)
			}
			if gotArch, _ := audit.Summary[exp.archKey].(string); gotArch != exp.archVal {
				t.Fatalf("%s/%s %s=%q, want %q (summary=%+v)", app.name, plat, exp.archKey, gotArch, exp.archVal, audit.Summary)
			}
			switch plat.OS {
			case "linux":
				if dt, _ := audit.Summary["dt_needed_count"].(int); dt != 0 {
					t.Fatalf("%s/%s expected static ELF dt_needed_count=0, got %d", app.name, plat, dt)
				}
			case "windows":
				nx, _ := audit.Summary["nx_compat"].(bool)
				db, _ := audit.Summary["dynamic_base"].(bool)
				if !nx || !db {
					t.Fatalf("%s/%s expected PE32+ nx_compat=true dynamic_base=true, got nx=%v db=%v", app.name, plat, nx, db)
				}
			}
			t.Logf("%-10s %-13s compiler=%-4s kind=%-7s size=%d B compile=%s zero_alloc=%v",
				app.name, plat, res.Compiler, audit.Kind, res.SizeBytes, res.Duration.Round(time.Millisecond), res.ZeroAlloc)
		}
	}
}

func TestWindowsAndDarwinConcurrencyCrossCompile(t *testing.T) {
	info := c23.DetectToolchains()
	if info.Zig == "" {
		t.Skip("zig cc unavailable")
	}
	const src = `
pkg conc_xplat
pub fn main() -> i32 {
    let ch: chan<i64> = chan<i64>(4);
    let mut got: i64 = 0;
    par {
        { ch <- 42; }
        { got = <-ch; }
    }
    if got == 42 { return 0; }
    return 1;
}
`
	mod, diags, err := frontend.Compile("conc_xplat.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	tmpDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	for _, plat := range []c23.Platform{
		{OS: "linux", Arch: "arm64"},
		{OS: "darwin", Arch: "arm64"},
		{OS: "windows", Arch: "amd64"},
	} {
		outPath := filepath.Join(tmpDir, "conc_"+plat.OS+"_"+plat.Arch+plat.ExeSuffix())
		res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
			Platform:   plat,
			Compiler:   c23.CompilerZig,
			OutputPath: outPath,
			Static:     true,
		})
		if err != nil {
			t.Fatalf("BuildNative(conc_xplat, %s) failed: %v", plat, err)
		}
		bin, _ := os.ReadFile(outPath)
		audit, err := attest.AuditBinaryAuto(bin)
		if err != nil || !audit.OK {
			t.Fatalf("AuditBinaryAuto(conc_xplat, %s): err=%v audit=%+v", plat, err, audit)
		}
		t.Logf("conc_xplat %-13s: kind=%s size=%d B compile=%s", plat, audit.Kind, res.SizeBytes, res.Duration.Round(time.Millisecond))
	}
}

func TestHelloCellZeroRegressionFTLC(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	mod := loadHelloCell(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
		Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
		Compiler:   c23.CompilerFTLC,
		OutputPath: filepath.Join(t.TempDir(), "hello_cell"),
		EmitFacts:  true,
		Static:     true,
	})
	if err != nil {
		t.Fatalf("BuildNative(hello_cell, ftlc): %v", err)
	}
	if res.SizeBytes != 1280 {
		t.Fatalf("hello_cell.kd size=%d B, want exact 1280 B", res.SizeBytes)
	}
	if !res.ZeroAlloc {
		t.Fatalf("hello_cell.kd expected ZeroAlloc=true")
	}
	t.Logf("hello_cell.kd (ftlc): size=%d B zero_alloc=%v sha=%s", res.SizeBytes, res.ZeroAlloc, res.SHA256[:12])
}
