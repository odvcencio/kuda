package portable_test

import (
	"bytes"
	"context"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/frontend"
)

const sampleProgram = `
pkg portable_demo

func AddScaled(a: i64, b: i64) -> i64 {
    return a * 3 + b;
}

func main() -> i32 uses /env:ro {
    let argc: usize = os.argc();
    var greeting: str = "kuda-portable";
    if argc > 1 {
        greeting = os.argv(1);
    }
    let ch: chan<i64> = chan<i64>(2);
    par {
        { ch <- AddScaled(10, 5); }
        { ch <- AddScaled(2, 1); }
    }
    let r1: i64 = <-ch;
    let r2: i64 = <-ch;
    let total: i64 = r1 + r2;
    let matched: bool = str.contains(greeting, "port");
    println("greeting={} total={} matched={} argc={}", greeting, total, matched, argc);
    return 0;
}
`

const richFeaturesProgram = `
pkg portable_rich

@wire(size=12, align=1)
struct FrameHdr {
    magic: u32be,
    version: u16le,
    flags: u16le,
    length: u32le,
}

enum Mode : u8 {
    Idle = 0,
    Active = 1,
}

func sum_slice(xs: []i64) -> i64 {
    var acc: i64 = 0;
    for i in 0..xs.len {
        acc = acc + xs[i];
    }
    return acc;
}

func CheckAll(path: str) -> !i32 uses /fs:rw, /clock:ro, /rand:ro, /env:ro {
    let hdr: FrameHdr = FrameHdr.{ magic: 0x4b554441, version: 1, flags: 3, length: 42 };
    let mode: Mode = Mode.Active;
    let arr: [4]i64 = [2, 4, 6, 8];
    let s1: i64 = sum_slice(arr);
    let s2: i64 = sum_slice(arr[1..3]);
    let s3: i64 = sum_slice(arr[2..99]);
    let fee: Money = money_mul_bps($1.00, 250);
    let parsed: ?i64 = str.parse_i64("77");
    let pv: i64 = parsed.unwrap_or(0);
    let missing: ?str = os.env("KUDA_PORTABLE_MISSING_VAR");
    let mv: str = missing.unwrap_or("fallback");
    let t0: Duration = clock.mono_ns();
    let wall: i64 = clock.wall_ns();
    let r: u64 = rand.u64();
    var written: usize = 0;
    arena scratch(4KiB) {
        let zbuf: []mut u8 = scratch.alloc_zeroed(16);
        let rem: usize = arena.remaining(scratch);
        let payload: str = "first\r\nsecond\n";
        let nw: usize = fs.write_file(path, str.as_bytes(payload))?;
        written = nw;
        let raw: []u8 = fs.read_file(scratch, path)?;
        let txt: str = str.from_bytes(raw);
        let line0: str = str.split_line(txt, 0);
        let sub: str = str.slice(line0, 1, 4);
        let ok: bool = fs.exists(path) && str.starts_with(line0, "fir") && str.eq(sub, "irs");
        println("hdr={} mode={} sum={}/{}/{} fee={} pv={} mv={} nw={} rem={} zlen={} line0={} ok={} t={} w={} r={}",
            hdr.length, mode, s1, s2, s3, fee, pv, mv, written, rem, zbuf.len, line0, ok, t0.as_i64() >= 0, wall > 0, r != 0 || r == 0);
    }
    mount("memfs:/v1", "/virtual", 0);
    let f1: Fid = p9.open("/virtual/note", 2);
    let _w1: i64 = p9.write(f1, "outer");
    p9.clunk(f1);
    rfork(1) {
        mount("memfs:/v2", "/virtual", 0);
        let f2: Fid = p9.open("/virtual/note", 2);
        let _w2: i64 = p9.write(f2, "inner");
        p9.clunk(f2);
    }
    for i in 0..3 {
        rfork(1) {
            mount("memfs:/v2", "/virtual", 0)
            if i == 0 { continue }
            break
        }
    }
    let f3: Fid = p9.open("/virtual/note", 0);
    var rbuf: [5]u8 = [0, 0, 0, 0, 0];
    let nread: i64 = p9.read(f3, rbuf);
    p9.clunk(f3);
    println("p9={} n={}", str.from_bytes(rbuf), nread);
    return 0;
}

func main() -> i32 uses /fs:rw, /clock:ro, /rand:ro, /env:ro {
    let target: str = os.argv(1);
    let res: !i32 = CheckAll(target);
    if res.err != 0 {
        eprintln("err={}", res.err);
        return res.err;
    }
    return res.val;
}
`

func TestTargetHelpersAndErrors(t *testing.T) {
	targets := portable.SupportedTargets()
	if len(targets) != 9 {
		t.Fatalf("SupportedTargets() count = %d, want 9", len(targets))
	}
	want := map[string]string{
		"linux/amd64":   "",
		"linux/arm64":   "",
		"darwin/arm64":  "",
		"darwin/amd64":  "",
		"windows/amd64": ".exe",
		"windows/arm64": ".exe",
		"freebsd/amd64": "",
		"plan9/amd64":   "",
		"wasip1/wasm":   ".wasm",
	}
	for _, tgt := range targets {
		sfx, ok := want[tgt.String()]
		if !ok {
			t.Fatalf("unexpected supported target %q", tgt.String())
		}
		if tgt.ExeSuffix() != sfx {
			t.Fatalf("target %s ExeSuffix() = %q, want %q", tgt, tgt.ExeSuffix(), sfx)
		}
		parsed, err := portable.ParseTarget(strings.ToUpper(" " + tgt.String() + " "))
		if err != nil || parsed != tgt {
			t.Fatalf("ParseTarget(%q) = (%v, %v), want (%v, nil)", tgt.String(), parsed, err, tgt)
		}
	}
	for _, bad := range []string{"", "linux", "linux/", "/amd64", "solaris/sparc"} {
		if _, err := portable.ParseTarget(bad); err == nil {
			t.Fatalf("expected error for invalid target %q", bad)
		}
	}
	if _, err := portable.BuildExecutable(context.Background(), nil, portable.BuildOptions{
		Target:     portable.Target{OS: "linux", Arch: "amd64"},
		OutputPath: filepath.Join(t.TempDir(), "out"),
	}); err == nil {
		t.Fatalf("expected error for nil module")
	}
	mod, diags, err := frontend.Compile("demo.kd", []byte(sampleProgram))
	if err != nil {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}
	if _, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
		Target:     portable.Target{OS: "linux", Arch: "amd64"},
		OutputPath: "",
	}); err == nil {
		t.Fatalf("expected error for empty output path")
	}
	if _, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
		Target:     portable.Target{OS: "bogus", Arch: "cpu"},
		OutputPath: filepath.Join(t.TempDir(), "out"),
	}); err == nil {
		t.Fatalf("expected error for unsupported target")
	}
}

func TestBuildExecutableCrossPlatform(t *testing.T) {
	mod, diags, err := frontend.Compile("portable_demo.kd", []byte(sampleProgram))
	if err != nil {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}

	ctx := context.Background()
	outDir := t.TempDir()

	matrix := []struct {
		target     portable.Target
		wantFormat string
		verify     func(t *testing.T, path string, data []byte)
	}{
		{
			target:     portable.Target{OS: "linux", Arch: "amd64"},
			wantFormat: "elf64",
			verify: func(t *testing.T, path string, _ []byte) {
				ef, err := elf.Open(path)
				if err != nil {
					t.Fatalf("elf.Open: %v", err)
				}
				defer ef.Close()
				if ef.Machine != elf.EM_X86_64 {
					t.Fatalf("ELF machine = %v, want EM_X86_64", ef.Machine)
				}
				if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
					cmd := exec.Command(path, "portable-world")
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("run linux/amd64 failed: %v\n%s", err, out)
					}
					want := "greeting=portable-world total=42 matched=true argc=2\n"
					if string(out) != want {
						t.Fatalf("stdout = %q, want %q", string(out), want)
					}
				}
			},
		},
		{
			target:     portable.Target{OS: "linux", Arch: "arm64"},
			wantFormat: "elf64",
			verify: func(t *testing.T, path string, _ []byte) {
				ef, err := elf.Open(path)
				if err != nil {
					t.Fatalf("elf.Open: %v", err)
				}
				defer ef.Close()
				if ef.Machine != elf.EM_AARCH64 {
					t.Fatalf("ELF machine = %v, want EM_AARCH64", ef.Machine)
				}
			},
		},
		{
			target:     portable.Target{OS: "darwin", Arch: "arm64"},
			wantFormat: "macho64",
			verify: func(t *testing.T, path string, _ []byte) {
				mf, err := macho.Open(path)
				if err != nil {
					t.Fatalf("macho.Open: %v", err)
				}
				defer mf.Close()
				if mf.Cpu != macho.CpuArm64 {
					t.Fatalf("Mach-O cpu = %v, want CpuArm64", mf.Cpu)
				}
			},
		},
		{
			target:     portable.Target{OS: "darwin", Arch: "amd64"},
			wantFormat: "macho64",
			verify: func(t *testing.T, path string, _ []byte) {
				mf, err := macho.Open(path)
				if err != nil {
					t.Fatalf("macho.Open: %v", err)
				}
				defer mf.Close()
				if mf.Cpu != macho.CpuAmd64 {
					t.Fatalf("Mach-O cpu = %v, want CpuAmd64", mf.Cpu)
				}
			},
		},
		{
			target:     portable.Target{OS: "windows", Arch: "amd64"},
			wantFormat: "pe32+",
			verify: func(t *testing.T, path string, _ []byte) {
				pf, err := pe.Open(path)
				if err != nil {
					t.Fatalf("pe.Open: %v", err)
				}
				defer pf.Close()
				if pf.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
					t.Fatalf("PE machine = %#x, want %#x", pf.Machine, pe.IMAGE_FILE_MACHINE_AMD64)
				}
			},
		},
		{
			target:     portable.Target{OS: "windows", Arch: "arm64"},
			wantFormat: "pe32+",
			verify: func(t *testing.T, path string, _ []byte) {
				pf, err := pe.Open(path)
				if err != nil {
					t.Fatalf("pe.Open: %v", err)
				}
				defer pf.Close()
				if pf.Machine != pe.IMAGE_FILE_MACHINE_ARM64 {
					t.Fatalf("PE machine = %#x, want %#x", pf.Machine, pe.IMAGE_FILE_MACHINE_ARM64)
				}
			},
		},
		{
			target:     portable.Target{OS: "freebsd", Arch: "amd64"},
			wantFormat: "elf64",
			verify: func(t *testing.T, path string, _ []byte) {
				ef, err := elf.Open(path)
				if err != nil {
					t.Fatalf("elf.Open: %v", err)
				}
				defer ef.Close()
				if ef.Machine != elf.EM_X86_64 {
					t.Fatalf("ELF machine = %v, want EM_X86_64", ef.Machine)
				}
				if ef.OSABI != elf.ELFOSABI_FREEBSD {
					t.Fatalf("ELF OSABI = %v, want ELFOSABI_FREEBSD", ef.OSABI)
				}
			},
		},
		{
			target:     portable.Target{OS: "plan9", Arch: "amd64"},
			wantFormat: "plan9",
			verify: func(t *testing.T, _ string, data []byte) {
				if len(data) < 40 {
					t.Fatalf("plan9/amd64 binary too short: %d bytes", len(data))
				}
				magic := binary.BigEndian.Uint32(data[:4])
				if magic != 0x00008a97 {
					t.Fatalf("plan9/amd64 magic = %#08x, want 0x00008a97", magic)
				}
			},
		},
		{
			target:     portable.Target{OS: "wasip1", Arch: "wasm"},
			wantFormat: "wasm32",
			verify: func(t *testing.T, _ string, data []byte) {
				wantMagic := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
				if len(data) < len(wantMagic) || !bytes.Equal(data[:8], wantMagic) {
					t.Fatalf("wasip1/wasm header mismatch: %x", data[:min(len(data), 8)])
				}
			},
		},
	}

	for _, tc := range matrix {
		t.Run(tc.target.String(), func(t *testing.T) {
			outPath := filepath.Join(outDir, "demo-"+tc.target.OS+"-"+tc.target.Arch+tc.target.ExeSuffix())
			res, err := portable.BuildExecutable(ctx, mod, portable.BuildOptions{
				Target:       tc.target,
				OutputPath:   outPath,
				Strip:        true,
				Reproducible: true,
			})
			if err != nil {
				t.Fatalf("BuildExecutable(%s) failed: %v", tc.target, err)
			}
			if res.Format != tc.wantFormat {
				t.Fatalf("Format = %q, want %q", res.Format, tc.wantFormat)
			}
			if res.SizeBytes <= 0 || len(res.SHA256) != 64 {
				t.Fatalf("unexpected metadata: %+v", res)
			}
			data, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", outPath, err)
			}
			if int64(len(data)) != res.SizeBytes {
				t.Fatalf("size mismatch: file=%d result=%d", len(data), res.SizeBytes)
			}
			tc.verify(t, outPath, data)
			t.Logf("target=%s format=%s size=%dB build=%s sha256=%s",
				res.Target, res.Format, res.SizeBytes, res.Duration.Round(1000000), res.SHA256)
		})
	}
}

func TestBuildExecutableReproducible(t *testing.T) {
	mod, diags, err := frontend.Compile("portable_demo.kd", []byte(sampleProgram))
	if err != nil {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	target := portable.Target{OS: "linux", Arch: "amd64"}

	res1, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
		Target:       target,
		OutputPath:   filepath.Join(dir1, "app"),
		Strip:        true,
		Reproducible: true,
	})
	if err != nil {
		t.Fatalf("build 1 failed: %v", err)
	}
	res2, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
		Target:       target,
		OutputPath:   filepath.Join(dir2, "app"),
		Strip:        true,
		Reproducible: true,
	})
	if err != nil {
		t.Fatalf("build 2 failed: %v", err)
	}
	if res1.SHA256 != res2.SHA256 {
		t.Fatalf("non-reproducible SHA256: %s != %s", res1.SHA256, res2.SHA256)
	}
	b1, err := os.ReadFile(res1.OutputPath)
	if err != nil {
		t.Fatalf("read build 1: %v", err)
	}
	b2, err := os.ReadFile(res2.OutputPath)
	if err != nil {
		t.Fatalf("read build 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("reproducible outputs differ byte-for-byte (%d vs %d)", len(b1), len(b2))
	}
	t.Logf("reproducible linux/amd64 sha256=%s size=%dB", res1.SHA256, res1.SizeBytes)
}

func TestRichFeaturesLiveExecution(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("live execution test targets linux/amd64")
	}
	mod, diags, err := frontend.Compile("portable_rich.kd", []byte(richFeaturesProgram))
	if err != nil {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}
	outPath := filepath.Join(t.TempDir(), "rich")
	res, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
		Target:       portable.Target{OS: "linux", Arch: "amd64"},
		OutputPath:   outPath,
		Strip:        true,
		Reproducible: true,
	})
	if err != nil {
		t.Fatalf("BuildExecutable failed: %v", err)
	}
	dataFile := filepath.Join(t.TempDir(), "note.txt")
	cmd := exec.Command(outPath, dataFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run rich binary failed: %v\n%s", err, out)
	}
	want := "hdr=42 mode=1 sum=20/10/14 fee=25000 pv=77 mv=fallback nw=14 rem=4080 zlen=16 line0=first ok=true t=true w=true r=true\np9=outer n=5\n"
	if string(out) != want {
		t.Fatalf("stdout = %q, want %q", string(out), want)
	}
	t.Logf("rich linux/amd64 size=%dB build=%s sha256=%s", res.SizeBytes, res.Duration.Round(1000000), res.SHA256)
}

const phase11Program = `
pkg portable_p11

@budget(arena = 16KiB, threads = 4, disk_write = 16)
func try_capped_write(path: str) -> !usize uses /fs:wo {
    return fs.write_file(path, str.as_bytes("0123456789abcdef0123"));
}

func main() -> i32 uses /fs:rw, /clock:ro, /env:ro {
    var counter: i64 = 0;
    let tok: u64 = cancel.token();
    par {
        {
            for _i in 0..1000 {
                let _old: i64 = atomic.add_i64(&mut counter, 1);
            }
        }
        {
            for _j in 0..1000 {
                let _old: i64 = atomic.add_i64(&mut counter, 1);
            }
        }
        {
            cancel.trigger(tok);
        }
    }
    atomic.fence();
    let final_cnt: i64 = atomic.load_i64(&counter);
    let _swapped: bool = atomic.cas_i64(&mut counter, 2000, 2001);
    let after_cas: i64 = atomic.load_i64(&counter);
    let cancelled: bool = cancel.is_cancelled(tok);

    let ch: chan<i64> = chan<i64>(1);
    let t0: Duration = clock.mono_ns();
    var timed_out: bool = false;
    alt {
        _v := <-ch => { timed_out = false; },
        _t := <-timeout(15ms) => { timed_out = true; },
    }
    let elapsed_ns: i64 = clock.mono_ns().as_i64() - t0.as_i64();

    let cpus: usize = os.cpu_count();
    let rss: Bytes = mem.rss_bytes();

    let out_path: str = os.argv(1);
    let capped_res: !usize = try_capped_write(out_path);
    disk.set_write_budget(32B);
    let w1: !usize = fs.write_file(out_path, str.as_bytes("01234567890123456789"));
    let written1: Bytes = disk.bytes_written();
    let w2: !usize = fs.write_file(out_path, str.as_bytes("01234567890123456789"));
    let view_res: ![]u8 = fs.mmap_ro(out_path);
    var view_len: usize = 0;
    if view_res.err == 0 {
        view_len = view_res.val.len;
        fs.munmap(view_res.val);
    }

    println("cnt={} cas={} cancel={} timeout={} elapsed_ok={} cpus_ok={} rss_ok={} capped_err={} w1={} written={} w2_err={} view_len={}",
        final_cnt, after_cas, cancelled, timed_out, elapsed_ns >= 10000000, cpus >= 1, rss.as_u64() > 0,
        capped_res.err, w1.val, written1, w2.err, view_len);
    return 0;
}
`

func TestPhase11ConcurrencyBudgetAndCrossCompile(t *testing.T) {
	mod, diags, err := frontend.Compile("portable_p11.kd", []byte(phase11Program))
	if err != nil {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}

	outDir := t.TempDir()
	targets := []struct {
		target     portable.Target
		wantFormat string
		execLive   bool
	}{
		{target: portable.Target{OS: "linux", Arch: "amd64"}, wantFormat: "elf64", execLive: true},
		{target: portable.Target{OS: "linux", Arch: "arm64"}, wantFormat: "elf64"},
		{target: portable.Target{OS: "darwin", Arch: "arm64"}, wantFormat: "macho64"},
		{target: portable.Target{OS: "windows", Arch: "amd64"}, wantFormat: "pe32+"},
		{target: portable.Target{OS: "plan9", Arch: "amd64"}, wantFormat: "plan9"},
		{target: portable.Target{OS: "wasip1", Arch: "wasm"}, wantFormat: "wasm32"},
	}

	for _, tc := range targets {
		t.Run(tc.target.String(), func(t *testing.T) {
			outPath := filepath.Join(outDir, "p11-"+tc.target.OS+"-"+tc.target.Arch+tc.target.ExeSuffix())
			res, err := portable.BuildExecutable(context.Background(), mod, portable.BuildOptions{
				Target:       tc.target,
				OutputPath:   outPath,
				Strip:        true,
				Reproducible: true,
			})
			if err != nil {
				t.Fatalf("BuildExecutable(%s) failed: %v", tc.target, err)
			}
			if res.Format != tc.wantFormat {
				t.Fatalf("Format = %q, want %q", res.Format, tc.wantFormat)
			}
			if tc.execLive && runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
				dataFile := filepath.Join(t.TempDir(), "budget.txt")
				cmd := exec.Command(outPath, dataFile)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("run phase11 linux/amd64 failed: %v\n%s", err, out)
				}
				want := "cnt=2000 cas=2001 cancel=true timeout=true elapsed_ok=true cpus_ok=true rss_ok=true capped_err=28 w1=20 written=20 w2_err=28 view_len=20\n"
				if string(out) != want {
					t.Fatalf("stdout = %q, want %q", string(out), want)
				}
			}
			t.Logf("p11 target=%s format=%s size=%dB build=%s sha256=%s",
				res.Target, res.Format, res.SizeBytes, res.Duration.Round(1000000), res.SHA256)
		})
	}
}
