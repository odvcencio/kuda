package native

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// Exercise forward calls, a writable global, an unaligned memory access,
// constants on another page and the real process ABI before testing MIR.
func smoke(t *testing.T, target Target) []byte {
	t.Helper()
	m := newAssembler(target)
	m.start()
	fn, fail := new(label), new(label)
	g := m.data(12, 8)
	m.address(b, g)
	m.imm(a, 19)
	m.store(a, b, 1, 8)
	m.call(fn)
	m.imm(b, 42)
	m.cmp(a, b)
	m.branch(notEqual, fail)
	const msg = "Kuda\n"
	m.address(b, m.literal(msg))
	m.imm(c, uint64(len(msg)))
	m.io(false, 1)
	m.imm(b, uint64(len(msg)))
	m.cmp(a, b)
	m.branch(notEqual, fail)
	m.imm(a, 0)
	m.exit()
	m.mark(fail)
	m.imm(a, 45)
	m.exit()
	m.mark(fn)
	at := m.begin()
	m.frame(at, 8192)
	m.address(b, g)
	m.load(a, b, 1, 8, false)
	m.store(a, fp, -8192, 8)
	m.load(a, fp, -8192, 8, false)
	m.imm(b, 23)
	m.add(a, b)
	m.ret()
	m.code = append(m.code, make([]byte, 8192)...)
	image, err := m.image()
	if err != nil {
		t.Fatal(err)
	}
	return image
}
func TestImages(t *testing.T) {
	for _, target := range Targets() {
		t.Run(target.String(), func(t *testing.T) {
			buf := smoke(t, target)
			if !bytes.Equal(buf, smoke(t, target)) {
				t.Fatal("non-deterministic image")
			}
			r := bytes.NewReader(buf)
			switch target.OS {
			case "linux", "freebsd":
				h, err := elf.NewFile(r)
				if err != nil {
					t.Fatal(err)
				}
				want := elf.EM_X86_64
				if target.Arch == "arm64" {
					want = elf.EM_AARCH64
				}
				if h.Machine != want || h.Type != elf.ET_EXEC {
					t.Fatal(h.FileHeader)
				}
				for _, p := range h.Progs {
					if p.Type == elf.PT_INTERP || p.Flags&elf.PF_W != 0 && p.Flags&elf.PF_X != 0 {
						t.Fatal(p.ProgHeader)
					}
				}
			case "darwin":
				h, err := macho.NewFile(r)
				if err != nil {
					t.Fatal(err)
				}
				want := macho.CpuAmd64
				if target.Arch == "arm64" {
					want = macho.CpuArm64
				}
				if h.Cpu != want || h.Type != macho.TypeExec || h.Section("__text") == nil || h.Section("__bss") == nil {
					t.Fatal(h.FileHeader)
				}
			case "windows":
				h, err := pe.NewFile(r)
				if err != nil {
					t.Fatal(err)
				}
				want := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
				if target.Arch == "arm64" {
					want = pe.IMAGE_FILE_MACHINE_ARM64
				}
				if h.Machine != want || h.Section(".text") == nil {
					t.Fatal(h.FileHeader)
				}
				syms, err := h.ImportedSymbols()
				if err != nil || !slices.Contains(syms, "WriteFile:KERNEL32.dll") {
					t.Fatalf("imports %v: %v", syms, err)
				}
			}
			if target.OS == runtime.GOOS && target.Arch == runtime.GOARCH {
				path := filepath.Join(t.TempDir(), "smoke"+target.ExeSuffix())
				if err := os.WriteFile(path, buf, 0755); err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(t.Context(), path)
				cmd.Env = append(os.Environ(), "PATH=")
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != "Kuda\n" {
					t.Fatalf("executing %s: %v, %q", target, err, out)
				}
			}
		})
	}
}
