package sci

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func findNaga() string {
	if p, err := exec.LookPath("naga"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".cargo", "bin", "naga")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

func findGlslang() string {
	p, _ := exec.LookPath("glslangValidator")
	return p
}

func findSpirvVal() string {
	p, _ := exec.LookPath("spirv-val")
	return p
}

func TestNoParserOrEmitterImportsInSciRuntime(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list imports: %v\n%s", err, string(out))
	}
	for _, imp := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(imp, "gotreesitter") ||
			strings.Contains(imp, "grammargen") ||
			strings.Contains(imp, "frontend") ||
			strings.Contains(imp, "emit/") {
			t.Fatalf("std/sci runtime must stay decoupled from parsers/frontends/emitters, found import %q", imp)
		}
	}
}

func TestGPUMLComputeBundleShaderValidation(t *testing.T) {
	bundle, err := CompileMLComputeBundle()
	if err != nil {
		t.Fatalf("CompileMLComputeBundle: %v", err)
	}
	if !bundle.Q8MatVec.Layout.ZeroDriftOK || !bundle.SGEMMTiled.Layout.ZeroDriftOK {
		t.Fatalf("expected ZeroDriftOK across std140/std430/Metal")
	}
	if !bundle.Q8MatVec.WebGL2Gather.Qualifies || bundle.Q8MatVec.WebGL2Gather.Backend != "webgl2-gather-fragment" {
		t.Fatalf("expected q8_0_matvec to qualify for WebGL2 gather, got %+v", bundle.Q8MatVec.WebGL2Gather)
	}
	if bundle.SGEMMTiled.WebGL2Gather.Qualifies || bundle.SGEMMTiled.WebGL2Gather.Backend != "kuda-cpu-wasm32-simd128" {
		t.Fatalf("expected sgemm_tiled to fail gather check and route to CPU simd128, got %+v", bundle.SGEMMTiled.WebGL2Gather)
	}
	if len(bundle.BundleHash) != 64 {
		t.Fatalf("expected 64-hex SHA-256 bundle hash, got %q", bundle.BundleHash)
	}

	tmpDir := t.TempDir()

	// 1. Validate WGSL compute shaders with naga
	naga := findNaga()
	if naga == "" {
		t.Fatalf("naga not found in PATH or ~/.cargo/bin/naga")
	}
	for _, art := range []MLKernelArtifact{bundle.Q8MatVec, bundle.SGEMMTiled} {
		p := filepath.Join(tmpDir, art.Name+".wgsl")
		if err := os.WriteFile(p, []byte(art.WGSL), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(naga, p).CombinedOutput(); err != nil {
			t.Fatalf("naga failed on %s.wgsl: %v\n%s", art.Name, err, string(out))
		}
	}
	t.Logf("naga WGSL validated: q8_0_matvec (%d B) & sgemm_tiled (%d B)", len(bundle.Q8MatVec.WGSL), len(bundle.SGEMMTiled.WGSL))

	// 2. Compile & validate GLSL 450 compute shaders -> SPIR-V via glslangValidator -V + spirv-val
	glslang := findGlslang()
	spirvVal := findSpirvVal()
	if glslang == "" || spirvVal == "" {
		t.Fatalf("glslangValidator (%q) or spirv-val (%q) missing", glslang, spirvVal)
	}
	for _, art := range []MLKernelArtifact{bundle.Q8MatVec, bundle.SGEMMTiled} {
		compPath := filepath.Join(tmpDir, art.Name+".comp")
		spvPath := filepath.Join(tmpDir, art.Name+".spv")
		if err := os.WriteFile(compPath, []byte(art.GLSL450), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(glslang, "-V", "--target-env", "vulkan1.2", compPath, "-o", spvPath).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator -V failed on %s.comp: %v\n%s", art.Name, err, string(out))
		}
		if out, err := exec.Command(spirvVal, "--target-env", "vulkan1.2", spvPath).CombinedOutput(); err != nil {
			t.Fatalf("spirv-val failed on %s.spv: %v\n%s", art.Name, err, string(out))
		}
	}
	t.Logf("GLSL 450 -> SPIR-V + spirv-val validated: q8_0_matvec & sgemm_tiled")

	// 3. Validate WebGL2 Elio Gather fragment shader (#version 300 es) with glslangValidator
	gatherPath := filepath.Join(tmpDir, "q8_gather.frag")
	if err := os.WriteFile(gatherPath, []byte(bundle.Q8MatVec.WebGL2Gather.FragmentShader), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(glslang, gatherPath).CombinedOutput(); err != nil {
		t.Fatalf("glslangValidator failed on WebGL2 gather shader: %v\n%s", err, string(out))
	}
	t.Logf("Elio WebGL2 Gather RGBA32F fragment shader validated (%d B, bpp=%d)",
		len(bundle.Q8MatVec.WebGL2Gather.FragmentShader), bundle.Q8MatVec.WebGL2Gather.BytesPerPixel)

	// 4. Verify MSL compute kernel UMA buffer binding structure
	for _, art := range []MLKernelArtifact{bundle.Q8MatVec, bundle.SGEMMTiled} {
		if !strings.Contains(art.MSL, "kernel void "+art.Name) || !strings.Contains(art.MSL, "[[buffer(0)]]") {
			t.Fatalf("MSL artifact %s missing expected Metal kernel signature", art.Name)
		}
	}
}

func TestGPUMLInferenceFrameGraphAndMockGPU(t *testing.T) {
	cg, err := BuildMLInferenceFrameGraph(true, 64, 64, 64, 128, 256)
	if err != nil {
		t.Fatalf("BuildMLInferenceFrameGraph: %v", err)
	}
	wantOrder := []string{"q8_0_matvec", "bias_relu_gather", "sgemm_tiled", "logits_readout"}
	if len(cg.Passes) != len(wantOrder) {
		t.Fatalf("got %d passes, want %d", len(cg.Passes), len(wantOrder))
	}
	for i, w := range wantOrder {
		if cg.Passes[i].Name != w {
			t.Fatalf("pass[%d] = %q, want %q", i, cg.Passes[i].Name, w)
		}
	}
	// Check Elio gather routing across the graph on WebGL2.
	if cg.Passes[0].ResolvedBackend != "webgl2-gather-fragment" ||
		cg.Passes[1].ResolvedBackend != "webgl2-gather-fragment" ||
		cg.Passes[2].ResolvedBackend != "kuda-cpu-wasm32-simd128" ||
		cg.Passes[3].ResolvedBackend != "webgl2-gather-fragment" {
		t.Fatalf("unexpected WebGL2 pass routing: %+v", cg.Passes)
	}
	if cg.SavedBytes == 0 {
		t.Fatalf("expected transient buffer aliasing savings > 0, got unaliased=%d aliased=%d",
			cg.UnaliasedBytes, cg.AliasedBytes)
	}
	t.Logf("FrameGraph sealed=%s... unaliased=%dB aliased=%dB saved=%dB",
		cg.SealedArtifactDigest[:16], cg.UnaliasedBytes, cg.AliasedBytes, cg.SavedBytes)

	// Encode and execute real /gpu binary command stream on MockGPU
	var enc gfx3d.GPUCommandEncoder
	var gpu gfx3d.MockGPU
	rec, err := EncodeMLComputeStream(&enc, MLDispatchConfig{
		QRows: 4096, QCols: 1024, M: 256, N: 256, K: 256,
	}, &gpu)
	if err != nil {
		t.Fatalf("EncodeMLComputeStream: %v", err)
	}
	if rec.BuffersCreated != 9 || rec.Dispatches != 2 || rec.Submissions != 1 || gpu.InPass {
		t.Fatalf("unexpected MockGPU receipt: rec=%+v gpu.InPass=%v", rec, gpu.InPass)
	}
	t.Logf("MockGPU /gpu stream executed: %d bufs, %d bytes uploaded, %d cmds, %d dispatches, %d submit",
		rec.BuffersCreated, rec.BytesUploaded, rec.CommandsRun, rec.Dispatches, rec.Submissions)
}

func TestGPUMLReferenceParityVsAVX2(t *testing.T) {
	arena := NewArena(4 * 1024 * 1024)
	rng := NewPhilox4x32(0x69504D4C)

	// 1. Q8_0 Block-32 GPU packed u32 reference vs AVX2 Q8_0MatVec (< 1e-5)
	const qRows, qCols = 256, 512
	wFP32 := make([]float32, qRows*qCols)
	x := make([]float32, qCols)
	rng.FillNormalF32(wFP32)
	rng.FillNormalF32(x)
	qw, err := QuantizeQ8_0(wFP32, qRows, qCols, arena)
	if err != nil {
		t.Fatal(err)
	}
	packedQs, scales, err := PackQ8_0ForGPU(qw)
	if err != nil {
		t.Fatal(err)
	}
	yAVX := make([]float32, qRows)
	yGPU := make([]float32, qRows)
	if err := Q8_0MatVec(yAVX, qw, x); err != nil {
		t.Fatal(err)
	}
	if err := RefGPUQ8_0MatVec(yGPU, packedQs, scales, x, qRows, qCols); err != nil {
		t.Fatal(err)
	}
	maxQ8Err := 0.0
	for i := range yAVX {
		if d := math.Abs(float64(yAVX[i] - yGPU[i])); d > maxQ8Err {
			maxQ8Err = d
		}
	}
	if maxQ8Err >= 1e-4 {
		t.Fatalf("Q8_0 GPU unpack ref vs AVX2 max_err = %e >= 1e-4", maxQ8Err)
	}
	t.Logf("Q8_0 %dx%d GPU-ref vs AVX2 max_err = %.3e", qRows, qCols, maxQ8Err)

	// 2. SGEMM tiled GPU reference vs AVX2 SGEMM (< 1e-5)
	const m, n, k = 64, 64, 64
	a := make([]float32, m*k)
	b := make([]float32, k*n)
	cAVX := make([]float32, m*n)
	cGPU := make([]float32, m*n)
	rng.FillUniformF32(a)
	rng.FillUniformF32(b)
	for i := range cAVX {
		v := rng.Float32() - 0.5
		cAVX[i], cGPU[i] = v, v
	}
	if err := SGEMM(false, false, m, n, k, 1.25, a, k, b, n, 0.5, cAVX, n, arena); err != nil {
		t.Fatal(err)
	}
	if err := RefGPUSGEMM(m, n, k, 1.25, a, b, 0.5, cGPU); err != nil {
		t.Fatal(err)
	}
	maxSGErr := 0.0
	maxSGMag := 0.0
	for i := range cAVX {
		if m := math.Abs(float64(cAVX[i])); m > maxSGMag {
			maxSGMag = m
		}
		if d := math.Abs(float64(cAVX[i] - cGPU[i])); d > maxSGErr {
			maxSGErr = d
		}
	}
	if maxSGErr >= 1e-5 {
		t.Fatalf("SGEMM GPU-ref vs AVX2 max_err = %e >= 1e-5", maxSGErr)
	}
	t.Logf("SGEMM %dx%dx%d GPU-ref vs AVX2 max_err = %.3e (max_mag=%.3f, rel=%.3e)",
		m, n, k, maxSGErr, maxSGMag, maxSGErr/math.Max(1, maxSGMag))
}
