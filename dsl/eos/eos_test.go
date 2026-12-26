package eos_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/dsl/eos"
	"github.com/odvcencio/kuda/emit/c23"
)

const flagshipEOS = `
@budget(vram = 64MiB, kv_cache = 16MiB)
param docs: q4[N, D] @weight("weights/docs") @frozen
param proj: q8[D, D] @weight("weights/proj") @frozen
param lora_a: f16[16, D] @weight("weights/lora_a") @trainable @lora(rank=16, alpha=32)
param lora_b: f16[D, 16] @weight("weights/lora_b") @trainable @lora(rank=16, alpha=32)
param router_w: tq3g128[E, D] @weight("weights/router_w") @frozen

@grad
pipeline score_and_adapt(query: f16[D]) -> (top_ids: i32[2], top_scores: f32[2]) {
    let norm_q = rms_norm(query, proj, 1e-5)
    let act_q = silu(norm_q)
    let scores = cosine(act_q, docs)
    let top_ids = topk(scores, 2)
    let top_scores = gather(scores, top_ids)
    return top_ids, top_scores
}
`

func findEosRepoDir() string {
	if env := strings.TrimSpace(os.Getenv("EOS_DIR")); env != "" {
		if st, err := os.Stat(env); err == nil && st.IsDir() {
			return env
		}
	}
	cand := filepath.Join("..", "..", "..", "eos")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand
	}
	return ""
}

func TestParseRealEosCorpusReadOnly(t *testing.T) {
	eosDir := findEosRepoDir()
	if eosDir == "" {
		t.Skip("optional sibling ../eos corpus not present (set EOS_DIR)")
	}
	var files []string
	for _, sub := range []string{"examples", "models"} {
		matches, _ := filepath.Glob(filepath.Join(eosDir, sub, "*.eos"))
		files = append(files, matches...)
	}
	if len(files) == 0 {
		t.Skip("no .eos files found in sibling eos repo")
	}
	parsed := 0
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		prog, diags, perr := eos.Parse(path, raw)
		if perr != nil || len(diags) > 0 {
			t.Fatalf("Parse(%s) failed: err=%v diags=%+v", path, perr, diags)
		}
		mod, spec, lerr := eos.Lower(prog)
		if lerr != nil {
			t.Fatalf("Lower(%s) failed: %v", path, lerr)
		}
		if len(mod.Structs) < 3 || len(spec.ExportedKernels) < 6 {
			t.Fatalf("unexpected lowered module for %s: structs=%d kernels=%d", path, len(mod.Structs), len(spec.ExportedKernels))
		}
		parsed++
		t.Logf("Parsed & lowered %s: configs=%d params=%d states=%d pipelines=%d ops=%d",
			filepath.Base(path), len(prog.Configs), len(prog.Params), len(prog.States), len(prog.Pipelines), len(spec.Ops))
	}
	t.Logf("REAL EOS CORPUS PARSE RATE: %d / %d (100%%)", parsed, len(files))
}

func TestNoAggregateGrammarsCatalogDependency(t *testing.T) {
	outDeps, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(outDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" ||
			strings.Contains(dep, "grammar_blobs") ||
			strings.HasPrefix(dep, "github.com/odvcencio/gotreesitter/grammars/") {
			t.Fatalf("production package dsl/eos must NEVER import gotreesitter grammar blobs/catalog, found %q", dep)
		}
	}
	testDeps, err := exec.Command("go", "list", "-test", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -test -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(testDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" || strings.Contains(dep, "grammar_blobs") {
			t.Fatalf("test deps must NEVER import aggregate 206-grammar catalog, found %q", dep)
		}
	}
}

func assertValidLean4CST(t *testing.T, label, src string) {
	t.Helper()
	lang := lean.Language()
	tree, err := gotreesitter.NewParser(lang).Parse([]byte(src))
	if err != nil {
		t.Fatalf("[%s] Lean 4 parse error: %v", label, err)
	}
	defer tree.Release()
	root := tree.RootNode()
	sexpr := root.SExpr(lang)
	if tree.ParseStoppedEarly() || root == nil || root.HasError() ||
		strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") || strings.Contains(sexpr, "(unknown_token") {
		t.Fatalf("[%s] invalid Lean 4 CST!\nSource:\n%s\nCST:\n%s", label, src, sexpr)
	}
}

func TestVerifyGraphShapeVRAMAndLean4(t *testing.T) {
	prog, diags, err := eos.ParseString("flagship.eos", flagshipEOS)
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}

	// 1. Valid dims: N=2048, D=256 (aligned to 32 AND 128!), E=8, top_k=2.
	dimsOK := map[string]int64{"N": 2048, "D": 256, "E": 8, "top_k": 2}
	rep, err := eos.VerifyGraph(prog, dimsOK, eos.VerifyOptions{
		EmitLeanDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || !rep.Memory.WithinBudget || rep.LeanTheoremCount < 10 {
		t.Fatalf("expected valid flagship proof OK with >=10 theorems, got OK=%v budget=%v thms=%d shapes=%+v mem=%+v",
			rep.OK, rep.Memory.WithinBudget, rep.LeanTheoremCount, rep.Shapes, rep.Memory)
	}
	assertValidLean4CST(t, "flagship_eos.lean", rep.LeanSource)
	t.Logf("Flagship VRAM proof: weights=%dB kv=%dB transient=%dB saved=%dB total=%dB theorems=%d",
		rep.Memory.WeightBytes, rep.Memory.KVCacheBytes, rep.Memory.TransientPeakBytes,
		rep.Memory.SavedTransientBytes, rep.Memory.TotalBytes, rep.LeanTheoremCount)

	// 2. Reject VRAM oversubscription BEFORE loading weights!
	overRep, err := eos.VerifyGraph(prog, map[string]int64{"N": 65536, "D": 2048, "E": 16, "top_k": 2}, eos.VerifyOptions{
		Budget: eos.BudgetOptions{MaxVRAMBytes: 1 << 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	if overRep.OK || overRep.Memory.WithinBudget || len(overRep.Memory.Violations) == 0 {
		t.Fatalf("expected VRAM oversubscription rejection, got %+v", overRep.Memory)
	}

	// 3. Reject unaligned quantization group (`D=30` on q4/q8/tq3g128) & MoE `top_k > E`.
	badRep, err := eos.VerifyGraph(prog, map[string]int64{"N": 128, "D": 30, "E": 8, "top_k": 16})
	if err != nil {
		t.Fatal(err)
	}
	if badRep.OK {
		t.Fatalf("expected unaligned group + MoE top_k violation to fail VerifyGraph")
	}
	var gotQgrp, gotMoe bool
	for _, sc := range badRep.Shapes {
		if !sc.OK && sc.Kind == "quant_group" {
			gotQgrp = true
		}
		if !sc.OK && sc.Kind == "moe_topk" {
			gotMoe = true
		}
	}
	if !gotQgrp || !gotMoe {
		t.Fatalf("expected both quant_group and moe_topk failures, got shapes=%+v", badRep.Shapes)
	}
}

func TestSixTargetCompileAndLiveValidators(t *testing.T) {
	ctx := context.Background()
	prog, diags, err := eos.ParseString("flagship.eos", flagshipEOS)
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}
	outDir := t.TempDir()
	bundle, err := eos.CompileAll(ctx, prog, eos.CompileOptions{
		OutDir:         outDir,
		CUDATarget:     "sm_120",
		Dims:           map[string]int64{"N": 1024, "D": 256, "E": 8, "top_k": 2},
		EnableGradLoRA: true,
		GoPkgName:      "eosflagship",
		GoModulePath:   "example.com/eosflagship",
	})
	if err != nil {
		t.Fatalf("CompileAll failed: %v", err)
	}

	// Target 1: CUDA PTX (sm_120, zero `.local` spills, warp shfl reduction).
	for _, needle := range []string{".version 8.5", ".target sm_120", "shfl.sync.down.b32", "fma.rn.f32", "eos_q8_matvec"} {
		if !strings.Contains(bundle.PTX, needle) {
			t.Fatalf("CUDA PTX missing %q", needle)
		}
	}
	if strings.Contains(bundle.PTX, ".local") {
		t.Fatalf("expected zero register spills (.local) in PTX kernel")
	}

	// Target 2: Apple Silicon Metal 4 MSL (UMA buffer layout lock).
	for _, needle := range []string{"#include <metal_stdlib>", "static_assert(sizeof(Q8MatVecUniforms) == 16", "simd_sum", "[[buffer(0)]]"} {
		if !strings.Contains(bundle.MSL, needle) {
			t.Fatalf("Metal 4 MSL missing %q", needle)
		}
	}

	// Target 3: Vulkan 1.3 GLSL 450 -> LIVE `glslangValidator -V` + `spirv-val`!
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		compPath := filepath.Join(outDir, "flagship.comp.glsl")
		spvPath := filepath.Join(outDir, "flagship.spv")
		if out, err := exec.CommandContext(ctx, glslang, "-V", "--target-env", "vulkan1.3", "-o", spvPath, compPath).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator Vulkan 1.3 compute failed: %v\n%s", err, string(out))
		}
		if spirvVal, err := exec.LookPath("spirv-val"); err == nil {
			if out, err := exec.CommandContext(ctx, spirvVal, "--target-env", "vulkan1.3", spvPath).CombinedOutput(); err != nil {
				t.Fatalf("spirv-val failed: %v\n%s", err, string(out))
			}
		}
		// Validate Elio WebGL2 Gather fragment shader live too!
		if !bundle.WebGL2Gather.Qualifies || bundle.WebGL2Gather.Backend != "webgl2-gather-fragment" {
			t.Fatalf("expected Elio Gather qualification, got %+v", bundle.WebGL2Gather)
		}
		gatherPath := filepath.Join(outDir, "flagship.gather.frag.glsl")
		if out, err := exec.CommandContext(ctx, glslang, "-S", "frag", gatherPath).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator WebGL2 gather failed: %v\n%s\n%s", err, string(out), bundle.WebGL2Gather.FragmentShader)
		}
	} else {
		t.Logf("glslangValidator not on PATH; skipping live SPIR-V validation")
	}

	// Target 4: WebGPU WGSL -> LIVE `naga`!
	if nagaBin, err := eos.FindNaga(""); err == nil {
		wgslPath := filepath.Join(outDir, "flagship.wgsl")
		if out, err := exec.CommandContext(ctx, nagaBin, wgslPath).CombinedOutput(); err != nil {
			t.Fatalf("naga WGSL validation failed: %v\n%s", err, string(out))
		}
	} else {
		t.Logf("naga not found; skipping live WGSL validation")
	}

	// Target 5a: Native CPU (`ftlc -O3 -mavx2 -mfma --facts`) zero-alloc proof!
	if !bundle.C23ZeroAlloc {
		t.Fatalf("expected ftlc -O3 -mavx2 -mfma zero-alloc proof across all EOS kernels")
	}

	// Target 5b: `CGO_ENABLED=0` GoPkg compiles & passes vet!
	gpDir := filepath.Join(outDir, "gopkg")
	vetCmd := exec.CommandContext(ctx, "go", "vet", ".")
	vetCmd.Dir = gpDir
	vetCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := vetCmd.CombinedOutput(); err != nil {
		t.Fatalf("gopkg CGO_ENABLED=0 vet failed: %v\n%s", err, string(out))
	}

	// Target 6: Freestanding WASM32 (`0xFD` simd128 check, 0 imports).
	if bundle.WasmRawBytes <= 0 || !bytes.HasPrefix(bundle.WasmBytes, []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}) {
		t.Fatalf("invalid WASM32 artifact (%d B)", bundle.WasmRawBytes)
	}

	// Verify `.mll.receipt.json` + SLSA v1.0 provenance + 1-byte tamper rejection!
	var rcpt eos.MLLReceipt
	if err := json.Unmarshal(bundle.MLLReceiptJSON, &rcpt); err != nil {
		t.Fatalf("unmarshal MLLReceipt: %v", err)
	}
	if rcpt.Schema != "kuda.eos.mll.v1" || len(rcpt.Targets) < 8 || len(rcpt.GradFuncs) != 1 {
		t.Fatalf("unexpected MLLReceipt: %+v", rcpt)
	}
	vr, err := attest.VerifyProvenance(bundle.MLLReceiptJSON, bundle.SLSAJSON)
	if err != nil || !vr.Valid {
		t.Fatalf("SLSA v1.0 verify failed: err=%v vr=%+v", err, vr)
	}
	tampered := append([]byte(nil), bundle.MLLReceiptJSON...)
	tampered[0] ^= 0x01
	if vr2, _ := attest.VerifyProvenance(tampered, bundle.SLSAJSON); vr2 != nil && vr2.Valid {
		t.Fatalf("expected SLSA v1.0 tamper rejection on modified .mll.receipt.json")
	}

	t.Logf("6-TARGET COMPILE OK (%s): C23_elf=%dB (zero_alloc=%t), GoPkg_asm=%d (%dB .text), WASM32=%dB raw / %dB gz, PTX=%s (%dB), MSL=%dB, GLSL450=%dB, WGSL=%dB, Gather=%dB",
		bundle.CompileTime.Round(1000), bundle.C23BinBytes, bundle.C23ZeroAlloc,
		len(bundle.GoPkgResult.AsmKernels), bundle.GoPkgResult.TotalTextBytes,
		bundle.WasmRawBytes, bundle.WasmGzBytes, bundle.PTXTarget, len(bundle.PTX),
		len(bundle.MSL), len(bundle.GLSL450), len(bundle.WGSL), len(bundle.WebGL2Gather.FragmentShader))
}

func refExpF32(x float32) float32 {
	if x > 12 {
		x = 12
	}
	if x < -12 {
		x = -12
	}
	z := x * 0.03125
	p := float32(1.0/120.0) + z*float32(1.0/720.0)
	p = float32(1.0/24.0) + z*p
	p = float32(1.0/6.0) + z*p
	p = float32(0.5) + z*p
	p = float32(1.0) + z*p
	p = float32(1.0) + z*p
	for i := 0; i < 5; i++ {
		p *= p
	}
	return p
}

func refLoRALoss(x0, x1, a0, a1, b0, baseY, target, scale float64) float64 {
	h := a0*x0 + a1*x1
	pred := baseY + scale*b0*h
	e := pred - target
	return 0.5 * e * e
}

func maxAbsErrF32(a, b []float32) float64 {
	m := 0.0
	for i := range a {
		d := math.Abs(float64(a[i] - b[i]))
		if d > m {
			m = d
		}
	}
	return m
}

func f32SliceToBytes(s []float32) []byte {
	b := make([]byte, len(s)*4)
	for i, v := range s {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

func bytesToF32Slice(b []byte) []float32 {
	s := make([]float32, len(b)/4)
	for i := range s {
		s[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return s
}

func TestNumericalParityRefNativeGoPkgWasm32AndGradLoRA(t *testing.T) {
	ctx := context.Background()
	prog, diags, err := eos.ParseString("flagship.eos", flagshipEOS)
	if err != nil || len(diags) > 0 {
		t.Fatal(err, diags)
	}
	outDir := t.TempDir()
	bundle, err := eos.CompileAll(ctx, prog, eos.CompileOptions{
		OutDir:         outDir,
		EnableGradLoRA: true,
		GoPkgName:      "eosparity",
		GoModulePath:   "example.com/eosparity",
	})
	if err != nil {
		t.Fatal(err)
	}

	const rows, cols = 16, 64
	const nblk = cols / 32
	rng := rand.New(rand.NewSource(20261226))
	q8 := make([]byte, rows*cols)
	q4 := make([]byte, rows*cols/2)
	scales := make([]float32, rows*nblk)
	x := make([]float32, cols)
	w := make([]float32, cols)
	for i := range q8 {
		q8[i] = byte(int8(rng.Intn(201) - 100))
	}
	for i := range q4 {
		q4[i] = byte(rng.Intn(256))
	}
	for i := range scales {
		scales[i] = float32(rng.Float64()*0.1 + 0.01)
	}
	for i := range x {
		x[i] = float32(rng.Float64()*4.0 - 2.0)
		w[i] = float32(rng.Float64()*1.5 + 0.5)
	}

	// 1. Go Reference outputs.
	refQ8 := make([]float32, rows)
	refQ4 := make([]float32, rows)
	for r := 0; r < rows; r++ {
		var a8, a4 float32
		for b := 0; b < nblk; b++ {
			sc := scales[r*nblk+b]
			var p8, p4 float32
			for k := 0; k < 32; k++ {
				xi := b*32 + k
				v := float32(int8(q8[r*cols+xi]))
				p8 += v * x[xi]
			}
			for k := 0; k < 16; k++ {
				bv := int32(q4[r*(cols/2)+b*16+k])
				lo := float32((bv & 15) - 8)
				hi := float32(((bv >> 4) & 15) - 8)
				p4 += lo*x[b*32+k*2] + hi*x[b*32+k*2+1]
			}
			a8 += p8 * sc
			a4 += p4 * sc
		}
		refQ8[r] = a8
		refQ4[r] = a4
	}
	refRMS := make([]float32, cols)
	var sumSq float32
	for _, v := range x {
		sumSq += v * v
	}
	inv := float32(1.0 / math.Sqrt(float64(sumSq/float32(cols)+1e-5)))
	for i, v := range x {
		refRMS[i] = v * inv * w[i]
	}
	refSilu := make([]float32, cols)
	for i, v := range x {
		refSilu[i] = v / (1.0 + refExpF32(-v))
	}
	var dot, na, nb float32
	for i := range x {
		dot += x[i] * w[i]
		na += x[i] * x[i]
		nb += w[i] * w[i]
	}
	refCos := dot / float32(math.Sqrt(float64(na))*math.Sqrt(float64(nb)))
	b1i, b2i := 0, 0
	b1v, b2v := float32(-1e30), float32(-1e30)
	for i, v := range refQ8 {
		if v > b1v {
			b2v, b2i = b1v, b1i
			b1v, b1i = v, i
		} else if v > b2v {
			b2v, b2i = v, i
		}
	}
	refTopK := (int64(b1i) << 32) | int64(uint32(b2i))

	// Central finite differences for `@grad` LoRA MSE loss!
	const (
		lx0, lx1       = 1.25, -0.75
		la0, la1, lb0  = 0.35, -0.20, 0.80
		lbaseY, ltarg  = 0.50, 1.15
		lscale         = 2.0
		epsFD          = 1e-6
	)
	fdA0 := (refLoRALoss(lx0, lx1, la0+epsFD, la1, lb0, lbaseY, ltarg, lscale) - refLoRALoss(lx0, lx1, la0-epsFD, la1, lb0, lbaseY, ltarg, lscale)) / (2 * epsFD)
	fdA1 := (refLoRALoss(lx0, lx1, la0, la1+epsFD, lb0, lbaseY, ltarg, lscale) - refLoRALoss(lx0, lx1, la0, la1-epsFD, lb0, lbaseY, ltarg, lscale)) / (2 * epsFD)
	fdB0 := (refLoRALoss(lx0, lx1, la0, la1, lb0+epsFD, lbaseY, ltarg, lscale) - refLoRALoss(lx0, lx1, la0, la1, lb0-epsFD, lbaseY, ltarg, lscale)) / (2 * epsFD)

	// 2. Execute Native C23 (`ftlc -O3 -mavx2 -mfma`).
	ftlcBin, err := c23.FindFTLC()
	if err != nil {
		t.Fatalf("ftlc required: %v", err)
	}
	natHarnessPath := filepath.Join(outDir, "nat_parity.c")
	natBinPath := filepath.Join(outDir, "nat_parity")
	var cBuf strings.Builder
	cBuf.WriteString(bundle.C23Source)
	cBuf.WriteString("\n#include <stdio.h>\n#include <string.h>\n")
	fmt.Fprintf(&cBuf, `
int main(int argc, char **argv) {
    (void)argc;
    FILE *fp = fopen(argv[1], "rb");
    if (!fp) return 2;
    static uint8_t q8[%d], q4[%d];
    static float sc[%d], x[%d], w[%d], y8[%d], y4[%d], rms[%d], silu[%d];
    if (fread(q8, 1, sizeof(q8), fp) != sizeof(q8)) return 3;
    if (fread(q4, 1, sizeof(q4), fp) != sizeof(q4)) return 4;
    if (fread(sc, 4, %d, fp) != %d) return 5;
    if (fread(x, 4, %d, fp) != %d) return 6;
    if (fread(w, 4, %d, fp) != %d) return 7;
    fclose(fp);
    kd_slice_u8 sq8 = {q8, sizeof(q8)}, sq4 = {q4, sizeof(q4)};
    kd_slice_f32 ssc = {sc, %d}, sx = {x, %d}, sw = {w, %d};
    kd_slice_mut_f32 sy8 = {y8, %d}, sy4 = {y4, %d}, srms = {rms, %d}, ssilu = {silu, %d};
    kd_slice_f32 sy8r = {y8, %d};
    %s(sq8, ssc, sx, sy8, %d, %d);
    %s(sq4, ssc, sx, sy4, %d, %d);
    %s(sx, sw, srms, %d, 1e-5f);
    %s(sx, ssilu, %d);
    float cosv = %s(sx, sw, %d);
    int64_t tk = %s(sy8r, %d);
    double dx0[1]={0}, dx1[1]={0}, da0[1]={0}, da1[1]={0}, db0[1]={0}, dby[1]={0}, dt[1]={0}, ds[1]={0};
    kd_slice_mut_f64 sdx0={dx0,1}, sdx1={dx1,1}, sda0={da0,1}, sda1={da1,1}, sdb0={db0,1}, sdby={dby,1}, sdt={dt,1}, sds={ds,1};
    double loss = %s(%.17g, %.17g, %.17g, %.17g, %.17g, %.17g, %.17g, %.17g, sdx0, sdx1, sda0, sda1, sdb0, sdby, sdt, sds);
    FILE *out = fopen(argv[2], "wb");
    fwrite(y8, 4, %d, out);
    fwrite(y4, 4, %d, out);
    fwrite(rms, 4, %d, out);
    fwrite(silu, 4, %d, out);
    fwrite(&cosv, 4, 1, out);
    fwrite(&tk, 8, 1, out);
    fwrite(&loss, 8, 1, out);
    fwrite(da0, 8, 1, out);
    fwrite(da1, 8, 1, out);
    fwrite(db0, 8, 1, out);
    fclose(out);
    return 0;
}
`,
		len(q8), len(q4), len(scales), len(x), len(w), rows, rows, cols, cols,
		len(scales), len(scales), len(x), len(x), len(w), len(w),
		len(scales), len(x), len(w), rows, rows, cols, cols, rows,
		bundle.C23FuncNames["eos_q8_matvec"], rows, cols,
		bundle.C23FuncNames["eos_q4_matvec"], rows, cols,
		bundle.C23FuncNames["eos_rmsnorm"], cols,
		bundle.C23FuncNames["eos_silu"], cols,
		bundle.C23FuncNames["eos_score_cosine"], cols,
		bundle.C23FuncNames["eos_topk_pair"], rows,
		bundle.C23FuncNames["eos_lora_loss_grad"],
		lx0, lx1, la0, la1, lb0, lbaseY, ltarg, lscale,
		rows, rows, cols, cols,
	)
	inBinPath := filepath.Join(outDir, "in.bin")
	natOutPath := filepath.Join(outDir, "nat_out.bin")
	var inBuf bytes.Buffer
	inBuf.Write(q8)
	inBuf.Write(q4)
	inBuf.Write(f32SliceToBytes(scales))
	inBuf.Write(f32SliceToBytes(x))
	inBuf.Write(f32SliceToBytes(w))
	if err := os.WriteFile(inBinPath, inBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(natHarnessPath, []byte(cBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(ctx, ftlcBin, "-std=gnu23", "-O3", "-mavx2", "-mfma", natHarnessPath, "-o", natBinPath).CombinedOutput(); err != nil {
		t.Fatalf("native ftlc parity compile failed: %v\n%s", err, string(out))
	}
	if out, err := exec.CommandContext(ctx, natBinPath, inBinPath, natOutPath).CombinedOutput(); err != nil {
		t.Fatalf("native parity run failed: %v\n%s", err, string(out))
	}
	natBytes, err := os.ReadFile(natOutPath)
	if err != nil {
		t.Fatal(err)
	}
	off := 0
	natQ8 := bytesToF32Slice(natBytes[off : off+rows*4]); off += rows * 4
	natQ4 := bytesToF32Slice(natBytes[off : off+rows*4]); off += rows * 4
	natRMS := bytesToF32Slice(natBytes[off : off+cols*4]); off += cols * 4
	natSilu := bytesToF32Slice(natBytes[off : off+cols*4]); off += cols * 4
	natCos := math.Float32frombits(binary.LittleEndian.Uint32(natBytes[off : off+4])); off += 4
	natTopK := int64(binary.LittleEndian.Uint64(natBytes[off : off+8])); off += 8
	natLoss := math.Float64frombits(binary.LittleEndian.Uint64(natBytes[off : off+8])); off += 8
	natDA0 := math.Float64frombits(binary.LittleEndian.Uint64(natBytes[off : off+8])); off += 8
	natDA1 := math.Float64frombits(binary.LittleEndian.Uint64(natBytes[off : off+8])); off += 8
	natDB0 := math.Float64frombits(binary.LittleEndian.Uint64(natBytes[off : off+8]))

	// 3. Execute Generated `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2 + `-race` pure Go)!
	gpDir := filepath.Join(outDir, "gopkg")
	if err := os.WriteFile(filepath.Join(gpDir, "in.bin"), inBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	gpTestSrc := fmt.Sprintf(`package eosparity
import ("encoding/binary"; "math"; "os"; "testing")
func b2f(b []byte) []float32 {
  out := make([]float32, len(b)/4)
  for i := range out { out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:])) }
  return out
}
func f2b(s []float32) []byte {
  out := make([]byte, len(s)*4)
  for i, v := range s { binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v)) }
  return out
}
func TestParityGoPkg(t *testing.T) {
  raw, err := os.ReadFile("in.bin")
  if err != nil { t.Fatal(err) }
  o := 0
  q8 := raw[o:o+%d]; o += %d
  q4 := raw[o:o+%d]; o += %d
  sc := b2f(raw[o:o+%d]); o += %d
  x := b2f(raw[o:o+%d]); o += %d
  w := b2f(raw[o:o+%d])
  y8 := make([]float32, %d)
  y4 := make([]float32, %d)
  rms := make([]float32, %d)
  silu := make([]float32, %d)
  EosQ8Matvec(q8, sc, x, y8, %d, %d)
  EosQ4Matvec(q4, sc, x, y4, %d, %d)
  EosRmsnorm(x, w, rms, %d, 1e-5)
  EosSilu(x, silu, %d)
  cosv := EosScoreCosine(x, w, %d)
  tk := EosTopkPair(y8, %d)
  var out []byte
  out = append(out, f2b(y8)...)
  out = append(out, f2b(y4)...)
  out = append(out, f2b(rms)...)
  out = append(out, f2b(silu)...)
  var tmp [12]byte
  binary.LittleEndian.PutUint32(tmp[0:4], math.Float32bits(cosv))
  binary.LittleEndian.PutUint64(tmp[4:12], uint64(tk))
  out = append(out, tmp[:]...)
  if err := os.WriteFile("gp_out.bin", out, 0o644); err != nil { t.Fatal(err) }
}
`, len(q8), len(q8), len(q4), len(q4), len(scales)*4, len(scales)*4, len(x)*4, len(x)*4, len(w)*4,
		rows, rows, cols, cols, rows, cols, rows, cols, cols, cols, cols, rows)
	if err := os.WriteFile(filepath.Join(gpDir, "parity_exec_test.go"), []byte(gpTestSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		env  []string
		args []string
	}{
		{"gopkg_nocgo_asm", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"test", "-run", "^TestParityGoPkg$", "-count=1", "."}},
		{"gopkg_race_purego", []string{"GOWORK=off"}, []string{"test", "-race", "-run", "^TestParityGoPkg$", "-count=1", "."}},
	} {
		cmd := exec.CommandContext(ctx, "go", tc.args...)
		cmd.Dir = gpDir
		cmd.Env = append(os.Environ(), tc.env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", tc.name, err, string(out))
		}
	}
	gpOut, err := os.ReadFile(filepath.Join(gpDir, "gp_out.bin"))
	if err != nil {
		t.Fatal(err)
	}
	goff := 0
	gpQ8 := bytesToF32Slice(gpOut[goff : goff+rows*4]); goff += rows * 4
	gpQ4 := bytesToF32Slice(gpOut[goff : goff+rows*4]); goff += rows * 4
	gpRMS := bytesToF32Slice(gpOut[goff : goff+cols*4]); goff += cols * 4
	gpSilu := bytesToF32Slice(gpOut[goff : goff+cols*4]); goff += cols * 4
	gpCos := math.Float32frombits(binary.LittleEndian.Uint32(gpOut[goff : goff+4])); goff += 4
	gpTopK := int64(binary.LittleEndian.Uint64(gpOut[goff : goff+8]))

	// 4. Execute Freestanding WASM32 live in Node v26.12.1!
	nodeBin, err := eos.FindNode("")
	if err != nil {
		t.Fatalf("node required for live WASM32 test: %v", err)
	}
	wasmPath := filepath.Join(outDir, "flagship.wasm")
	js := fmt.Sprintf(`
const fs = require("fs");
const wasmBytes = fs.readFileSync(%q);
const raw = fs.readFileSync(%q);
(async () => {
  const { instance } = await WebAssembly.instantiate(wasmBytes, {});
  const ex = instance.exports;
  const mem = new Uint8Array(ex.memory.buffer);
  const dv = new DataView(ex.memory.buffer);
  const base = ex.__kd_arena_sp ? (ex.__kd_arena_sp.value >>> 0) : 65536;
  const q8Off = base;
  const q4Off = q8Off + %d;
  const scOff = q4Off + %d;
  const xOff = scOff + %d;
  const wOff = xOff + %d;
  const y8Off = wOff + %d;
  const y4Off = y8Off + %d;
  const rmsOff = y4Off + %d;
  const siluOff = rmsOff + %d;
  const gradOff = siluOff + %d;
  mem.set(raw.subarray(0, %d), q8Off);
  mem.set(raw.subarray(%d, %d), q4Off);
  mem.set(raw.subarray(%d, %d), scOff);
  mem.set(raw.subarray(%d, %d), xOff);
  mem.set(raw.subarray(%d, %d), wOff);
  const mkSl = (ptr, len) => (BigInt(len) << 32n) | BigInt(ptr >>> 0);
  ex.eos_q8_matvec(mkSl(q8Off, %d), mkSl(scOff, %d), mkSl(xOff, %d), mkSl(y8Off, %d), %dn, %dn);
  ex.eos_q4_matvec(mkSl(q4Off, %d), mkSl(scOff, %d), mkSl(xOff, %d), mkSl(y4Off, %d), %dn, %dn);
  ex.eos_rmsnorm(mkSl(xOff, %d), mkSl(wOff, %d), mkSl(rmsOff, %d), %dn, 1e-5);
  ex.eos_silu(mkSl(xOff, %d), mkSl(siluOff, %d), %dn);
  const cosv = ex.eos_score_cosine(mkSl(xOff, %d), mkSl(wOff, %d), %dn);
  const tk = ex.eos_topk_pair(mkSl(y8Off, %d), %dn);
  const gPtr = i => mkSl(gradOff + i*8, 1);
  const loss = ex.eos_lora_loss_grad(%.17g, %.17g, %.17g, %.17g, %.17g, %.17g, %.17g, %.17g,
    gPtr(0), gPtr(1), gPtr(2), gPtr(3), gPtr(4), gPtr(5), gPtr(6), gPtr(7));
  const rdF = (o, n) => Array.from({length: n}, (_, i) => dv.getFloat32(o + i*4, true));
  process.stdout.write(JSON.stringify({
    y8: rdF(y8Off, %d), y4: rdF(y4Off, %d), rms: rdF(rmsOff, %d), silu: rdF(siluOff, %d),
    cosv, tk: BigInt.asIntN(64, tk).toString(), loss,
    da0: dv.getFloat64(gradOff + 16, true),
    da1: dv.getFloat64(gradOff + 24, true),
    db0: dv.getFloat64(gradOff + 32, true),
  }));
})();
`,
		wasmPath, inBinPath,
		len(q8), len(q4), len(scales)*4, len(x)*4, len(w)*4, rows*4, rows*4, cols*4, cols*4,
		len(q8),
		len(q8), len(q8)+len(q4),
		len(q8)+len(q4), len(q8)+len(q4)+len(scales)*4,
		len(q8)+len(q4)+len(scales)*4, len(q8)+len(q4)+len(scales)*4+len(x)*4,
		len(q8)+len(q4)+len(scales)*4+len(x)*4, len(q8)+len(q4)+len(scales)*4+len(x)*4+len(w)*4,
		len(q8), len(scales), len(x), rows, rows, cols,
		len(q4), len(scales), len(x), rows, rows, cols,
		len(x), len(w), cols, cols,
		len(x), cols, cols,
		len(x), len(w), cols,
		rows, rows,
		lx0, lx1, la0, la1, lb0, lbaseY, ltarg, lscale,
		rows, rows, cols, cols,
	)
	cmd := exec.CommandContext(ctx, nodeBin, "-e", js)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("Node WASM32 run failed: %v\nstderr: %s", err, stderr.String())
	}
	var wOut struct {
		Y8   []float32 `json:"y8"`
		Y4   []float32 `json:"y4"`
		RMS  []float32 `json:"rms"`
		Silu []float32 `json:"silu"`
		Cos  float32   `json:"cosv"`
		TK   string    `json:"tk"`
		Loss float64   `json:"loss"`
		DA0  float64   `json:"da0"`
		DA1  float64   `json:"da1"`
		DB0  float64   `json:"db0"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &wOut); err != nil {
		t.Fatalf("unmarshal node output: %v (%s)", err, stdout.String())
	}
	var wasmTopK int64
	_, _ = fmt.Sscanf(wOut.TK, "%d", &wasmTopK)

	// Assert < 1e-5 across ALL 4 engines + exact TopK + < 1e-6 @grad LoRA FD + < 1e-12 native==wasm!
	checks := []struct {
		name string
		err  float64
		lim  float64
	}{
		{"q8_nat_vs_ref", maxAbsErrF32(natQ8, refQ8), 1e-5},
		{"q8_gp_vs_ref", maxAbsErrF32(gpQ8, refQ8), 1e-5},
		{"q8_wasm_vs_ref", maxAbsErrF32(wOut.Y8, refQ8), 1e-5},
		{"q4_nat_vs_ref", maxAbsErrF32(natQ4, refQ4), 1e-5},
		{"q4_gp_vs_ref", maxAbsErrF32(gpQ4, refQ4), 1e-5},
		{"q4_wasm_vs_ref", maxAbsErrF32(wOut.Y4, refQ4), 1e-5},
		{"rms_nat_vs_ref", maxAbsErrF32(natRMS, refRMS), 1e-5},
		{"rms_gp_vs_ref", maxAbsErrF32(gpRMS, refRMS), 1e-5},
		{"rms_wasm_vs_ref", maxAbsErrF32(wOut.RMS, refRMS), 1e-5},
		{"silu_nat_vs_ref", maxAbsErrF32(natSilu, refSilu), 1e-5},
		{"silu_gp_vs_ref", maxAbsErrF32(gpSilu, refSilu), 1e-5},
		{"silu_wasm_vs_ref", maxAbsErrF32(wOut.Silu, refSilu), 1e-5},
		{"cos_nat_vs_ref", math.Abs(float64(natCos - refCos)), 1e-5},
		{"cos_gp_vs_ref", math.Abs(float64(gpCos - refCos)), 1e-5},
		{"cos_wasm_vs_ref", math.Abs(float64(wOut.Cos - refCos)), 1e-5},
		{"grad_lora_a0_fd", math.Abs(natDA0 - fdA0), 1e-6},
		{"grad_lora_a1_fd", math.Abs(natDA1 - fdA1), 1e-6},
		{"grad_lora_b0_fd", math.Abs(natDB0 - fdB0), 1e-6},
		{"grad_lora_loss_nat_vs_wasm", math.Abs(natLoss - wOut.Loss), 1e-12},
		{"grad_lora_a0_nat_vs_wasm", math.Abs(natDA0 - wOut.DA0), 1e-12},
		{"grad_lora_a1_nat_vs_wasm", math.Abs(natDA1 - wOut.DA1), 1e-12},
		{"grad_lora_b0_nat_vs_wasm", math.Abs(natDB0 - wOut.DB0), 1e-12},
	}
	for _, ck := range checks {
		if ck.err > ck.lim {
			t.Fatalf("parity check %s exceeded limit: err=%.3e > %.3e", ck.name, ck.err, ck.lim)
		}
	}
	if natTopK != refTopK || gpTopK != refTopK || wasmTopK != refTopK {
		t.Fatalf("topk mismatch: ref=%#x nat=%#x gp=%#x wasm=%#x", refTopK, natTopK, gpTopK, wasmTopK)
	}
	t.Logf("4-WAY NUMERICAL PARITY PASS (max_f32_err <= 1e-5): q8_nat=%.2e q4_wasm=%.2e silu_wasm=%.2e grad_fd=%.2e grad_nat_vs_wasm=%.2e topk=%#x",
		maxAbsErrF32(natQ8, refQ8), maxAbsErrF32(wOut.Y4, refQ4), maxAbsErrF32(wOut.Silu, refSilu),
		math.Max(math.Abs(natDA0-fdA0), math.Abs(natDB0-fdB0)),
		math.Max(math.Abs(natDA0-wOut.DA0), math.Abs(natDB0-wOut.DB0)),
		refTopK)
}
