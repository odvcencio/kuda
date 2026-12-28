package scene3d

import (
	"debug/elf"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// ResolveFTLC finds the `ftlc` C23 compiler via `$FTLC`, `$PATH`, or `~/.local/bin/ftlc`.
func ResolveFTLC() (string, error) {
	if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env, nil
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("ftlc binary not found in $FTLC, $PATH, or ~/.local/bin/ftlc")
}

type rawFtlcFuncFact struct {
	Name       string        `json:"name"`
	Runtime    bool          `json:"runtime"`
	CodeBytes  int           `json:"code_bytes"`
	FrameBytes int           `json:"frame_bytes"`
	SpillSlots int           `json:"spill_slots"`
	Calls      []any         `json:"calls"`
	Loops      []ir.LoopFact `json:"loops"`
	Allocates  *ir.FactSite  `json:"allocates"`
	Syscall    any           `json:"syscall"`
}

type rawFtlcFactsDoc struct {
	Functions []rawFtlcFuncFact `json:"functions"`
}

// ExtractedAsmKernel holds one verified `ftlc -O3` machine-code leaf function for Plan 9 `.s`.
type ExtractedAsmKernel struct {
	GoStub      string
	CSymbol     string
	ParamNames  []string
	Code        []byte
	DisasmLines []string
	UsesYMM     bool
	HasVZeroUp  bool
	VectorLoops int
}

var goPkgKernelSpecs = []struct {
	GoStub     string
	CSymbol    string
	ParamNames []string
	ArgBytes   int
}{
	{"bvhRefitAsm", "kd_bvh_refit_asm", []string{"nodes", "numInstances"}, 16},
	{"dot3AffineAsm", "kd_dot3_affine_asm", []string{"args"}, 8},
	{"addDot3MinAsm", "kd_add_dot3_min_asm", []string{"args", "minAcc", "isFirst"}, 24},
	{"rig64Asm", "kd_rig_64_asm", []string{"world", "rigSkins", "rigRoot", "rigLocals", "rigIBMs", "parents"}, 48},
	{"skinNormalsAsm", "kd_skin_normals_asm", []string{"args"}, 8},
}

var forbiddenAsmTokenRe = regexp.MustCompile(`\b(r14|r14d|r14w|r14b|rbp|ebp|bp|bpl|rsp|esp|sp|spl|rbx|ebx|r12|r12d|r13|r13d|r15|r15d|call|syscall|rip)\b`)

// ExtractAndRenderGoPkgAsm compiles `c23/gopkg_kernels.c` with `ftlc -std=gnu23 -g -O3 -march=haswell --facts`,
// enforces all 5 Go `NOSPLIT` Plan 9 `.s` ABI safety gates, and returns the exact `kernel_amd64.s` source.
func ExtractAndRenderGoPkgAsm(ftlcPath, cSourcePath string) (string, []ExtractedAsmKernel, error) {
	tmpDir, err := os.MkdirTemp("", "kuda-scene3d-gopkg-*")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmpDir)

	elfPath := filepath.Join(tmpDir, "gopkg_kernels.elf")
	factsPath := filepath.Join(tmpDir, "facts.json")

	cmd := exec.Command(ftlcPath,
		"-std=gnu23", "-g", "-O3", "-march=haswell", "-Wall", "-Wextra",
		"--cache=off",
		"--facts="+factsPath,
		cSourcePath, "-o", elfPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("ftlc compile failed: %w\n%s", err, string(out))
	}

	factsBytes, err := os.ReadFile(factsPath)
	if err != nil {
		return "", nil, err
	}
	var doc rawFtlcFactsDoc
	if err := json.Unmarshal(factsBytes, &doc); err != nil {
		return "", nil, err
	}
	factMap := make(map[string]rawFtlcFuncFact, len(doc.Functions))
	for _, f := range doc.Functions {
		factMap[f.Name] = f
	}

	ef, err := elf.Open(elfPath)
	if err != nil {
		return "", nil, err
	}
	defer ef.Close()

	textSec := ef.Section(".text")
	if textSec == nil {
		return "", nil, fmt.Errorf("missing .text section")
	}
	textData, err := textSec.Data()
	if err != nil {
		return "", nil, err
	}
	syms, err := ef.Symbols()
	if err != nil {
		return "", nil, err
	}
	symMap := make(map[string]elf.Symbol, len(syms))
	for _, s := range syms {
		symMap[s.Name] = s
	}

	sysVRegs := []string{"DI", "SI", "DX", "CX", "R8", "R9"}
	var extracted []ExtractedAsmKernel
	var b strings.Builder

	b.WriteString("// Code generated from c23/gopkg_kernels.c via `ftlc -std=gnu23 -O3 -march=haswell --facts`; DO NOT EDIT.\n")
	b.WriteString("//go:build amd64 && !race && !purego\n\n")
	b.WriteString("#include \"textflag.h\"\n\n")
	b.WriteString("// Verified Go NOSPLIT ABI Safety Gates across all 5 embedded ftlc -O3 leaf kernels:\n")
	b.WriteString("//   1. allocates == null && syscall == null && calls == [] (pure leaf .text)\n")
	b.WriteString("//   2. frame_bytes == 0 && spill_slots == 0 (RSP & Go pcsp invariant)\n")
	b.WriteString("//   3. 0 touches of R14 (Go g), BP, SP, RBX, R12, R13, R15, or RIP-relative .rodata\n")
	b.WriteString("//   4. VZEROUPPER emitted before RET whenever 256-bit YMM AVX2 lanes are used\n\n")

	for _, sp := range goPkgKernelSpecs {
		fact, ok := factMap[sp.CSymbol]
		if !ok {
			return "", nil, fmt.Errorf("missing %s in ftlc facts", sp.CSymbol)
		}
		if fact.Allocates != nil {
			return "", nil, fmt.Errorf("gate 1 failed: %s allocates", sp.CSymbol)
		}
		if fact.Syscall != nil {
			return "", nil, fmt.Errorf("gate 1 failed: %s syscalls", sp.CSymbol)
		}
		if len(fact.Calls) != 0 {
			return "", nil, fmt.Errorf("gate 1 failed: %s calls %v", sp.CSymbol, fact.Calls)
		}
		if fact.FrameBytes != 0 || fact.SpillSlots != 0 {
			return "", nil, fmt.Errorf("gate 2 failed: %s frame_bytes=%d spill_slots=%d", sp.CSymbol, fact.FrameBytes, fact.SpillSlots)
		}

		sym, ok := symMap[sp.CSymbol]
		if !ok {
			return "", nil, fmt.Errorf("missing ELF symbol %s", sp.CSymbol)
		}
		off := int(sym.Value - textSec.Addr)
		if off < 0 || off+fact.CodeBytes > len(textData) {
			return "", nil, fmt.Errorf("symbol %s out of .text bounds", sp.CSymbol)
		}
		code := append([]byte(nil), textData[off:off+fact.CodeBytes]...)
		if len(code) == 0 || code[len(code)-1] != 0xc3 {
			return "", nil, fmt.Errorf("kernel %s does not end in RET (0xc3)", sp.CSymbol)
		}

		disOut, err := exec.Command("objdump", "-d", "-Mintel",
			fmt.Sprintf("--start-address=0x%x", sym.Value),
			fmt.Sprintf("--stop-address=0x%x", sym.Value+uint64(fact.CodeBytes)),
			elfPath,
		).CombinedOutput()
		if err != nil {
			return "", nil, fmt.Errorf("objdump %s: %w\n%s", sp.CSymbol, err, string(disOut))
		}

		var disLines []string
		usesYMM := false
		hasVZeroUp := false
		for _, line := range strings.Split(string(disOut), "\n") {
			trim := strings.TrimSpace(line)
			parts := strings.SplitN(trim, "\t", 3)
			if len(parts) < 3 {
				continue
			}
			inst := strings.TrimSpace(parts[2])
			lower := strings.ToLower(inst)
			if bad := forbiddenAsmTokenRe.FindString(lower); bad != "" {
				return "", nil, fmt.Errorf("gate 3 failed: %s touches forbidden register/token %q in %q", sp.CSymbol, bad, inst)
			}
			if strings.Contains(lower, "ymm") {
				usesYMM = true
			}
			if strings.HasPrefix(lower, "vzeroupper") {
				hasVZeroUp = true
			}
			disLines = append(disLines, inst)
		}
		if usesYMM && !hasVZeroUp {
			return "", nil, fmt.Errorf("gate 4 failed: %s uses YMM without VZEROUPPER", sp.CSymbol)
		}

		vecLoops := 0
		for _, lp := range fact.Loops {
			if lp.Vectorized {
				vecLoops++
			}
		}

		extracted = append(extracted, ExtractedAsmKernel{
			GoStub:      sp.GoStub,
			CSymbol:     sp.CSymbol,
			ParamNames:  sp.ParamNames,
			Code:        code,
			DisasmLines: disLines,
			UsesYMM:     usesYMM,
			HasVZeroUp:  hasVZeroUp,
			VectorLoops: vecLoops,
		})

		fmt.Fprintf(&b, "// %s -> %s (code_bytes=%d, frame_bytes=0, ymm=%v, vzeroupper=%v, vectorized_loops=%d)\n",
			sp.GoStub, sp.CSymbol, len(code), usesYMM, hasVZeroUp, vecLoops)
		fmt.Fprintf(&b, "TEXT ·%s(SB), NOSPLIT, $0-%d\n", sp.GoStub, sp.ArgBytes)
		for i, pName := range sp.ParamNames {
			fmt.Fprintf(&b, "\tMOVQ %s+%d(FP), %s\n", pName, i*8, sysVRegs[i])
		}
		blobSym := sp.CSymbol + "_ftlc"
		fmt.Fprintf(&b, "\tCALL ·%s(SB)\n\tRET\n\n", blobSym)

		fmt.Fprintf(&b, "TEXT ·%s(SB), NOSPLIT|NOFRAME, $0-0\n", blobSym)
		for i := 0; i < len(code); i += 8 {
			end := i + 8
			if end > len(code) {
				end = len(code)
			}
			b.WriteString("\t")
			for j := i; j < end; j++ {
				if j > i {
					b.WriteString("; ")
				}
				fmt.Fprintf(&b, "BYTE $0x%02x", code[j])
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	return b.String(), extracted, nil
}

// CompileNativeC23Receipt compiles `c23/scene_kernels.c` + `c23/native_main.c` via `ftlc -O3 -march=native --facts`
// and merges the optimizer receipt into `ir.BuildReceipt(mod, "bin")`.
func CompileNativeC23Receipt(ftlcPath, c23Dir, outBin string) (*ir.Receipt, *ir.Module, error) {
	mod, err := BuildIRModule()
	if err != nil {
		return nil, nil, err
	}

	tmpDir, err := os.MkdirTemp("", "kuda-scene3d-c23-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmpDir)

	factsPath := filepath.Join(tmpDir, "scene_facts.json")
	if outBin == "" {
		outBin = filepath.Join(tmpDir, "scene_bench_native")
	}

	cmd := exec.Command(ftlcPath,
		"-std=gnu23", "-O3", "-march=native", "-Wall", "-Wextra",
		"--cache=off",
		"--facts="+factsPath,
		filepath.Join(c23Dir, "scene_kernels.c"),
		filepath.Join(c23Dir, "native_main.c"),
		"-o", outBin,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, nil, fmt.Errorf("ftlc scene_kernels compile failed: %w\n%s", err, string(out))
	}

	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		return nil, nil, err
	}
	allFacts, err := ir.ParseFtlcFacts(factsRaw)
	if err != nil {
		return nil, nil, err
	}

	// Filter out internal __ftl_* runtime startup stubs when merging onto user kernel receipt
	var userFacts []ir.FtlcFact
	for _, f := range allFacts {
		if !strings.HasPrefix(f.Name, "__ftl_") && f.Name != "main" && f.Name != "cmp_double" && f.Name != "write_frame_snapshot" {
			userFacts = append(userFacts, f)
		}
	}

	receipt := ir.BuildReceipt(mod, "bin")
	receipt.MergeFtlcFacts(userFacts)
	return receipt, mod, nil
}
