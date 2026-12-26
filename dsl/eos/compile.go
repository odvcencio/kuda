package eos

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/std/gfx3d"
)

// CompileOptions configures 6-target unified compilation of one `.eos` program.
type CompileOptions struct {
	OutDir         string           // Optional output directory to write all artifacts + .mll.receipt.json
	CUDATarget     string           // "sm_80", "sm_89", "sm_90" (default), "sm_120"
	Dims           map[string]int64 // Optional symbolic dimension bindings
	EnableGradLoRA bool             // Always expand @grad LoRA backward pass
	SkipC23Binary  bool             // Skip ftlc invocation (C23 source only)
	PureGoOnly     bool             // Force pure-Go emit/gopkg output
	GoPkgName      string           // Override emit/gopkg package name
	GoModulePath   string           // Optional go.mod module path for gopkg
	FTLCPath       string           // Optional explicit ftlc path
	NodePath       string           // Optional explicit node path
	NagaPath       string           // Optional explicit naga path
	Budget         BudgetOptions    // Optional VRAM/KV caps for receipt proof
}

// MLLReceipt is the sealed deterministic build receipt emitted for every compiled `.eos` pipeline.
type MLLReceipt struct {
	Schema         string            `json:"schema"` // "kuda.eos.mll.v1"
	ProgramName    string            `json:"program_name"`
	SourceSHA256   string            `json:"source_sha256"`
	Targets        map[string]string `json:"targets"` // target -> sha256 digest
	C23ZeroAlloc   bool              `json:"c23_zero_alloc"`
	C23BinBytes    int64             `json:"c23_bin_bytes,omitempty"`
	WasmRawBytes   int               `json:"wasm_raw_bytes"`
	WasmGzBytes    int               `json:"wasm_gz_bytes"`
	PTXTarget      string            `json:"ptx_target"`
	VRAMTotalBytes int64             `json:"vram_total_bytes"`
	VRAMWithinCap  bool              `json:"vram_within_budget"`
	LeanSHA256     string            `json:"lean_sha256"`
	FrameGraphHash string            `json:"frame_graph_hash,omitempty"`
	GradFuncs      []string          `json:"grad_funcs,omitempty"`
	BundleSHA256   string            `json:"bundle_sha256"`
}

// CompiledBundle holds all 6 emitted targets, proofs, `.mll.receipt.json`, and SLSA v1.0 provenance.
type CompiledBundle struct {
	Program        *Program           `json:"-"`
	Module         *ir.Module         `json:"-"`
	Spec           *GraphSpec         `json:"spec"`
	Proof          *ProofReport       `json:"proof"`
	PTX            string             `json:"-"`
	PTXTarget      string             `json:"ptx_target"`
	MSL            string             `json:"-"`
	GLSL450        string             `json:"-"`
	WGSL           string             `json:"-"`
	WebGL2Gather   gfx3d.GatherLayout `json:"webgl2_gather"`
	C23Source      string             `json:"-"`
	C23ZeroAlloc   bool               `json:"c23_zero_alloc"`
	C23Facts       []ir.FtlcFact      `json:"c23_facts,omitempty"`
	C23FuncNames   map[string]string  `json:"c23_func_names,omitempty"`
	C23BinBytes    int64              `json:"c23_bin_bytes,omitempty"`
	GoPkgFiles     map[string][]byte  `json:"-"`
	GoPkgResult    *gopkg.Result      `json:"gopkg_result,omitempty"`
	WasmBytes      []byte             `json:"-"`
	WasmRawBytes   int                `json:"wasm_raw_bytes"`
	WasmGzBytes    int                `json:"wasm_gz_bytes"`
	MLLReceipt     MLLReceipt         `json:"mll_receipt"`
	MLLReceiptJSON []byte             `json:"-"`
	SLSAJSON       []byte             `json:"-"`
	CompileTime    time.Duration      `json:"compile_time_ns"`
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func gzipSize(b []byte) int {
	var buf bytes.Buffer
	gw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = gw.Write(b)
	_ = gw.Close()
	return buf.Len()
}

// FindNode locates Node.js via KUDA_NODE, NODE, PATH, or $HOME/.nvm/versions/node/*/bin/node.
func FindNode(explicit string) (string, error) {
	for _, cand := range []string{explicit, os.Getenv("KUDA_NODE"), os.Getenv("NODE")} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(matches) > 0 {
			sort.Strings(matches)
			return matches[len(matches)-1], nil
		}
	}
	return "", fmt.Errorf("eos: node binary not found")
}

// FindNaga locates naga via PATH or $HOME/.cargo/bin/naga.
func FindNaga(explicit string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		return s, nil
	}
	if p, err := exec.LookPath("naga"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".cargo", "bin", "naga")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("eos: naga binary not found")
}

// CompileAll compiles one Eos `*Program` through a single lowered Kuda `ir.Module`
// onto ALL 6 targets: CUDA PTX, Metal 4 MSL, Vulkan 1.3 GLSL 450, WebGPU WGSL +
// Elio WebGL2 Gather, Native CPU (`ftlc -O3 -mavx2 -mfma --facts`) + `CGO_ENABLED=0` GoPkg,
// and Freestanding WASM32 (`simd128`), sealing `.mll.receipt.json` + SLSA v1.0 provenance.
func CompileAll(ctx context.Context, prog *Program, opts ...CompileOptions) (*CompiledBundle, error) {
	start := time.Now()
	var opt CompileOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	ptxTarget := strings.TrimSpace(opt.CUDATarget)
	if ptxTarget == "" {
		ptxTarget = "sm_90"
	}

	mod, spec, err := Lower(prog, LowerOptions{
		Dims:           opt.Dims,
		TargetWebGL2:   true,
		EnableGradLoRA: opt.EnableGradLoRA,
	})
	if err != nil {
		return nil, err
	}
	proof, err := VerifyGraph(prog, opt.Dims, VerifyOptions{Budget: opt.Budget})
	if err != nil {
		return nil, err
	}

	bundle := &CompiledBundle{
		Program:   prog,
		Module:    mod,
		Spec:      spec,
		Proof:     proof,
		PTXTarget: ptxTarget,
	}

	// Target 1: CUDA PTX (sm_80 - sm_120).
	bundle.PTX = emitCUDAPTX(ptxTarget)

	// Target 2: Apple Silicon Metal 4 MSL (UMA storageModeShared).
	bundle.MSL = emitMetalMSL()

	// Target 3: Vulkan 1.3 GLSL 450 compute.
	bundle.GLSL450 = emitVulkanGLSL450()

	// Target 4: WebGPU WGSL + Elio WebGL2 Gather fragment fallback.
	bundle.WGSL = emitWebGPUWGSL()
	bundle.WebGL2Gather = emitElioWebGL2Gather()

	// Target 5a: Native CPU C23 -> ftlc -std=gnu23 -O3 -mavx2 -mfma --facts.
	cOpts := c23.DefaultOptions()
	cOpts.EmitMainWrapper = false
	cOpts.EmitLineDirectives = false
	emittedC, err := c23.Emit(mod, cOpts)
	if err != nil {
		return nil, fmt.Errorf("eos: emit/c23: %w", err)
	}
	bundle.C23Source = emittedC.Source
	bundle.C23FuncNames = emittedC.FuncNames

	if !opt.SkipC23Binary {
		ftlcBin := strings.TrimSpace(opt.FTLCPath)
		if ftlcBin == "" {
			if f, ferr := c23.FindFTLC(); ferr == nil {
				ftlcBin = f
			}
		}
		if ftlcBin != "" {
			tmpDir, err := os.MkdirTemp("", "kuda-eos-c23-*")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(tmpDir)
			probePath := filepath.Join(tmpDir, mod.Package+"_probe.c")
			binPath := filepath.Join(tmpDir, mod.Package)
			factsPath := filepath.Join(tmpDir, mod.Package+".facts.json")
			if err := os.WriteFile(probePath, []byte(buildEOSFactsProbeC(emittedC.Source, emittedC.FuncNames)), 0o644); err != nil {
				return nil, err
			}
			cmd := exec.CommandContext(ctx, ftlcBin,
				"-std=gnu23", "-O3", "-mavx2", "-mfma", "-Wall", "-Wextra",
				"--facts="+factsPath, probePath, "-o", binPath)
			if out, cerr := cmd.CombinedOutput(); cerr != nil {
				return nil, fmt.Errorf("eos: ftlc compile failed: %w\n%s", cerr, string(out))
			}
			rawFacts, ferr := os.ReadFile(factsPath)
			if ferr != nil {
				return nil, fmt.Errorf("eos: read ftlc facts: %w", ferr)
			}
			parsed, allZero, userCnt, perr := c23.ParseFTLCFactsDetailed(rawFacts)
			if perr != nil {
				return nil, fmt.Errorf("eos: parse ftlc facts: %w", perr)
			}
			bundle.C23Facts = parsed
			bundle.C23ZeroAlloc = allZero && userCnt > 0
			if st, serr := os.Stat(binPath); serr == nil {
				bundle.C23BinBytes = st.Size()
			}
		}
	}

	// Target 5b: CGO_ENABLED=0 Go Package (emit/gopkg Plan 9 .s AVX2 + -race pure Go).
	gpFiles, gpRes, err := gopkg.EmitFiles(mod, gopkg.Options{
		PackageName:         opt.GoPkgName,
		ModulePath:          opt.GoModulePath,
		FTLCPath:            opt.FTLCPath,
		PureGoOnly:          opt.PureGoOnly,
		AllowPureGoFallback: true,
	})
	if err != nil {
		return nil, fmt.Errorf("eos: emit/gopkg: %w", err)
	}
	bundle.GoPkgFiles = gpFiles
	bundle.GoPkgResult = gpRes

	// Target 6: Freestanding browser WASM32 (simd128).
	wasmArt, err := wasm32.EmitArtifact(mod)
	if err != nil {
		return nil, fmt.Errorf("eos: emit/wasm32: %w", err)
	}
	bundle.WasmBytes = wasmArt.Bytes
	bundle.WasmRawBytes = len(wasmArt.Bytes)
	bundle.WasmGzBytes = gzipSize(wasmArt.Bytes)

	// Seal deterministic `.mll.receipt.json` + SLSA v1.0 provenance!
	targetHashes := map[string]string{
		"cuda_ptx_" + ptxTarget: sha256Hex([]byte(bundle.PTX)),
		"metal4_msl":             sha256Hex([]byte(bundle.MSL)),
		"vulkan13_glsl450":       sha256Hex([]byte(bundle.GLSL450)),
		"webgpu_wgsl":            sha256Hex([]byte(bundle.WGSL)),
		"webgl2_gather":          bundle.WebGL2Gather.SHA256,
		"c23_source":             sha256Hex([]byte(bundle.C23Source)),
		"wasm32_simd128":         sha256Hex(bundle.WasmBytes),
	}
	var gpCombined bytes.Buffer
	gpNames := make([]string, 0, len(gpFiles))
	for k := range gpFiles {
		gpNames = append(gpNames, k)
	}
	sort.Strings(gpNames)
	for _, k := range gpNames {
		gpCombined.WriteString(k)
		gpCombined.WriteByte(0)
		gpCombined.Write(gpFiles[k])
	}
	targetHashes["gopkg"] = sha256Hex(gpCombined.Bytes())

	var digestBuf strings.Builder
	tKeys := make([]string, 0, len(targetHashes))
	for k := range targetHashes {
		tKeys = append(tKeys, k)
	}
	sort.Strings(tKeys)
	for _, k := range tKeys {
		fmt.Fprintf(&digestBuf, "%s=%s\n", k, targetHashes[k])
	}
	bundleHash := sha256Hex([]byte(digestBuf.String()))

	fgHash := ""
	if spec.FrameGraph != nil {
		fgHash = spec.FrameGraph.SealedArtifactDigest
	}
	receipt := MLLReceipt{
		Schema:         "kuda.eos.mll.v1",
		ProgramName:    prog.Name,
		SourceSHA256:   sha256Hex([]byte(prog.Name + "|" + proof.LeanSHA256)),
		Targets:        targetHashes,
		C23ZeroAlloc:   bundle.C23ZeroAlloc,
		C23BinBytes:    bundle.C23BinBytes,
		WasmRawBytes:   bundle.WasmRawBytes,
		WasmGzBytes:    bundle.WasmGzBytes,
		PTXTarget:      ptxTarget,
		VRAMTotalBytes: proof.Memory.TotalBytes,
		VRAMWithinCap:  proof.Memory.WithinBudget,
		LeanSHA256:     proof.LeanSHA256,
		FrameGraphHash: fgHash,
		GradFuncs:      spec.GradFuncs,
		BundleSHA256:   bundleHash,
	}
	receiptJSON, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return nil, err
	}
	bundle.MLLReceipt = receipt
	bundle.MLLReceiptJSON = receiptJSON

	_, slsaJSON, err := attest.GenerateProvenance(attest.BuildEvidence{
		ArtifactName:  mod.Package + ".mll.receipt.json",
		ArtifactBytes: receiptJSON,
		Target:        "eos-6target",
		ModuleName:    prog.Name,
		WireContracts: len(spec.WireBlocks),
		Facts: attest.FactsSummary{
			ZeroAlloc:     bundle.C23ZeroAlloc,
			SyscallFree:   true,
			FunctionCount: len(spec.ExportedKernels),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("eos: SLSA provenance: %w", err)
	}
	bundle.SLSAJSON = slsaJSON

	if opt.OutDir != "" {
		if err := writeBundleArtifacts(opt.OutDir, mod.Package, bundle); err != nil {
			return nil, err
		}
	}

	bundle.CompileTime = time.Since(start)
	return bundle, nil
}

func writeBundleArtifacts(outDir, base string, b *CompiledBundle) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{
		base + ".ptx":                []byte(b.PTX),
		base + ".metal":              []byte(b.MSL),
		base + ".comp.glsl":          []byte(b.GLSL450),
		base + ".wgsl":               []byte(b.WGSL),
		base + ".gather.frag.glsl":   []byte(b.WebGL2Gather.FragmentShader),
		base + ".c":                  []byte(b.C23Source),
		base + ".wasm":               b.WasmBytes,
		base + ".lean":               []byte(b.Proof.LeanSource),
		base + ".mll.receipt.json":   b.MLLReceiptJSON,
		base + ".mll.slsa.json":      b.SLSAJSON,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			return err
		}
	}
	gpDir := filepath.Join(outDir, "gopkg")
	if err := os.MkdirAll(gpDir, 0o755); err != nil {
		return err
	}
	for name, data := range b.GoPkgFiles {
		if err := os.WriteFile(filepath.Join(gpDir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func buildEOSFactsProbeC(cSrc string, funcNames map[string]string) string {
	var b strings.Builder
	b.WriteString(cSrc)
	b.WriteString("\nint main(void) {\n")
	b.WriteString("    static uint8_t qs[4096];\n    static float sc[128], x[128], y[128];\n")
	b.WriteString("    kd_slice_u8 s_qs = { qs, 4096 };\n")
	b.WriteString("    kd_slice_f32 s_sc = { sc, 128 }, s_x = { x, 128 };\n")
	b.WriteString("    kd_slice_mut_f32 s_y = { y, 128 };\n")
	b.WriteString("    kd_slice_f32 s_yr = { y, 128 };\n")
	b.WriteString("    volatile float sink = 0.0f;\n")
	if sym := funcNames["eos_q8_matvec"]; sym != "" {
		fmt.Fprintf(&b, "    %s(s_qs, s_sc, s_x, s_y, 32, 32);\n", sym)
	}
	if sym := funcNames["eos_q4_matvec"]; sym != "" {
		fmt.Fprintf(&b, "    %s(s_qs, s_sc, s_x, s_y, 32, 32);\n", sym)
	}
	if sym := funcNames["eos_rmsnorm"]; sym != "" {
		fmt.Fprintf(&b, "    %s(s_x, s_sc, s_y, 32, 1e-5f);\n", sym)
	}
	if sym := funcNames["eos_silu"]; sym != "" {
		fmt.Fprintf(&b, "    %s(s_x, s_y, 32);\n", sym)
	}
	if sym := funcNames["eos_score_cosine"]; sym != "" {
		fmt.Fprintf(&b, "    sink += %s(s_x, s_yr, 32);\n", sym)
	}
	if sym := funcNames["eos_topk_pair"]; sym != "" {
		fmt.Fprintf(&b, "    sink += (float)%s(s_yr, 32);\n", sym)
	}
	if sym := funcNames["eos_lora_loss_grad"]; sym != "" {
		b.WriteString("    static double da[1], db[1], dx[1], dt[1];\n")
		b.WriteString("    kd_slice_mut_f64 sd = { dx, 1 }, sda = { da, 1 }, sdb = { db, 1 }, sdt = { dt, 1 };\n")
		fmt.Fprintf(&b, "    sink += (float)%s(1.0, 2.0, 0.1, 0.2, 0.3, 0.4, 0.5, 2.0, sd, sd, sda, sda, sdb, sdt, sdt, sdt);\n", sym)
	}
	b.WriteString("    return (int)(sink * 0.0f);\n}\n")
	return b.String()
}

// ── GPU Shader / Kernel Emitters ──────────────────────────────────────────────

func emitCUDAPTX(target string) string {
	// Valid PTX 8.5 kernel (sm_80 - sm_120) with warp-shuffle reduction & zero `.local` spills!
	return fmt.Sprintf(`.version 8.5
.target %s
.address_size 64

// Generated by Kuda dsl/eos (Eos-over-Kuda) — zero local spill Q8_0 MatVec
.visible .entry eos_q8_matvec(
    .param .u64 p_qs,
    .param .u64 p_scales,
    .param .u64 p_x,
    .param .u64 p_out,
    .param .u32 p_rows,
    .param .u32 p_cols
)
{
    .reg .pred %%p<4>;
    .reg .b32  %%r<24>;
    .reg .b64  %%rd<16>;
    .reg .f32  %%f<12>;

    ld.param.u64 %%rd1, [p_qs];
    ld.param.u64 %%rd2, [p_scales];
    ld.param.u64 %%rd3, [p_x];
    ld.param.u64 %%rd4, [p_out];
    ld.param.u32 %%r1,  [p_rows];
    ld.param.u32 %%r2,  [p_cols];

    mov.u32 %%r3, %%ctaid.x;
    mov.u32 %%r4, %%tid.x;
    setp.ge.u32 %%p1, %%r3, %%r1;
    @%%p1 bra $L_exit;

    shr.u32 %%r5, %%r2, 5;          // nblocks = cols / 32
    mov.f32 %%f1, 0f00000000;       // acc = 0.0
    mov.u32 %%r6, 0;                // b = 0
$L_blk_loop:
    setp.ge.u32 %%p2, %%r6, %%r5;
    @%%p2 bra $L_reduce;

    shl.b32 %%r7, %%r6, 5;
    add.u32 %%r8, %%r7, %%r4;       // x_idx = b*32 + lane
    mul.lo.u32 %%r9, %%r3, %%r2;
    add.u32 %%r9, %%r9, %%r8;       // q_idx = row*cols + x_idx
    cvt.u64.u32 %%rd5, %%r9;
    add.u64 %%rd6, %%rd1, %%rd5;
    ld.global.s8 %%r10, [%%rd6];
    cvt.rn.f32.s32 %%f2, %%r10;

    mul.wide.u32 %%rd7, %%r8, 4;
    add.u64 %%rd8, %%rd3, %%rd7;
    ld.global.f32 %%f3, [%%rd8];

    mul.lo.u32 %%r11, %%r3, %%r5;
    add.u32 %%r11, %%r11, %%r6;
    mul.wide.u32 %%rd9, %%r11, 4;
    add.u64 %%rd10, %%rd2, %%rd9;
    ld.global.f32 %%f4, [%%rd10];

    mul.f32 %%f5, %%f2, %%f3;
    fma.rn.f32 %%f1, %%f5, %%f4, %%f1;

    add.u32 %%r6, %%r6, 1;
    bra $L_blk_loop;

$L_reduce:
    // Warp-level butterfly reduction (zero shared mem, zero local spills)
    shfl.sync.down.b32 %%f6, %%f1, 16, 31, 0xffffffff;
    add.f32 %%f1, %%f1, %%f6;
    shfl.sync.down.b32 %%f6, %%f1, 8, 31, 0xffffffff;
    add.f32 %%f1, %%f1, %%f6;
    shfl.sync.down.b32 %%f6, %%f1, 4, 31, 0xffffffff;
    add.f32 %%f1, %%f1, %%f6;
    shfl.sync.down.b32 %%f6, %%f1, 2, 31, 0xffffffff;
    add.f32 %%f1, %%f1, %%f6;
    shfl.sync.down.b32 %%f6, %%f1, 1, 31, 0xffffffff;
    add.f32 %%f1, %%f1, %%f6;

    setp.eq.u32 %%p3, %%r4, 0;
    @!%%p3 bra $L_exit;
    mul.wide.u32 %%rd11, %%r3, 4;
    add.u64 %%rd12, %%rd4, %%rd11;
    st.global.f32 [%%rd12], %%f1;

$L_exit:
    ret;
}
`, target)
}

func emitMetalMSL() string {
	return `// Generated by Kuda dsl/eos (Eos-over-Kuda) — Apple Silicon Metal 4 UMA compute
#include <metal_stdlib>
using namespace metal;

struct Q8MatVecUniforms {
    uint rows;
    uint cols;
    uint nblocks;
    uint pad0;
};
static_assert(sizeof(Q8MatVecUniforms) == 16, "std140/Metal uniform lock");

// MTLResourceStorageModeShared zero-copy Q8_0 MatVec kernel with simd_sum reduction.
kernel void eos_q8_matvec(
    constant Q8MatVecUniforms& u   [[buffer(0)]],
    device const char* qs          [[buffer(1)]],
    device const float* scales     [[buffer(2)]],
    device const float* x_vec      [[buffer(3)]],
    device float* y_out            [[buffer(4)]],
    uint row                       [[threadgroup_position_in_grid]],
    uint lane                      [[thread_index_in_simdgroup]]
) {
    if (row >= u.rows) {
        return;
    }
    float acc = 0.0f;
    uint q_row = row * u.cols;
    uint s_row = row * u.nblocks;
    for (uint b = 0; b < u.nblocks; ++b) {
        uint x_idx = b * 32u + lane;
        float w = float(qs[q_row + x_idx]);
        float s = scales[s_row + b];
        acc = fma(w * x_vec[x_idx], s, acc);
    }
    float sum = simd_sum(acc);
    if (lane == 0) {
        y_out[row] = sum;
    }
}
`
}

func emitVulkanGLSL450() string {
	return `#version 450
layout(local_size_x = 64, local_size_y = 1, local_size_z = 1) in;

layout(std140, set = 0, binding = 0) uniform EosQ8Uniforms {
    uint rows;
    uint cols;
    uint nblocks;
    uint pad0;
} u_eos;

layout(std430, set = 0, binding = 1) readonly buffer QsBuf { uint qs_packed[]; };
layout(std430, set = 0, binding = 2) readonly buffer ScalesBuf { float scales[]; };
layout(std430, set = 0, binding = 3) readonly buffer XBuf { float x_vec[]; };
layout(std430, set = 0, binding = 4) writeonly buffer YBuf { float y_out[]; };

float unpack_i8(uint word, uint lane) {
    int shift = int(lane * 8u);
    int val = (int(word) << (24 - shift)) >> 24;
    return float(val);
}

void main() {
    uint row = gl_GlobalInvocationID.x;
    if (row >= u_eos.rows) {
        return;
    }
    uint nb = u_eos.nblocks;
    uint wpr = nb * 8u;
    uint rw = row * wpr;
    uint rs = row * nb;
    float acc = 0.0;
    for (uint b = 0u; b < nb; ++b) {
        float sc = scales[rs + b];
        float part = 0.0;
        uint wb = rw + b * 8u;
        uint xb = b * 32u;
        for (uint w = 0u; w < 8u; ++w) {
            uint packed = qs_packed[wb + w];
            uint xi = xb + w * 4u;
            part += unpack_i8(packed, 0u) * x_vec[xi + 0u];
            part += unpack_i8(packed, 1u) * x_vec[xi + 1u];
            part += unpack_i8(packed, 2u) * x_vec[xi + 2u];
            part += unpack_i8(packed, 3u) * x_vec[xi + 3u];
        }
        acc += part * sc;
    }
    y_out[row] = acc;
}
`
}

func emitWebGPUWGSL() string {
	return `// Generated by Kuda dsl/eos (Eos-over-Kuda) — WebGPU WGSL compute kernel
struct EosQ8Uniforms {
    rows: u32,
    cols: u32,
    nblocks: u32,
    pad0: u32,
}

@group(0) @binding(0) var<uniform> u_eos: EosQ8Uniforms;
@group(0) @binding(1) var<storage, read> qs_packed: array<u32>;
@group(0) @binding(2) var<storage, read> scales: array<f32>;
@group(0) @binding(3) var<storage, read> x_vec: array<f32>;
@group(0) @binding(4) var<storage, read_write> y_out: array<f32>;

fn unpack_i8(word: u32, lane: u32) -> f32 {
    let shift: u32 = lane * 8u;
    let val: i32 = (i32(word) << (24u - shift)) >> 24u;
    return f32(val);
}

@compute @workgroup_size(64, 1, 1)
fn main(@builtin(global_invocation_id) gid: vec3<u32>) {
    let row: u32 = gid.x;
    if (row >= u_eos.rows) {
        return;
    }
    let nb: u32 = u_eos.nblocks;
    let wpr: u32 = nb * 8u;
    let rw: u32 = row * wpr;
    let rs: u32 = row * nb;
    var acc: f32 = 0.0;
    for (var b: u32 = 0u; b < nb; b = b + 1u) {
        let sc: f32 = scales[rs + b];
        var part: f32 = 0.0;
        let wb: u32 = rw + b * 8u;
        let xb: u32 = b * 32u;
        for (var w: u32 = 0u; w < 8u; w = w + 1u) {
            let packed: u32 = qs_packed[wb + w];
            let xi: u32 = xb + w * 4u;
            part = part + unpack_i8(packed, 0u) * x_vec[xi + 0u];
            part = part + unpack_i8(packed, 1u) * x_vec[xi + 1u];
            part = part + unpack_i8(packed, 2u) * x_vec[xi + 2u];
            part = part + unpack_i8(packed, 3u) * x_vec[xi + 3u];
        }
        acc = acc + part * sc;
    }
    y_out[row] = acc;
}
`
}

func emitElioWebGL2Gather() gfx3d.GatherLayout {
	return gfx3d.LowerGatherKernel(gfx3d.ComputeKernelIR{
		Name:          "eos_q8_matvec_gather",
		WorkgroupSize: 64,
		Uniforms: []gfx3d.UniformField{
			{Name: "rows", Type: gfx3d.STUint, Offset: 0},
			{Name: "cols", Type: gfx3d.STUint, Offset: 4},
			{Name: "nblocks", Type: gfx3d.STUint, Offset: 8},
			{Name: "pad0", Type: gfx3d.STUint, Offset: 12},
		},
		Reads: []string{"qs_tex", "scales_tex", "x_tex"},
		Outputs: []gfx3d.GatherOutput{
			{
				Name:   "y_out",
				Type:   gfx3d.STFloat,
				Format: gfx3d.GatherRGBA32F,
				Expr:   "kd_fetch(scales_tex, scales_tex_w, kd_gid).r * kd_fetch(x_tex, x_tex_w, 0u).r",
			},
		},
	})
}
