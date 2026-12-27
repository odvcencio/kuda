package attest_test

import (
	"bytes"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
)

func buildCrossSample(t *testing.T, goos, goarch string) []byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/attprobe\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "probe")
	if goos == "windows" {
		outPath += ".exe"
	}
	// This synthetic module has no repository. Never stamp an unrelated
	// ancestor of the system temp directory onto the cross-audit fixture.
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", outPath, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cross-build %s/%s failed: %v\n%s", goos, goarch, err, string(out))
	}
	bin, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestMultiPlatformRealBinariesAndAutoAudit(t *testing.T) {
	// 1. Real cross-compiled linux/arm64 ELF64.
	armELF := buildCrossSample(t, "linux", "arm64")
	aELF, err := attest.AuditBinaryAuto(armELF)
	if err != nil || !aELF.OK {
		t.Fatalf("AuditBinaryAuto(linux/arm64) failed: ok=%v err=%v findings=%+v", aELF != nil && aELF.OK, err, aELF)
	}
	if aELF.Kind != "elf64" || aELF.Summary["machine"] != "EM_AARCH64" || aELF.Summary["dt_needed_count"] != 0 {
		t.Fatalf("unexpected linux/arm64 ELF summary: %+v", aELF.Summary)
	}
	t.Logf("linux/arm64 ELF64 OK: %+v", aELF.Summary)

	// 2. Real cross-compiled darwin/arm64 and darwin/amd64 Mach-O 64.
	for _, arch := range []string{"arm64", "amd64"} {
		bin := buildCrossSample(t, "darwin", arch)
		a, err := attest.AuditBinaryAuto(bin)
		if err != nil || !a.OK {
			t.Fatalf("AuditBinaryAuto(darwin/%s) failed: err=%v audit=%+v", arch, err, a)
		}
		if a.Kind != "macho64" {
			t.Fatalf("expected macho64 for darwin/%s, got %q", arch, a.Kind)
		}
		t.Logf("darwin/%s Mach-O 64 OK: %+v", arch, a.Summary)
	}

	// 3. Real cross-compiled windows/amd64 and windows/arm64 PE32+.
	for _, tc := range []struct {
		arch string
		want string
	}{
		{"amd64", "IMAGE_FILE_MACHINE_AMD64"},
		{"arm64", "IMAGE_FILE_MACHINE_ARM64"},
	} {
		bin := buildCrossSample(t, "windows", tc.arch)
		a, err := attest.AuditBinaryAuto(bin)
		if err != nil || !a.OK {
			t.Fatalf("AuditBinaryAuto(windows/%s) failed: err=%v audit=%+v", tc.arch, err, a)
		}
		if a.Kind != "pe32+" || a.Summary["machine"] != tc.want || a.Summary["nx_compat"] != true || a.Summary["dynamic_base"] != true {
			t.Fatalf("unexpected windows/%s PE32+ summary: %+v", tc.arch, a.Summary)
		}
		t.Logf("windows/%s PE32+ OK: %+v", tc.arch, a.Summary)
	}

	// 4. Real cross-compiled wasip1/wasm detected cleanly by AuditBinaryAuto.
	wasmBin := buildCrossSample(t, "wasip1", "wasm")
	if _, err := attest.AuditBinaryAuto(wasmBin); err != nil {
		t.Fatalf("AuditBinaryAuto(wasip1/wasm) returned unexpected parse error: %v", err)
	}
}

func TestMultiPlatformNegatives(t *testing.T) {
	// Empty & unrecognized.
	if _, err := attest.AuditMachO(nil); err == nil {
		t.Fatal("expected error on empty Mach-O")
	}
	if _, err := attest.AuditPE(nil); err == nil {
		t.Fatal("expected error on empty PE")
	}
	if _, err := attest.AuditBinaryAuto(nil); err == nil {
		t.Fatal("expected error on empty binary")
	}
	if _, err := attest.AuditBinaryAuto([]byte("NOPE!")); err == nil {
		t.Fatal("expected error on unrecognized binary format")
	}

	// Synthetic Mach-O 64 with non-system external dylib (@rpath/libevil.dylib).
	machoBin := makeSyntheticMachO64WithDylib("@rpath/libevil.dylib")
	ma, err := attest.AuditMachO(machoBin)
	if err != nil {
		t.Fatalf("AuditMachO(synthetic): %v", err)
	}
	if !ma.OK {
		t.Fatalf("expected external dylib to be warning (OK=true), got %+v", ma.Findings)
	}
	assertHasCheck(t, ma, "macho-external-dylib")

	// Synthetic Mach-O 64 wrong type (TypeDylib instead of TypeExec).
	badMacho := makeSyntheticMachO64WithDylib("/usr/lib/libSystem.B.dylib")
	binary.LittleEndian.PutUint32(badMacho[12:16], uint32(macho.TypeDylib))
	bma, err := attest.AuditMachO(badMacho)
	if err != nil || bma.OK {
		t.Fatalf("expected non-exec Mach-O to fail, got err=%v audit=%+v", err, bma)
	}
	assertHasCheck(t, bma, "macho-type")

	// Synthetic PE32+ missing NX_COMPAT and DYNAMIC_BASE.
	badPE := makeSyntheticPE64(pe.IMAGE_FILE_MACHINE_AMD64, 0x0000)
	pa, err := attest.AuditPE(badPE)
	if err != nil || pa.OK {
		t.Fatalf("expected unhardened PE32+ to fail, got err=%v audit=%+v", err, pa)
	}
	assertHasCheck(t, pa, "pe-nx-compat")
	assertHasCheck(t, pa, "pe-dynamic-base")
}

func TestBuildEvidencePlatformAndToolchain(t *testing.T) {
	ev := attest.BuildEvidence{
		ArtifactName:    "app-darwin-arm64",
		ArtifactBytes:   []byte("fake-binary-bytes"),
		Target:          "portable",
		Platform:        "darwin/arm64",
		Toolchain:       "portable-go",
		CompilerVersion: "0.4.0",
		Sources:         []attest.SourceFile{{Path: "src/main.kd", Content: []byte("pkg main\n")}},
	}
	stmt1, rawSLSA1, err := attest.GenerateProvenance(ev)
	if err != nil {
		t.Fatalf("GenerateProvenance: %v", err)
	}
	_, rawSLSA2, err := attest.GenerateProvenance(ev)
	if err != nil {
		t.Fatalf("GenerateProvenance 2: %v", err)
	}
	if !bytes.Equal(rawSLSA1, rawSLSA2) {
		t.Fatal("SLSA with Platform/Toolchain not deterministic")
	}
	if stmt1.Predicate.BuildDefinition.Kuda.Platform != "darwin/arm64" ||
		stmt1.Predicate.BuildDefinition.Kuda.Toolchain != "portable-go" {
		t.Fatalf("unexpected Kuda extension: %+v", stmt1.Predicate.BuildDefinition.Kuda)
	}
	if stmt1.Predicate.BuildDefinition.ExternalParameters["platform"] != "darwin/arm64" ||
		stmt1.Predicate.BuildDefinition.ExternalParameters["toolchain"] != "portable-go" {
		t.Fatalf("unexpected externalParameters: %+v", stmt1.Predicate.BuildDefinition.ExternalParameters)
	}

	bom, rawSBOM, err := attest.GenerateSBOM(ev)
	if err != nil {
		t.Fatalf("GenerateSBOM: %v", err)
	}
	if err := attest.ValidateSBOM(rawSBOM); err != nil {
		t.Fatalf("ValidateSBOM: %v", err)
	}
	props := make(map[string]string)
	for _, p := range bom.Metadata.Component.Properties {
		props[p.Name] = p.Value
	}
	if props["kuda:platform"] != "darwin/arm64" || props["kuda:toolchain"] != "portable-go" {
		t.Fatalf("missing platform/toolchain properties in SBOM: %+v", props)
	}

	// Verify empty Platform/Toolchain are omitted cleanly for backwards compatibility.
	evEmpty := ev
	evEmpty.Platform = ""
	evEmpty.Toolchain = ""
	_, rawEmpty, err := attest.GenerateProvenance(evEmpty)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(rawEmpty, &m); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawEmpty), `"platform"`) || strings.Contains(string(rawEmpty), `"toolchain"`) {
		t.Fatalf("expected empty platform/toolchain to be omitted:\n%s", rawEmpty)
	}
}

func makeSyntheticMachO64WithDylib(name string) []byte {
	// mach_header_64 (32 B) + LC_LOAD_DYLIB (24 B + padded name)
	nameBytes := append([]byte(name), 0)
	cmdSize := uint32((24 + len(nameBytes) + 7) &^ 7)
	buf := make([]byte, 32+cmdSize)
	binary.LittleEndian.PutUint32(buf[0:4], macho.Magic64)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(macho.CpuArm64))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(macho.TypeExec))
	binary.LittleEndian.PutUint32(buf[16:20], 1)       // ncmds
	binary.LittleEndian.PutUint32(buf[20:24], cmdSize) // sizeofcmds

	cmd := buf[32:]
	binary.LittleEndian.PutUint32(cmd[0:4], uint32(macho.LoadCmdDylib))
	binary.LittleEndian.PutUint32(cmd[4:8], cmdSize)
	binary.LittleEndian.PutUint32(cmd[8:12], 24) // name offset
	copy(cmd[24:], nameBytes)
	return buf
}

func makeSyntheticPE64(machine, dllChars uint16) []byte {
	// Minimal DOS header (64 B) -> PE sig at 0x40 (4 B) -> FileHeader (20 B) -> OptionalHeader64 (240 B)
	buf := make([]byte, 64+4+20+240)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], 64)
	copy(buf[64:68], []byte{'P', 'E', 0, 0})
	fh := buf[68:88]
	binary.LittleEndian.PutUint16(fh[0:2], machine)
	binary.LittleEndian.PutUint16(fh[2:4], 0)     // NumberOfSections
	binary.LittleEndian.PutUint16(fh[16:18], 240) // SizeOfOptionalHeader
	oh := buf[88:328]
	binary.LittleEndian.PutUint16(oh[0:2], 0x20b) // PE32+ magic
	binary.LittleEndian.PutUint16(oh[70:72], dllChars)
	binary.LittleEndian.PutUint32(oh[108:112], 16) // NumberOfRvaAndSizes matches 128B data-dir tail
	return buf
}
