package kudac

import (
	"bytes"
	"context"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/native"
)

// Use the actual distribution driver with no tools on PATH. Check each
// generated file, including non-host CPUs, before executing the host image.
func testNativeDriver(t *testing.T, dir string, host native.Target, write func(string, string), run func(int, string, ...string)) {
	t.Helper()
	source := driverProbe + `
func main() -> i32 {
    var a: [2]i64
    a[1] = Answer(6)
    if Scale(5.0f32) != 5.25f32 || Factorial(5) != 120 { return 13 }
    return Pick(a, 1) as i32
}
`
	write("native.kd", source)
	const mode = "--target=native"
	const prog = "native.kd"
	run(2, "usage", "build", mode, prog, "out")
	run(2, "expected --platform", "build", mode, "--platform=other/cpu", prog, "out")
	run(1, "emission failed", "build", mode, "--platform="+host.String(), "probe.kd", "out")
	if _, err := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(err) {
		t.Fatal("an invalid native build left an output")
	}
	for _, target := range native.Targets() {
		name := strings.ReplaceAll(target.String(), "/", "-") + target.ExeSuffix()
		flag := "--platform=" + target.String()
		path := filepath.Join(dir, name)
		run(0, "", "build", mode, flag, prog, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checkNativeImage(t, target, data)
		run(2, "cannot create new executable", "build", mode, flag, "answer.kd", name)
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, data) {
			t.Fatal("existing executable changed")
		}
		run(0, "", "build", mode, flag, prog, "again-"+name)
		if repeat, err := os.ReadFile(filepath.Join(dir, "again-"+name)); err != nil || !bytes.Equal(repeat, data) {
			t.Fatalf("non-deterministic %v output", target)
		}
		if target == host {
			runNativeImage(t, path, 42)
		}
	}
	for _, tc := range []struct {
		name, src string
		want      int
	}{
		{"state", `var total:i32=10
func step(n:i32)->i32{total=total+n;return total}
func main()->i32{return step(5)+step(4)}`, 34},
		{"flow", `func sum(n:i64)->i64 {
    var i:i64
    var s:i64
    while i<n {
        i=i+1
        if i==3 {continue}
        if i>8 {break}
        s=s+i
    }
    return s
}
func main()->i32{return sum(22) as i32}`, 33},
		{"aggregate", `struct Point{x:i64,y:i32}
func point(v:i64)->Point{var p:Point;p.x=v;p.y=2;return p}
func value(p:Point)->i64{return p.x*(p.y as i64)}
func main()->i32{let p=point(21);var q=p;q.x=1;return value(p) as i32}`, 42},
		{"wide", `func f(n:u64)->u64{return ((n as f64) as u64)>>59u64}
func main()->i32{return f(9223372036854775808u64) as i32}`, 16},
		{"stack", `func pick(i:u64)->i64{var a:[8192]i64;a[8191]=42;return a[0]+a[i]}
func main()->i32{return pick(8191) as i32}`, 42},
		{"mixed", `func f(a:i64,b:i64)->i64{return a/b+a%b}
func main()->i32{return (f(-31,4)+100) as i32}`, 90},
		{"float", `func f(x:f64)->i32{
    let z=x/x
    if z!=z && !(z==z) && !(z<z) && !(z>z) && !(z<=z) && !(z>=z) {return 7}
    return 8
}
func main()->i32{return f(0.0)}`, 7},
		{"narrow", `func signed(a:i8,b:i8)->i8{return a+b}
func unsigned(a:u16,b:u16)->u16{return a*b}
func shift(a:u32,b:u32)->u32{return a<<b}
func high(a:u64,b:u64)->bool{return a>b}
func main()->i32{
    if signed(118i8,22i8) != -116i8 { return 1 }
    if unsigned(65535u16,65535u16) != 1u16 { return 2 }
    if shift(7u32,36u32) != 112u32 { return 3 }
    if !high(18446744073709551615u64,0u64) { return 4 }
    return 0
}`, 0},
		{"signed-min", `func quotient(a:i64,b:i64)->i64{return a/b}
func remainder(a:i64,b:i64)->i64{return a%b}
func main()->i32{
    let bottom = -9223372036854775807 - 1
    if quotient(bottom,-1) != bottom { return 1 }
    if remainder(bottom,-1) != 0 { return 2 }
    return 0
}`, 0},
		{"void", "func main() {}", 0},
	} {
		name := tc.name + host.ExeSuffix()
		write(tc.name+".kd", "pkg probe\n"+tc.src+"\n")
		run(0, "", "build", mode, "--platform="+host.String(), tc.name+".kd", name)
		runNativeImage(t, filepath.Join(dir, name), tc.want)
	}
}

func runNativeImage(t *testing.T, path string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = filepath.Dir(path)
	output, err := cmd.CombinedOutput()
	if err != nil && !errors.As(err, new(*exec.ExitError)) {
		t.Fatal(err)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want || len(output) != 0 {
		t.Fatalf("%s returned %v with output %q, want %d", path, err, output, want)
	}
}

func checkNativeImage(t *testing.T, target native.Target, data []byte) {
	t.Helper()
	report, err := attest.AuditBinaryAuto(data)
	if err != nil || !report.OK {
		t.Fatalf("audit %s: %v %+v", target, err, report)
	}
	arm := target.Arch == "arm64"
	switch target.OS {
	case "linux", "freebsd":
		h, err := elf.NewFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		machine, abi := elf.EM_X86_64, elf.ELFOSABI_NONE
		if arm {
			machine = elf.EM_AARCH64
		}
		if target.OS == "freebsd" {
			abi = elf.ELFOSABI_FREEBSD
		}
		if h.Machine != machine || h.OSABI != abi || h.Type != elf.ET_EXEC || len(h.Progs) != 2 || h.Progs[0].Type != elf.PT_LOAD || h.Progs[0].Flags != elf.PF_R|elf.PF_X || h.Progs[1].Type != elf.PT_GNU_STACK || h.Progs[1].Flags != elf.PF_R|elf.PF_W {
			t.Fatalf("unexpected %v ELF metadata: %+v", target, h.FileHeader)
		}
	case "windows":
		h, err := pe.NewFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		machine := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
		if arm {
			machine = pe.IMAGE_FILE_MACHINE_ARM64
		}
		imports, err := h.ImportedSymbols()
		if err != nil || h.Machine != machine || len(imports) != 1 || imports[0] != "ExitProcess:KERNEL32.dll" {
			t.Fatalf("unexpected %s: machine %x imports %q %v", target, h.Machine, imports, err)
		}
	case "darwin":
		h, err := macho.NewFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		cpu := macho.CpuAmd64
		if arm {
			cpu = macho.CpuArm64
		}
		if h.Cpu != cpu || h.Type != macho.TypeExec || h.Section("__text") == nil {
			t.Fatalf("unexpected %s Mach-O header: %+v", target, h.FileHeader)
		}
	default:
		t.Fatalf("missing image check for %s", target)
	}
}
