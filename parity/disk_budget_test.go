package parity

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// A failed argument, nested return, propagated error, fail, ordinary defer
// and fallthrough must all leave the same process-wide byte count and cap.
const diskBudgetProgram = `pkg quotas

@budget(disk_write = 0B)
func zero(path: str, data: str) -> !usize uses /fs:rw {
    disk.set_write_budget(0B)
    return fs.write_file(path, data.bytes())
}

@budget(disk_write = 8B)
func inner(path: str, data: str) -> !usize uses /fs:rw {
    return fs.write_file(path, data.bytes())
}

@budget(disk_write = 3B)
func outer(path: str, data: str) -> !usize uses /fs:rw, /io/stdout:wo {
    defer {
        print("defer ")
        let late = fs.write_file(path, data.bytes())
        assert(late.err == 28)
    }
    let n = inner(path, data)?
    return n
}

@budget(disk_write = 2B)
func denied<T>(path: str, data: T) uses /fs:rw {
    let r = fs.write_file(path, data.bytes())
    assert(r.err == 28)
}

@budget(disk_write = 1B)
func failed(path: str, data: str) -> !usize uses /fs:rw {
    var code: i32 = 51
    defer {
        code = 99
        let r = fs.write_file(path, data.bytes())
        assert(r.err == 28)
    }
    fail code
}

func main() ! uses /fs:rw, /io/stdout:wo {
    let path = os.argv(1)
    let data = os.argv(2)
    let protected = os.argv(3)
    let z = zero(protected, data)
    println(z.err)
    disk.set_write_budget(6B)
    let a = outer(protected, data)
    println(a.err)
    denied(protected, data)
    let f = failed(protected, data)
    assert(f.err == 51)
    let never = fs.write_file(os.argv(4), data.bytes())
    assert(never.err != 0)
    assert(disk.bytes_written() == 0B)
    let wrote = inner(path, data)?
    assert(wrote == 4)
    let b = inner(protected, data)
    println(b.err)
    assert(disk.bytes_written() == 4B)
    disk.set_write_budget(0B)
    let done = fs.write_file(path, "ok".bytes())?
    println(done)
}
`

func TestDiskBudgetParity(t *testing.T) {
	src := []byte(diskBudgetProgram)
	for _, backend := range []string{"native", "c23", "portable"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			path := buildDiskProbe(t, backend, dir, src)
			out := filepath.Join(dir, "out")
			keep := filepath.Join(dir, "keep")
			if err := os.WriteFile(keep, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			failures := []string{filepath.Join(dir, "missing", "file")}
			if runtime.GOOS == "linux" {
				if info, err := os.Stat("/dev/full"); err == nil && info.Mode()&os.ModeCharDevice != 0 {
					failures = append(failures, "/dev/full")
				}
			}
			for _, bad := range failures {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				cmd := exec.CommandContext(ctx, path, out, "four", keep, bad)
				cmd.Dir = dir
				data, err := cmd.CombinedOutput()
				cancel()
				if err != nil || string(data) != "28\ndefer 28\n28\n2\n" {
					t.Fatalf("%s: %v, output %q", bad, err, data)
				}
				for file, want := range map[string]string{keep: "unchanged", out: "ok"} {
					if got, err := os.ReadFile(file); err != nil || string(got) != want {
						t.Fatalf("%s: got %q (%v), want %q", file, got, err, want)
					}
				}
			}
		})
	}
}

// A wider worker enters after the strict worker and exits before it.
// Synchronize with channels so the same overlap occurs on every scheduler.
func TestConcurrentDiskBudgets(t *testing.T) {
	src := []byte(`pkg caps

@budget(disk_write = 2B)
func strict(start: chan<i64>, finish: chan<i64>) {
    start <- 1
    assert((<-finish) == 1)
}
@budget(disk_write = 10B)
func loose(path: str) uses /fs:rw {
    let got = fs.write_file(path, "test".bytes())
    assert(got.err == 28)
}
@budget(threads = 3)
func main() ! uses /fs:rw, /io/stdout:wo {
    let start: chan<i64> = chan<i64>(2)
    let finish: chan<i64> = chan<i64>(2)
    let path = os.argv(1)
    par {
        { strict(start, finish) }
        {
            assert((<-start) == 1)
            loose(path)
            finish <- 1
        }
    }
    assert(disk.bytes_written() == 0B)
    let ok = fs.write_file(path, "done".bytes())?
    println(ok)
}
`)
	for _, backend := range []string{"c23", "pthread", "portable"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			path := buildDiskProbe(t, backend, dir, src)
			dst := filepath.Join(dir, "written")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			data, err := exec.CommandContext(ctx, path, dst).CombinedOutput()
			if err != nil || string(data) != "4\n" {
				t.Fatalf("overlapping budgets: %v %q", err, data)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "done" {
				t.Fatalf("write after join: %q, %v", got, err)
			}
		})
	}
}

func TestDurableDiskBudget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the FTLC durable filesystem probes use POSIX descriptors")
	}
	src := []byte(`pkg durable
@budget(disk_write = 6B)
func main() ! uses /fs:rw, /io/stdout:wo {
    let path = os.argv(1)
    let fd = fs.open_rw(path)?
    defer { fs.close(fd) }
    let n = fs.append(fd, "four".bytes())?
    assert(n == 4)
    let large = fs.pwrite(fd, 1u64, "big".bytes())
    assert(large.err == 28)
    let m = fs.pwrite(fd, 1u64, "oo".bytes())?
    assert(m == 2)
    let over = fs.append(fd, "x".bytes())
    assert(over.err == 28)
    assert(disk.bytes_written() == 6B)
    println("ok")
}
`)
	dir := t.TempDir()
	path := buildDiskProbe(t, "c23", dir, src)
	dst := filepath.Join(dir, "durable")
	data, err := exec.CommandContext(t.Context(), path, dst).CombinedOutput()
	if err != nil || string(data) != "ok\n" {
		t.Fatalf("append and pwrite: %v %q", err, data)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "foor" {
		t.Fatalf("over-budget writes changed file: %q, %v", got, err)
	}
}

func buildDiskProbe(t *testing.T, backend, dir string, src []byte) string {
	t.Helper()
	target := ir.TargetC23
	if backend == "native" {
		target = ir.TargetNative
	}
	mod, ds, err := frontend.CompileForTarget("budgets.kd", src, target)
	if err != nil {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, ds))
	}
	ir.OptimizeModule(mod)

	path := filepath.Join(dir, "probe")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	switch backend {
	case "native":
		for _, platform := range native.Targets() {
			image, err := native.Emit(mod, platform)
			if err != nil {
				t.Fatalf("emit %v: %v", platform, err)
			}
			if platform.OS == runtime.GOOS && platform.Arch == runtime.GOARCH {
				if err := os.WriteFile(path, image.Image, 0700); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := native.ParseTarget("host"); err != nil {
			t.Skip(err)
		}
	case "c23", "pthread":
		opts := c23.DefaultOptions()
		opts.UseFibers = backend == "c23"
		if backend == "c23" && strings.Contains(string(src), "par {") {
			small := opts
			small.FiberStackBytes = 4096
			if _, err := c23.Emit(mod, small); err == nil || !strings.Contains(err.Error(), "fiber stack") {
				t.Fatalf("unsafe file helper stack: %v", err)
			}
		}
		if _, err := c23.FindFTLC(); err != nil {
			t.Skip(err)
		}
		if _, err := c23.Build(t.Context(), mod, c23.BuildOptions{OutputPath: path, NoCache: true, EmitOptions: &opts}); err != nil {
			t.Fatal(err)
		}
	case "portable":
		platform, err := portable.ParseTarget(runtime.GOOS + "/" + runtime.GOARCH)
		if err != nil {
			t.Skip(err)
		}
		if _, err := portable.BuildExecutable(t.Context(), mod, portable.BuildOptions{OutputPath: path, Target: platform}); err != nil {
			t.Fatal(err)
		}
	}

	return path
}
