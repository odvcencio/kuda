package attest_test

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/stdlib"
)

func repoPath(rel string) string {
	return filepath.Join("..", filepath.FromSlash(rel))
}

func requireFTLC(t *testing.T) string {
	t.Helper()
	bin, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not available on host: %v", err)
	}
	return bin
}

func buildC23Bytes(t *testing.T, mod *ir.Module, srcBytes []byte, outName string) ([]byte, *c23.BuildResult) {
	t.Helper()
	dir := t.TempDir()
	outPath := filepath.Join(dir, outName)
	res, err := c23.Build(context.Background(), mod, c23.BuildOptions{
		OutputPath:  outPath,
		NoCache:     true,
		SourceBytes: srcBytes,
	})
	if err != nil {
		t.Fatalf("c23.Build(%s): %v", outName, err)
	}
	b, err := os.ReadFile(res.BinaryPath)
	if err != nil {
		t.Fatalf("read built ELF %s: %v", res.BinaryPath, err)
	}
	return b, res
}

func TestReproducibleBuildsAllBackends(t *testing.T) {
	requireFTLC(t)

	// 1. C23 static ELF: single-file hello_cell.kd.
	hcSrc, err := os.ReadFile(repoPath("examples/hello_cell.kd"))
	if err != nil {
		t.Fatalf("read hello_cell.kd: %v", err)
	}
	hcMod, _, err := frontend.Compile("examples/hello_cell.kd", hcSrc)
	if err != nil {
		t.Fatalf("compile hello_cell.kd: %v", err)
	}
	hcELF1, _ := buildC23Bytes(t, hcMod, hcSrc, "hello_cell")
	hcELF2, _ := buildC23Bytes(t, hcMod, hcSrc, "hello_cell")
	if !bytes.Equal(hcELF1, hcELF2) {
		t.Fatalf("hello_cell ELF not reproducible: %s != %s", attest.SHA256Hex(hcELF1), attest.SHA256Hex(hcELF2))
	}
	t.Logf("reproducible c23 hello_cell: %d B sha256=%s", len(hcELF1), attest.SHA256Hex(hcELF1))

	// 2. C23 static ELF: multi-file examples/workspace_demo.
	wdMod, _, err := pkg.CompileProject(repoPath("examples/workspace_demo"), pkg.Options{
		Target:       ir.TargetC23,
		DisableCache: true,
	})
	if err != nil {
		t.Fatalf("compile workspace_demo: %v", err)
	}
	wdELF1, _ := buildC23Bytes(t, wdMod, nil, "workspace_demo")
	wdELF2, _ := buildC23Bytes(t, wdMod, nil, "workspace_demo")
	if !bytes.Equal(wdELF1, wdELF2) {
		t.Fatalf("workspace_demo ELF not reproducible: %s != %s", attest.SHA256Hex(wdELF1), attest.SHA256Hex(wdELF2))
	}
	t.Logf("reproducible c23 workspace_demo: %d B sha256=%s", len(wdELF1), attest.SHA256Hex(wdELF1))

	// 3. GoPkg (.go/.s): examples/gopkg_kernel.kd emitted into two distinct TempDirs.
	gkSrc, err := os.ReadFile(repoPath("examples/gopkg_kernel.kd"))
	if err != nil {
		t.Fatalf("read gopkg_kernel.kd: %v", err)
	}
	gkMod, _, err := frontend.Compile("examples/gopkg_kernel.kd", gkSrc)
	if err != nil {
		t.Fatalf("compile gopkg_kernel.kd: %v", err)
	}
	dir1, dir2 := t.TempDir(), t.TempDir()
	res1, err := gopkg.Emit(gkMod, dir1, gopkg.Options{EmitParityTest: true})
	if err != nil {
		t.Fatalf("gopkg.Emit run 1: %v", err)
	}
	res2, err := gopkg.Emit(gkMod, dir2, gopkg.Options{EmitParityTest: true})
	if err != nil {
		t.Fatalf("gopkg.Emit run 2: %v", err)
	}
	if len(res1.Files) != len(res2.Files) {
		t.Fatalf("gopkg file count mismatch: %d vs %d", len(res1.Files), len(res2.Files))
	}
	codeFiles := 0
	for i := range res1.Files {
		name1 := filepath.Base(res1.Files[i])
		name2 := filepath.Base(res2.Files[i])
		if name1 != name2 {
			t.Fatalf("gopkg file name mismatch: %s vs %s", name1, name2)
		}
		b1, err := os.ReadFile(res1.Files[i])
		if err != nil {
			t.Fatalf("read %s: %v", res1.Files[i], err)
		}
		b2, err := os.ReadFile(res2.Files[i])
		if err != nil {
			t.Fatalf("read %s: %v", res2.Files[i], err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("gopkg %s not reproducible: %s != %s", name1, attest.SHA256Hex(b1), attest.SHA256Hex(b2))
		}
		if strings.HasSuffix(name1, ".go") || strings.HasSuffix(name1, ".s") {
			codeFiles++
		}
		t.Logf("reproducible gopkg %s: %d B sha256=%s", name1, len(b1), attest.SHA256Hex(b1))
	}
	if codeFiles == 0 {
		t.Fatal("expected generated .go/.s files from gopkg.Emit")
	}

	// 4. Freestanding wasm32: examples/gosx_island.kd written to two distinct TempDirs.
	giSrc, err := os.ReadFile(repoPath("examples/gosx_island.kd"))
	if err != nil {
		t.Fatalf("read gosx_island.kd: %v", err)
	}
	giWasmMod, _, err := frontend.Compile("examples/gosx_island.kd", giSrc, frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("compile gosx_island.kd (wasm32): %v", err)
	}
	w1, err := wasm32.Emit(giWasmMod)
	if err != nil {
		t.Fatalf("wasm32.Emit run 1: %v", err)
	}
	w2, err := wasm32.Emit(giWasmMod)
	if err != nil {
		t.Fatalf("wasm32.Emit run 2: %v", err)
	}
	p1, p2 := filepath.Join(t.TempDir(), "gosx_island.wasm"), filepath.Join(t.TempDir(), "gosx_island.wasm")
	if err := os.WriteFile(p1, w1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, w2, 0o644); err != nil {
		t.Fatal(err)
	}
	rb1, _ := os.ReadFile(p1)
	rb2, _ := os.ReadFile(p2)
	if !bytes.Equal(rb1, rb2) {
		t.Fatalf("gosx_island wasm32 not reproducible: %s != %s", attest.SHA256Hex(rb1), attest.SHA256Hex(rb2))
	}
	t.Logf("reproducible wasm32 gosx_island: %d B sha256=%s", len(rb1), attest.SHA256Hex(rb1))

	// 5. Micro-ES2022 JS: examples/gosx_island.kd (pure ESM and WasmBridge).
	giJSMod, _, err := frontend.Compile("examples/gosx_island.kd", giSrc)
	if err != nil {
		t.Fatalf("compile gosx_island.kd (js): %v", err)
	}
	for _, tc := range []struct {
		name string
		opts js.Options
	}{
		{name: "esm", opts: js.Options{}},
		{name: "wasm-bridge", opts: js.Options{WasmBridge: true}},
	} {
		j1, err := js.Emit(giJSMod, tc.opts)
		if err != nil {
			t.Fatalf("js.Emit(%s) run 1: %v", tc.name, err)
		}
		j2, err := js.Emit(giJSMod, tc.opts)
		if err != nil {
			t.Fatalf("js.Emit(%s) run 2: %v", tc.name, err)
		}
		if !bytes.Equal(j1, j2) {
			t.Fatalf("gosx_island js(%s) not reproducible: %s != %s", tc.name, attest.SHA256Hex(j1), attest.SHA256Hex(j2))
		}
		t.Logf("reproducible js(%s) gosx_island: %d B sha256=%s", tc.name, len(j1), attest.SHA256Hex(j1))
	}
}

func TestAuditRealKudaArtifacts(t *testing.T) {
	requireFTLC(t)

	// 1. AuditELF on real hello_cell.kd static ELF64.
	hcSrc, err := os.ReadFile(repoPath("examples/hello_cell.kd"))
	if err != nil {
		t.Fatal(err)
	}
	hcMod, _, err := frontend.Compile("examples/hello_cell.kd", hcSrc)
	if err != nil {
		t.Fatal(err)
	}
	hcELF, _ := buildC23Bytes(t, hcMod, hcSrc, "hello_cell")
	elfAudit, err := attest.AuditELF(hcELF)
	if err != nil {
		t.Fatalf("AuditELF: %v", err)
	}
	if !elfAudit.OK {
		t.Fatalf("AuditELF(hello_cell) failed: %+v", elfAudit.Findings)
	}
	if elfAudit.Summary["dt_needed_count"] != 0 || elfAudit.Summary["has_pt_interp"] != false {
		t.Fatalf("unexpected ELF dynamic metadata: %+v", elfAudit.Summary)
	}
	t.Logf("AuditELF(hello_cell) OK: %+v", elfAudit.Summary)

	// 2. AuditWASM on pure freestanding compute module (zero imports allowed)
	//    AND on gosx_island.kd (declared Plan 9 capability imports allowlisted).
	freeSrc := []byte(`
pkg pure_wasm
@target(wasm32)
pub fn add_mul(a: i32, b: i32) -> i32 {
    return (a + b) * 3;
}
`)
	freeMod, _, err := frontend.Compile("pure_wasm.kd", freeSrc, frontend.WithPtrSize(4))
	if err != nil {
		t.Fatal(err)
	}
	freeWasm, err := wasm32.Emit(freeMod)
	if err != nil {
		t.Fatal(err)
	}
	freeAudit, err := attest.AuditWASM(freeWasm, nil)
	if err != nil {
		t.Fatalf("AuditWASM(pure): %v", err)
	}
	if !freeAudit.OK {
		t.Fatalf("AuditWASM(pure) failed: %+v", freeAudit.Findings)
	}
	t.Logf("AuditWASM(pure freestanding) OK: %+v", freeAudit.Summary)

	giSrc, err := os.ReadFile(repoPath("examples/gosx_island.kd"))
	if err != nil {
		t.Fatal(err)
	}
	giWasmMod, _, err := frontend.Compile("examples/gosx_island.kd", giSrc, frontend.WithPtrSize(4))
	if err != nil {
		t.Fatal(err)
	}
	giWasm, err := wasm32.Emit(giWasmMod)
	if err != nil {
		t.Fatal(err)
	}
	// First discover actual imports with strict empty allowlist (must fail).
	strictAudit, err := attest.AuditWASM(giWasm, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strictAudit.OK {
		t.Fatalf("expected gosx_island wasm to fail empty import allowlist (imports=%v)", strictAudit.Summary["imports"])
	}
	rawImps, _ := strictAudit.Summary["imports"].([]string)
	allowedAudit, err := attest.AuditWASM(giWasm, rawImps)
	if err != nil {
		t.Fatal(err)
	}
	if !allowedAudit.OK {
		t.Fatalf("AuditWASM(gosx_island with declared imports %v) failed: %+v", rawImps, allowedAudit.Findings)
	}
	t.Logf("AuditWASM(gosx_island, allow=%v) OK: %+v", rawImps, allowedAudit.Summary)

	// 3. AuditJS on real gosx_island.kd (pure ESM + WasmBridge).
	giJSMod, _, err := frontend.Compile("examples/gosx_island.kd", giSrc)
	if err != nil {
		t.Fatal(err)
	}
	for _, bridge := range []bool{false, true} {
		jsBytes, err := js.Emit(giJSMod, js.Options{WasmBridge: bridge})
		if err != nil {
			t.Fatal(err)
		}
		jsAudit, err := attest.AuditJS(string(jsBytes))
		if err != nil {
			t.Fatalf("AuditJS(bridge=%v): %v", bridge, err)
		}
		if !jsAudit.OK {
			t.Fatalf("AuditJS(gosx_island bridge=%v) failed: %+v", bridge, jsAudit.Findings)
		}
		t.Logf("AuditJS(gosx_island bridge=%v) OK: %+v", bridge, jsAudit.Summary)
	}

	// 4. AuditGoPkg on real gopkg_kernel.kd emitted files.
	gkSrc, err := os.ReadFile(repoPath("examples/gopkg_kernel.kd"))
	if err != nil {
		t.Fatal(err)
	}
	gkMod, _, err := frontend.Compile("examples/gopkg_kernel.kd", gkSrc)
	if err != nil {
		t.Fatal(err)
	}
	gpFiles, _, err := gopkg.EmitFiles(gkMod, gopkg.Options{EmitParityTest: true})
	if err != nil {
		t.Fatal(err)
	}
	gpAudit, err := attest.AuditGoPkg(gpFiles)
	if err != nil {
		t.Fatalf("AuditGoPkg: %v", err)
	}
	if !gpAudit.OK {
		t.Fatalf("AuditGoPkg(gopkg_kernel) failed hard checks: %+v", gpAudit.Findings)
	}
	if gpAudit.Summary["vzeroupper_ok"] != true {
		t.Fatalf("expected vzeroupper_ok=true: %+v", gpAudit.Summary)
	}
	if yk, _ := gpAudit.Summary["ymm_kernels"].(int); yk < 2 {
		t.Fatalf("expected at least 2 YMM kernels (dot_product_f32, saxpy_f32), got %v", gpAudit.Summary["ymm_kernels"])
	}
	if gpAudit.Summary["godoc_complete"] != true || gpAudit.Summary["missing_godoc_count"] != 0 {
		t.Fatalf("expected 100%% GoDoc coverage on gopkg_kernel: summary=%+v findings=%+v", gpAudit.Summary, gpAudit.Findings)
	}
	if len(gpAudit.Findings) != 0 {
		t.Fatalf("expected zero findings (errors or warnings) on gopkg_kernel: %+v", gpAudit.Findings)
	}
	t.Logf("AuditGoPkg(gopkg_kernel) OK: summary=%+v warnings=0", gpAudit.Summary)
}

func TestAuditNegatives(t *testing.T) {
	// ELF negatives.
	if _, err := attest.AuditELF(nil); err == nil {
		t.Fatal("expected error on empty ELF")
	}
	if _, err := attest.AuditELF([]byte("not an elf")); err == nil {
		t.Fatal("expected error on invalid ELF")
	}
	badELF := makeSyntheticBadELF64()
	ea, err := attest.AuditELF(badELF)
	if err != nil {
		t.Fatalf("AuditELF(synthetic bad): %v", err)
	}
	if ea.OK {
		t.Fatal("expected synthetic dynamic/exec-stack/WX ELF to fail AuditELF")
	}
	assertHasCheck(t, ea, "elf-no-interp")
	assertHasCheck(t, ea, "elf-nx-stack")
	assertHasCheck(t, ea, "elf-wx-load")
	assertHasCheck(t, ea, "elf-static-no-dt-needed")

	// WASM negatives.
	badMagicAudit, err := attest.AuditWASM([]byte{0, 1, 2, 3, 4, 5, 6, 7}, nil)
	if err != nil || badMagicAudit.OK {
		t.Fatalf("expected bad magic failure, got audit=%+v err=%v", badMagicAudit, err)
	}
	assertHasCheck(t, badMagicAudit, "wasm-magic")

	// Truncated section.
	truncWasm := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00, 0x01, 0x0a, 0x00}
	ta, err := attest.AuditWASM(truncWasm, nil)
	if err != nil || ta.OK {
		t.Fatalf("expected truncated section failure, got audit=%+v err=%v", ta, err)
	}
	assertHasCheck(t, ta, "wasm-section-truncated")

	// Unbounded memory (flags=0x00, min=1, no max).
	unboundedWasm := []byte{
		0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00,
		0x05, 0x03, 0x01, 0x00, 0x01,
	}
	ua, err := attest.AuditWASM(unboundedWasm, nil)
	if err != nil || ua.OK {
		t.Fatalf("expected unbounded memory failure, got audit=%+v err=%v", ua, err)
	}
	assertHasCheck(t, ua, "wasm-memory-bounded")

	// Out-of-order sections (Memory=5 before Type=1).
	oooWasm := []byte{
		0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00,
		0x05, 0x04, 0x01, 0x01, 0x01, 0x02,
		0x01, 0x01, 0x00,
	}
	oa, err := attest.AuditWASM(oooWasm, nil)
	if err != nil || oa.OK {
		t.Fatalf("expected out-of-order failure, got audit=%+v err=%v", oa, err)
	}
	assertHasCheck(t, oa, "wasm-section-order")

	// JS negatives and comment/string/regex false-positive checks.
	cleanJS := `
// eval("ignored comment")
/* new Function("x", "return x") */
const msg = "el.innerHTML = 'safe string'; document.write('no'); window.nope = 1;";
const re = /eval\(/;
export function probe(cfg) {
  const doc = cfg.doc || globalThis.document;
  return ` + "`prefix:${doc ? 1 : 0}`" + `;
}
`
	cja, err := attest.AuditJS(cleanJS)
	if err != nil || !cja.OK {
		t.Fatalf("expected cleanJS to pass AuditJS, got audit=%+v err=%v", cja, err)
	}
	if cja.Summary["globalthis_reads"] != 1 {
		t.Fatalf("expected globalthis_reads=1, got %v", cja.Summary["globalthis_reads"])
	}

	evilJS := `
eval("1+1");
const f = new Function("return 1");
el.innerHTML = "<b>x</b>";
document.write("y");
window.leaked = true;
globalThis.polluted = 123;
Object.defineProperty(globalThis, "x", { value: 1 });
module.exports = {};
const bad = ` + "`${eval('2')}`" + `;
`
	eja, err := attest.AuditJS(evilJS)
	if err != nil || eja.OK {
		t.Fatalf("expected evilJS to fail AuditJS, got audit=%+v err=%v", eja, err)
	}
	assertHasCheck(t, eja, "js-no-eval")
	assertHasCheck(t, eja, "js-no-new-function")
	assertHasCheck(t, eja, "js-no-html-sink")
	assertHasCheck(t, eja, "js-no-document-write")
	assertHasCheck(t, eja, "js-no-window-global")
	assertHasCheck(t, eja, "js-no-globalthis-pollution")
	assertHasCheck(t, eja, "js-strict-esm")

	// GoPkg negatives.
	if _, err := attest.AuditGoPkg(nil); err == nil {
		t.Fatal("expected error on empty GoPkg map")
	}
	badGoPkg := map[string][]byte{
		"bad.go": []byte(`package bad
import "C"

func Undocumented() int { return 1 }
`),
		"broken.go": []byte(`package bad
func (`),
		"bad_amd64.s": []byte(`
// Missing NOSPLIT
TEXT ·noSplitStub(SB), $0-0
	RET

// YMM kernel missing VZEROUPPER
//   0000: c5 fc 28 c8   vmovaps ymm1, ymm0
TEXT ·noVZeroKernel(SB), NOSPLIT|NOFRAME, $0-0
	BYTE $0xc5; BYTE $0xfc; BYTE $0x28; BYTE $0xc8; BYTE $0xc3

// Non-YMM Plan 9 routine referencing COPY0 must NOT false-positive
TEXT ·copyZeroOk(SB), NOSPLIT, $0-0
	MOVQ COPY0(SB), AX
	RET
`),
	}
	bga, err := attest.AuditGoPkg(badGoPkg)
	if err != nil || bga.OK {
		t.Fatalf("expected badGoPkg to fail, got audit=%+v err=%v", bga, err)
	}
	assertHasCheck(t, bga, "gopkg-no-cgo")
	assertHasCheck(t, bga, "gopkg-parse")
	assertHasCheck(t, bga, "gopkg-godoc")
	assertHasCheck(t, bga, "gopkg-asm-nosplit")
	assertHasCheck(t, bga, "gopkg-asm-vzeroupper")
	if bga.Summary["ymm_kernels"] != 1 {
		t.Fatalf("expected ymm_kernels=1 (no COPY0 false positive), got %v", bga.Summary["ymm_kernels"])
	}
}

func makeSyntheticBadELF64() []byte {
	// Header(64) + 4 Phdrs(4*56=224) = 288; interp at 288, dynamic at 320.
	buf := make([]byte, 512)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = byte(elf.ELFCLASS64)
	buf[5] = byte(elf.ELFDATA2LSB)
	buf[6] = byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(buf[16:18], uint16(elf.ET_DYN))
	binary.LittleEndian.PutUint16(buf[18:20], uint16(elf.EM_X86_64))
	binary.LittleEndian.PutUint32(buf[20:24], uint32(elf.EV_CURRENT))
	binary.LittleEndian.PutUint64(buf[32:40], 64) // e_phoff
	binary.LittleEndian.PutUint16(buf[52:54], 64) // e_ehsize
	binary.LittleEndian.PutUint16(buf[54:56], 56) // e_phentsize
	binary.LittleEndian.PutUint16(buf[56:58], 4)  // e_phnum

	writePhdr := func(idx int, typ elf.ProgType, flags elf.ProgFlag, off, filesz uint64) {
		p := buf[64+idx*56:]
		binary.LittleEndian.PutUint32(p[0:4], uint32(typ))
		binary.LittleEndian.PutUint32(p[4:8], uint32(flags))
		binary.LittleEndian.PutUint64(p[8:16], off)
		binary.LittleEndian.PutUint64(p[32:40], filesz)
		binary.LittleEndian.PutUint64(p[40:48], filesz)
	}
	copy(buf[288:], "/lib64/ld-linux-x86-64.so.2\x00")
	// DT_NEEDED (tag=1, val=1), DT_NULL (tag=0, val=0)
	binary.LittleEndian.PutUint64(buf[320:328], uint64(elf.DT_NEEDED))
	binary.LittleEndian.PutUint64(buf[328:336], 1)
	binary.LittleEndian.PutUint64(buf[336:344], uint64(elf.DT_NULL))
	binary.LittleEndian.PutUint64(buf[344:352], 0)

	writePhdr(0, elf.PT_LOAD, elf.PF_R|elf.PF_W|elf.PF_X, 0, 512)
	writePhdr(1, elf.PT_INTERP, elf.PF_R, 288, 28)
	writePhdr(2, elf.PT_GNU_STACK, elf.PF_R|elf.PF_W|elf.PF_X, 0, 0)
	writePhdr(3, elf.PT_DYNAMIC, elf.PF_R|elf.PF_W, 320, 32)
	return buf
}

func assertHasCheck(t *testing.T, a *attest.ArtifactAudit, want string) {
	t.Helper()
	for _, f := range a.Findings {
		if f.Check == want {
			return
		}
	}
	t.Fatalf("expected finding check %q in %+v", want, a.Findings)
}

func TestSLSAProvenanceAndCycloneDXSBOM(t *testing.T) {
	requireFTLC(t)

	wdMod, proj, err := pkg.CompileProject(repoPath("examples/workspace_demo"), pkg.Options{
		Target:       ir.TargetC23,
		DisableCache: true,
	})
	if err != nil {
		t.Fatalf("compile workspace_demo: %v", err)
	}
	elfBytes, buildRes := buildC23Bytes(t, wdMod, nil, "workspace_demo")
	manifestBytes, err := os.ReadFile(repoPath("examples/workspace_demo/kuda.toml"))
	if err != nil {
		t.Fatal(err)
	}
	mainKD, err := os.ReadFile(repoPath("examples/workspace_demo/src/main.kd"))
	if err != nil {
		t.Fatal(err)
	}
	mathKD, err := os.ReadFile(repoPath("examples/workspace_demo/src/math.kd"))
	if err != nil {
		t.Fatal(err)
	}
	coreKD, ok := stdlib.Source("core")
	if !ok {
		t.Fatal("stdlib core.kd missing")
	}

	simdLoops := 0
	syscallFree := true
	codeBytes := 0
	maxFrame := 0
	for _, f := range buildRes.Facts {
		codeBytes += f.CodeBytes
		if f.FrameBytes > maxFrame {
			maxFrame = f.FrameBytes
		}
		if len(f.Syscall) > 0 && string(f.Syscall) != "null" && string(f.Syscall) != "false" {
			syscallFree = false
		}
		for _, lp := range f.Loops {
			if lp.Vectorized {
				simdLoops++
			}
		}
	}

	ev1 := attest.BuildEvidence{
		ArtifactName:    "workspace_demo",
		ArtifactBytes:   elfBytes,
		Target:          "c23",
		CompilerVersion: "0.1.0",
		ModuleName:      proj.Manifest.Package.Name,
		ModuleVersion:   proj.Manifest.Package.Version,
		Sources: []attest.SourceFile{
			{Path: "src/math.kd", Content: mathKD},
			{Path: "src/main.kd", Content: mainKD},
		},
		ManifestPath:  "kuda.toml",
		ManifestBytes: manifestBytes,
		StdlibModules: []attest.SourceFile{
			{Name: "std::core", Path: "core.kd", Content: coreKD},
		},
		LocalDeps: []attest.SourceFile{
			{Name: "local_util", Path: "deps/util.kd", Version: "0.1.0", Content: []byte("pkg local_util\n")},
		},
		Capabilities:  []string{"/clock:ro", "/fs/workspace:ro", "/clock:ro"},
		WireContracts: len(wdMod.Structs),
		Facts: attest.FactsSummary{
			ZeroAlloc:     buildRes.AllZeroAlloc,
			SIMDLoops:     simdLoops,
			SyscallFree:   syscallFree,
			FunctionCount: buildRes.UserFuncCount,
			CodeBytes:     codeBytes,
			MaxFrameBytes: maxFrame,
		},
	}

	// Reverse slice orders and verify canonical byte-for-byte determinism.
	ev2 := ev1
	ev2.Sources = []attest.SourceFile{ev1.Sources[1], ev1.Sources[0]}
	ev2.Capabilities = []string{"/fs/workspace:ro", "/clock:ro"}

	stmt1, rawSLSA1, err := attest.GenerateProvenance(ev1)
	if err != nil {
		t.Fatalf("GenerateProvenance 1: %v", err)
	}
	_, rawSLSA2, err := attest.GenerateProvenance(ev2)
	if err != nil {
		t.Fatalf("GenerateProvenance 2: %v", err)
	}
	if !bytes.Equal(rawSLSA1, rawSLSA2) {
		t.Fatalf("SLSA provenance JSON not deterministic:\n%s\n---\n%s", rawSLSA1, rawSLSA2)
	}
	if stmt1.Type != attest.InTotoStatementType || stmt1.PredicateType != attest.SLSAProvenanceType {
		t.Fatalf("unexpected statement headers: _type=%s predicateType=%s", stmt1.Type, stmt1.PredicateType)
	}
	if stmt1.Predicate.BuildDefinition.BuildType != attest.KudaBuildType {
		t.Fatalf("unexpected buildType: %s", stmt1.Predicate.BuildDefinition.BuildType)
	}
	if stmt1.Predicate.BuildDefinition.Kuda == nil || len(stmt1.Predicate.BuildDefinition.Kuda.Capabilities) != 2 {
		t.Fatalf("unexpected kuda extension block: %+v", stmt1.Predicate.BuildDefinition.Kuda)
	}
	deps := stmt1.Predicate.BuildDefinition.ResolvedDependencies
	if !sort.SliceIsSorted(deps, func(i, j int) bool { return deps[i].URI < deps[j].URI }) {
		t.Fatalf("resolvedDependencies not sorted: %+v", deps)
	}

	// Verify offline provenance pass.
	vr, err := attest.VerifyProvenance(elfBytes, rawSLSA1)
	if err != nil || !vr.Valid {
		t.Fatalf("VerifyProvenance valid failed: vr=%+v err=%v", vr, err)
	}
	if vr.ExpectedSHA256 != attest.SHA256Hex(elfBytes) {
		t.Fatalf("subject sha256 mismatch: %s != %s", vr.ExpectedSHA256, attest.SHA256Hex(elfBytes))
	}

	// 1-byte tamper must FAIL.
	tampered := append([]byte(nil), elfBytes...)
	tampered[len(tampered)/2] ^= 0x01
	tvr, err := attest.VerifyProvenance(tampered, rawSLSA1)
	if err == nil || tvr.Valid {
		t.Fatalf("expected 1-byte tamper to fail VerifyProvenance, got vr=%+v err=%v", tvr, err)
	}

	// Malformed JSON and trailing JSON must FAIL.
	if vr, err := attest.VerifyProvenance(elfBytes, []byte("{bad json")); err == nil || vr.Valid {
		t.Fatal("expected malformed JSON to fail VerifyProvenance")
	}
	trailing := append(append([]byte(nil), rawSLSA1...), []byte(" {}")...)
	if vr, err := attest.VerifyProvenance(elfBytes, trailing); err == nil || vr.Valid {
		t.Fatal("expected trailing JSON garbage to fail VerifyProvenance")
	}

	// Wrong predicateType must FAIL.
	var mutated map[string]any
	if err := json.Unmarshal(rawSLSA1, &mutated); err != nil {
		t.Fatal(err)
	}
	mutated["predicateType"] = "https://example.com/other/v1"
	mutBytes, _ := json.Marshal(mutated)
	if vr, err := attest.VerifyProvenance(elfBytes, mutBytes); err == nil || vr.Valid {
		t.Fatal("expected wrong predicateType to fail VerifyProvenance")
	}

	// CycloneDX 1.5 SBOM determinism & schema validation across all 4 targets.
	bom1, rawSBOM1, err := attest.GenerateSBOM(ev1)
	if err != nil {
		t.Fatalf("GenerateSBOM 1: %v", err)
	}
	_, rawSBOM2, err := attest.GenerateSBOM(ev2)
	if err != nil {
		t.Fatalf("GenerateSBOM 2: %v", err)
	}
	if !bytes.Equal(rawSBOM1, rawSBOM2) {
		t.Fatal("CycloneDX SBOM JSON not deterministic")
	}
	if bom1.BOMFormat != "CycloneDX" || bom1.SpecVersion != "1.5" {
		t.Fatalf("unexpected SBOM header: %s %s", bom1.BOMFormat, bom1.SpecVersion)
	}
	if err := attest.ValidateSBOM(rawSBOM1); err != nil {
		t.Fatalf("ValidateSBOM failed: %v", err)
	}

	for _, tc := range []struct {
		target string
		wantRT string
	}{
		{"c23", "zero-dep static C23"},
		{"gopkg", "CGO_ENABLED=0 GoPkg"},
		{"wasm32", "freestanding wasm32"},
		{"js", "strict ESM js"},
	} {
		e := ev1
		e.Target = tc.target
		b, raw, err := attest.GenerateSBOM(e)
		if err != nil {
			t.Fatalf("GenerateSBOM(%s): %v", tc.target, err)
		}
		if err := attest.ValidateSBOM(raw); err != nil {
			t.Fatalf("ValidateSBOM(%s): %v", tc.target, err)
		}
		foundRT := false
		for _, c := range b.Components {
			if c.BOMRef == "runtime:"+tc.target && c.Name == tc.wantRT {
				foundRT = true
				break
			}
		}
		if !foundRT {
			t.Fatalf("missing runtime component %q for target %s", tc.wantRT, tc.target)
		}
	}

	// SBOM negatives.
	if err := attest.ValidateSBOM([]byte(`{"bomFormat":"SPDX","specVersion":"2.3"}`)); err == nil {
		t.Fatal("expected non-CycloneDX SBOM to fail")
	}
	var badBOM map[string]any
	if err := json.Unmarshal(rawSBOM1, &badBOM); err != nil {
		t.Fatal(err)
	}
	badBOM["serialNumber"] = "not-a-uuid"
	badBOMRaw, _ := json.Marshal(badBOM)
	if err := attest.ValidateSBOM(badBOMRaw); err == nil {
		t.Fatal("expected bad serialNumber to fail ValidateSBOM")
	}
	t.Logf("SLSA=%d B CycloneDX=%d B deps=%d zero_alloc=%v syscall_free=%v",
		len(rawSLSA1), len(rawSBOM1), len(deps), buildRes.AllZeroAlloc, syscallFree)
}

func TestAttestPackageHygiene(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	forbiddenSubstrings := []string{
		"/" + "home/" + "draco",
		"anti" + "gravity",
		"scratch/" + "bin",
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		raw, err := os.ReadFile(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		for _, bad := range forbiddenSubstrings {
			if strings.Contains(src, bad) {
				t.Fatalf("%s contains forbidden host path fragment %q", ent.Name(), bad)
			}
		}
		if strings.Contains(src, "gotreesitter/"+"grammars") {
			t.Fatalf("%s imports forbidden root gotreesitter grammars catalog", ent.Name())
		}
		if !strings.HasSuffix(ent.Name(), "_test.go") {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, ent.Name(), raw, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", ent.Name(), err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if strings.Contains(impPath, ".") {
					t.Fatalf("production file %s must be stdlib-only, found import %q", ent.Name(), impPath)
				}
			}
		}
	}
}
