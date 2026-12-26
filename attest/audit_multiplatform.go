package attest

import (
	"bytes"
	"debug/macho"
	"debug/pe"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	peImageFileMachineARM64 uint16 = 0xaa64
	peDllCharDynamicBase    uint16 = 0x0040
	peDllCharNXCompat       uint16 = 0x0100
)

// AuditMachO parses a Mach-O 64-bit executable via debug/macho and verifies:
//   - Magic64 (64-bit Mach-O)
//   - CPU is CpuArm64 or CpuAmd64
//   - Type is TypeExec
//   - external dylibs outside /usr/lib/ and /System/Library/ are flagged as warnings
func AuditMachO(bin []byte) (*ArtifactAudit, error) {
	if len(bin) == 0 {
		return nil, errors.New("attest: empty Mach-O input")
	}
	mf, err := macho.NewFile(bytes.NewReader(bin))
	if err != nil {
		return nil, fmt.Errorf("attest: parse Mach-O: %w", err)
	}
	defer mf.Close()

	dylibs, err := mf.ImportedLibraries()
	if err != nil {
		return nil, fmt.Errorf("attest: read Mach-O dylibs: %w", err)
	}
	sort.Strings(dylibs)

	a := &ArtifactAudit{
		Kind: "macho64",
		Summary: map[string]any{
			"size_bytes":    len(bin),
			"magic":         fmt.Sprintf("0x%x", mf.Magic),
			"cpu":           mf.Cpu.String(),
			"macho_type":    mf.Type.String(),
			"section_count": len(mf.Sections),
			"dylib_count":   len(dylibs),
		},
	}
	if len(dylibs) > 0 {
		a.Summary["dylibs"] = dylibs
	}

	if mf.Magic != macho.Magic64 {
		a.addFinding("macho-class", SeverityError, "", fmt.Sprintf("expected Mach-O Magic64 (0x%x), got 0x%x", macho.Magic64, mf.Magic))
	}
	if mf.Cpu != macho.CpuArm64 && mf.Cpu != macho.CpuAmd64 {
		a.addFinding("macho-cpu", SeverityError, "", fmt.Sprintf("unsupported Mach-O CPU %s (want CpuArm64 or CpuAmd64)", mf.Cpu))
	}
	if mf.Type != macho.TypeExec {
		a.addFinding("macho-type", SeverityError, "", fmt.Sprintf("expected Mach-O TypeExec, got %s", mf.Type))
	}

	for _, lib := range dylibs {
		if !strings.HasPrefix(lib, "/usr/lib/") && !strings.HasPrefix(lib, "/System/Library/") {
			a.addFinding("macho-external-dylib", SeverityWarning, "LC_LOAD_DYLIB",
				fmt.Sprintf("non-system external dylib dependency %q", lib))
		}
	}

	return a.finalize(), nil
}

// AuditPE parses a Windows PE32+ executable via debug/pe and verifies:
//   - OptionalHeader64 (PE32+)
//   - Machine is IMAGE_FILE_MACHINE_AMD64 (0x8664) or IMAGE_FILE_MACHINE_ARM64 (0xaa64)
//   - NX_COMPAT (0x0100) and DYNAMIC_BASE (0x0040) hardening flags are enabled
func AuditPE(bin []byte) (*ArtifactAudit, error) {
	if len(bin) == 0 {
		return nil, errors.New("attest: empty PE input")
	}
	pf, err := pe.NewFile(bytes.NewReader(bin))
	if err != nil {
		return nil, fmt.Errorf("attest: parse PE: %w", err)
	}
	defer pf.Close()

	machineName := fmt.Sprintf("0x%04x", pf.Machine)
	switch pf.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		machineName = "IMAGE_FILE_MACHINE_AMD64"
	case peImageFileMachineARM64:
		machineName = "IMAGE_FILE_MACHINE_ARM64"
	}

	a := &ArtifactAudit{
		Kind: "pe32+",
		Summary: map[string]any{
			"size_bytes":    len(bin),
			"machine":       machineName,
			"section_count": len(pf.Sections),
		},
	}

	if pf.Machine != pe.IMAGE_FILE_MACHINE_AMD64 && pf.Machine != peImageFileMachineARM64 {
		a.addFinding("pe-machine", SeverityError, "", fmt.Sprintf("unsupported PE machine %s (want AMD64 or ARM64)", machineName))
	}

	opt64, ok := pf.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || opt64 == nil {
		a.addFinding("pe-format", SeverityError, "", "expected PE32+ OptionalHeader64")
		a.Summary["nx_compat"] = false
		a.Summary["dynamic_base"] = false
		return a.finalize(), nil
	}

	dllChar := opt64.DllCharacteristics
	nxCompat := dllChar&peDllCharNXCompat != 0
	dynBase := dllChar&peDllCharDynamicBase != 0
	a.Summary["format"] = "PE32+"
	a.Summary["dll_characteristics"] = fmt.Sprintf("0x%04x", dllChar)
	a.Summary["nx_compat"] = nxCompat
	a.Summary["dynamic_base"] = dynBase

	if !nxCompat {
		a.addFinding("pe-nx-compat", SeverityError, "OptionalHeader64.DllCharacteristics",
			fmt.Sprintf("missing NX_COMPAT (0x%04x) DEP flag (DllCharacteristics=0x%04x)", peDllCharNXCompat, dllChar))
	}
	if !dynBase {
		a.addFinding("pe-dynamic-base", SeverityError, "OptionalHeader64.DllCharacteristics",
			fmt.Sprintf("missing DYNAMIC_BASE (0x%04x) ASLR flag (DllCharacteristics=0x%04x)", peDllCharDynamicBase, dllChar))
	}

	return a.finalize(), nil
}

// AuditBinaryAuto sniffs bin's executable container magic (ELF, Mach-O 64, PE,
// or WebAssembly) and dispatches to the corresponding auditor.
func AuditBinaryAuto(bin []byte) (*ArtifactAudit, error) {
	if len(bin) == 0 {
		return nil, errors.New("attest: empty binary input")
	}
	if len(bin) >= 4 && bytes.Equal(bin[:4], []byte{0x7f, 'E', 'L', 'F'}) {
		return AuditELF(bin)
	}
	if len(bin) >= 4 && (bytes.Equal(bin[:4], []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.Equal(bin[:4], []byte{0xfe, 0xed, 0xfa, 0xcf})) {
		return AuditMachO(bin)
	}
	if len(bin) >= 2 && bin[0] == 'M' && bin[1] == 'Z' {
		return AuditPE(bin)
	}
	if len(bin) >= 4 && bytes.Equal(bin[:4], []byte{0x00, 'a', 's', 'm'}) {
		return AuditWASM(bin, nil)
	}
	return nil, errors.New("attest: unrecognized binary format (expected ELF, Mach-O 64, PE, or WASM)")
}
