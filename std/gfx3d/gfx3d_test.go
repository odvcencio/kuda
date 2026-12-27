package gfx3d

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	jsbridge "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
)

const parityEps = 1e-5

func findFTLC() string {
	if p := strings.TrimSpace(os.Getenv("FTLC")); p != "" {
		if p == "none" {
			return ""
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func findNode() string {
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	return ""
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func TestNoParserImportsInRuntimePackage(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list imports: %v\n%s", err, string(out))
	}
	for _, imp := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(imp, "gotreesitter") || strings.Contains(imp, "grammargen") || strings.Contains(imp, "emit/") {
			t.Fatalf("std/gfx3d runtime package must stay decoupled from parsers/emitters, found import %q", imp)
		}
	}
}

func TestSceneGraphAndCameraFrustum(t *testing.T) {
	var sg SceneGraph
	root, err := sg.AddNode("root", -1, Transform{
		Translation: Vec3f{X: 2, Y: 0, Z: 0},
		Rotation:    Quat{W: 1},
		Scale:       Vec3f{X: 1, Y: 1, Z: 1},
	}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	child, err := sg.AddNode("child", root, Transform{
		Translation: Vec3f{X: 3, Y: 4, Z: 5},
		Rotation:    Quat{W: 1},
		Scale:       Vec3f{X: 2, Y: 2, Z: 2},
	}, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	sg.UpdateWorldMatrices()
	wm := sg.Nodes[child].World
	if wm[12] != 5 || wm[13] != 4 || wm[14] != 5 || wm[0] != 2 {
		t.Fatalf("unexpected child world matrix: %+v", wm)
	}
	if _, err := sg.AddNode("bad", 99, IdentityTransform(), 0, 0); err == nil {
		t.Fatal("expected error for invalid parent index")
	}

	cam := Camera{
		Eye:    Vec3f{X: 0, Y: 2, Z: 10},
		Target: Vec3f{X: 0, Y: 0, Z: 0},
		Up:     Vec3f{X: 0, Y: 1, Z: 0},
		FovY:   float32(math.Pi / 3.0),
		Aspect: 16.0 / 9.0,
		Near:   1.0,
		Far:    100.0,
	}
	_, fr := cam.ExtractFrustum()
	// Origin is clearly inside the frustum on all 6 planes.
	for p := 0; p < 6; p++ {
		if d := fr.SignedExtent(p, Vec3f{}, Vec3f{1, 1, 1}); d < 0 {
			t.Fatalf("origin culled unexpectedly on plane %d: %g", p, d)
		}
	}
	// Point behind camera must fail near plane.
	if d := fr.SignedExtent(4, Vec3f{X: 0, Y: 0, Z: 50}, Vec3f{1, 1, 1}); d >= 0 {
		t.Fatalf("point behind camera should be culled, got signed extent %g", d)
	}
}

func TestZeroAllocAndDualModeParity(t *testing.T) {
	aDef := NewArena()
	aPure := NewArena()
	aDef.Init(DefaultSeed)
	aPure.Init(DefaultSeed)

	allocs := testing.AllocsPerRun(5, func() {
		aDef.StepFrame(7)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/frame on %s, got %.2f", BackendMode(), allocs)
	}

	for _, f := range []uint32{0, 17, 499} {
		aDef.Init(DefaultSeed)
		aPure.Init(DefaultSeed)
		v1 := aDef.StepFrame(f)
		v2 := aPure.StepFramePureGo(f)
		if v1 != v2 || aDef.Stats != aPure.Stats {
			t.Fatalf("frame %d stats mismatch: %d/%+v vs %d/%+v", f, v1, aDef.Stats, v2, aPure.Stats)
		}
		assertU32Eq(t, "VisBits", aDef.VisBits[:], aPure.VisBits[:])
		assertU32Eq(t, "VisibleIDs", aDef.VisibleIDs[:v1], aPure.VisibleIDs[:v2])
		assertU32Eq(t, "DrawCmds", aDef.DrawCmds[:v1*4], aPure.DrawCmds[:v2*4])
		assertF32Parity(t, "BVHNodes", aDef.BVHNodes[:], aPure.BVHNodes[:], 0)
		assertF32Parity(t, "SkinMats", aDef.SkinMats[:], aPure.SkinMats[:], 0)
		assertF32Parity(t, "NormalMats", aDef.NormalMats[:], aPure.NormalMats[:], 0)
		assertF32Parity(t, "UniformArena", aDef.UniformArena[:v1*UniformFloats], aPure.UniformArena[:v2*UniformFloats], 0)
	}
}

func TestCrossTargetFTLCAndWasmParityAndFacts(t *testing.T) {
	ftlcPath := findFTLC()
	if ftlcPath == "" {
		t.Skip("ftlc unavailable")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "scene_native")
	factsPath := filepath.Join(tmp, "facts.json")
	snap0 := filepath.Join(tmp, "snap0.bin")
	snap499 := filepath.Join(tmp, "snap499.bin")

	cmd := exec.Command(ftlcPath, "-std=gnu23", "-O3", "-march=native", "-Wall", "-Wextra",
		"--cache=off", "--facts="+factsPath,
		filepath.Join("c23", "scene_kernels.c"),
		filepath.Join("c23", "native_main.c"),
		"-o", bin,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, string(out))
	}

	// Verify ftlc --facts: zero heap allocations on all 11 kernel functions + vectorized loops present.
	rawFacts, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Functions []struct {
			Name      string `json:"name"`
			At        string `json:"at"`
			Runtime   bool   `json:"runtime"`
			Allocates any    `json:"allocates"`
			Syscall   any    `json:"syscall"`
			Loops     []struct {
				Vectorized bool `json:"vectorized"`
			} `json:"loops"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &doc); err != nil {
		t.Fatal(err)
	}
	kernelCount, vecCount := 0, 0
	for _, fn := range doc.Functions {
		if fn.Runtime || !strings.Contains(fn.At, "scene_kernels.c") {
			continue
		}
		kernelCount++
		if fn.Allocates != nil {
			t.Fatalf("kernel %s allocates: %v", fn.Name, fn.Allocates)
		}
		if fn.Syscall != nil {
			t.Fatalf("kernel %s syscalls: %v", fn.Name, fn.Syscall)
		}
		for _, lp := range fn.Loops {
			if lp.Vectorized {
				vecCount++
			}
		}
	}
	if kernelCount < 10 || vecCount < 6 {
		t.Fatalf("unexpected ftlc facts counts: kernels=%d vectorized_loops=%d", kernelCount, vecCount)
	}

	if out, err := exec.Command(bin, snap0, snap499).CombinedOutput(); err != nil {
		t.Fatalf("native exec: %v\n%s", err, string(out))
	}

	arena := NewArena()
	for _, tc := range []struct {
		frame uint32
		path  string
	}{{0, snap0}, {499, snap499}} {
		arena.Init(DefaultSeed)
		vis := arena.StepFrame(tc.frame)
		checkSnapshot(t, arena, vis, tc.frame, tc.path)
	}

	// Build freestanding wasm32+simd128 if zig is present and confirm 0 imports & numerical parity in node.
	if zig, err := exec.LookPath("zig"); err == nil {
		wasmPath := filepath.Join(tmp, "scene_kernels.wasm")
		wc := exec.Command(zig, "cc", "-std=gnu2x", "--target=wasm32-freestanding", "-nostdlib",
			"-msimd128", "-O3", "-Wl,--no-entry", "-Wl,--strip-all",
			filepath.Join("c23", "scene_kernels.c"), "-o", wasmPath)
		wc.Env = append(os.Environ(), "TMPDIR="+tmp)
		if out, err := wc.CombinedOutput(); err != nil {
			t.Fatalf("zig wasm32: %v\n%s", err, string(out))
		}
		if node := findNode(); node != "" {
			js := `
const fs = require("node:fs");
const wasmBytes = fs.readFileSync(process.argv[1]);
const snap0 = fs.readFileSync(process.argv[2]);
const mod = new WebAssembly.Module(wasmBytes);
if (WebAssembly.Module.imports(mod).length !== 0) throw new Error("wasm imports != 0");
const inst = new WebAssembly.Instance(mod, {});
const e = inst.exports;
e.scene_init(0x474F5358);
const vis = e.scene_step_frame(0) >>> 0;
const dv = new DataView(snap0.buffer, snap0.byteOffset, snap0.byteLength);
if (vis !== dv.getUint32(8, true)) throw new Error("vis mismatch " + vis);
const skinPtr = e.scene_ptr_skin_mats() >>> 0;
const skinWasm = new Float32Array(e.memory.buffer, skinPtr, 16384 * 16);
const skinOff = 16 + 32 + 32768 * 32 + 512 * 4 + vis * 4;
let maxErr = 0;
for (let i = 0; i < 16384 * 16; i++) {
  const err = Math.abs(skinWasm[i] - dv.getFloat32(skinOff + i * 4, true));
  if (err > maxErr) maxErr = err;
}
if (maxErr > 0) throw new Error("wasm vs native skin maxErr=" + maxErr);
console.log("WASM_NATIVE_PARITY_OK raw=" + wasmBytes.byteLength + " vis=" + vis + " maxErr=" + maxErr);
`
			out, err := exec.Command(node, "-e", js, wasmPath, snap0).CombinedOutput()
			if err != nil {
				t.Fatalf("node wasm parity: %v\n%s", err, string(out))
			}
			if !strings.Contains(string(out), "WASM_NATIVE_PARITY_OK") {
				t.Fatalf("unexpected node output: %s", string(out))
			}
		}
	}
}

func TestBaseColorTextureRequiresFreeWGSLBindings(t *testing.T) {
	prog := DefaultPBRShaderProgram("palette", ModBaseColorTexture, false)
	for _, target := range []ShaderTarget{TargetGLSL300ES, TargetGLSL450, TargetMSL} {
		if _, err := CompileShader(prog, target); err == nil {
			t.Errorf("silently omitted base color texture on %s", target)
		}
	}
	for _, binding := range []uint32{1, 2} {
		prog.Uniforms[1].Binding = binding
		if _, err := CompileShader(prog, TargetWGSL); err == nil {
			t.Errorf("accepted uniform at reserved material binding %d", binding)
		}
	}
}

func TestShaderMultiTargetEmissionKeywordsLayoutAndRealValidators(t *testing.T) {
	// 1. Reserved keyword collision gate rejects before emission.
	for _, bad := range []string{"kernel", "sample", "layout", "match", "in", "out", "gl_Pos", "kd_x"} {
		if err := CheckShaderIdentifier(bad); err == nil {
			t.Fatalf("expected reserved keyword/prefix %q to be rejected", bad)
		}
	}

	// 2. Metal vs std140 tail-drift gate catches unpadded vec3f followed by scalar/struct end.
	drifting := UniformBlockSpec{
		Name: "DriftBlock",
		Fields: []UniformField{
			{Name: "dir", Type: STVec3f},
			{Name: "intensity", Type: STFloat},
		},
	}
	if _, err := VerifyUniformParity(drifting); err == nil {
		t.Fatal("expected VerifyUniformParity to catch vec3f+float std140 (offset 12) vs Metal (offset 16) drift")
	}

	// 3. Emit full PBR shader with tree-shaken lighting + cinema modules and SpecularMRT.
	prog := DefaultPBRShaderProgram("hero_pbr", ModLighting|ModCinema, true)
	bundle, err := CompileShader(prog)
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}
	if len(bundle.Artifacts) != 4 || len(bundle.BundleHash) != 64 {
		t.Fatalf("unexpected bundle: artifacts=%d hash=%q", len(bundle.Artifacts), bundle.BundleHash)
	}
	for _, tgt := range AllShaderTargets() {
		art := bundle.Artifacts[tgt]
		if art.SpecularMRT == nil {
			t.Fatalf("missing SpecularMRT variant for %s", tgt)
		}
	}
	if !strings.Contains(bundle.Artifacts[TargetWGSL].Source, "kd_eval_lighting") ||
		!strings.Contains(bundle.Artifacts[TargetWGSL].Source, "kd_cinema_aces") ||
		!strings.Contains(bundle.Artifacts[TargetMSL].SpecularMRT.Source, "[[color(1)]]") {
		t.Fatal("missing lighting/cinema/SpecularMRT output")
	}

	// Tree-shaking: omitting modules strips lighting & cinema code completely.
	bare, err := CompileShader(DefaultPBRShaderProgram("bare_pbr", 0, false), TargetWGSL)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bare.Artifacts[TargetWGSL].Source, "kd_eval_lighting") ||
		strings.Contains(bare.Artifacts[TargetWGSL].Source, "kd_cinema_aces") {
		t.Fatal("tree-shaking failed: lighting/cinema emitted when flags=0")
	}

	// 4. Validate real WGSL with naga & real GLSL 450 / 300 es with glslangValidator!
	tmp := t.TempDir()
	if naga, err := exec.LookPath("naga"); err == nil {
		wgslFile := filepath.Join(tmp, "hero.wgsl")
		mrtFile := filepath.Join(tmp, "hero_mrt.wgsl")
		_ = os.WriteFile(wgslFile, []byte(bundle.Artifacts[TargetWGSL].Source), 0o600)
		_ = os.WriteFile(mrtFile, []byte(bundle.Artifacts[TargetWGSL].SpecularMRT.Source), 0o600)
		for _, f := range []string{wgslFile, mrtFile} {
			if out, err := exec.Command(naga, f).CombinedOutput(); err != nil {
				t.Fatalf("naga rejected %s: %v\n%s", f, err, string(out))
			}
		}
	}
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		es := bundle.Artifacts[TargetGLSL300ES]
		v450 := bundle.Artifacts[TargetGLSL450]
		files := []struct {
			name string
			src  string
			args []string
		}{
			{"hero_es.vert", es.Vertex, nil},
			{"hero_es.frag", es.Fragment, nil},
			{"hero_es_mrt.frag", es.SpecularMRT.Fragment, nil},
			{"hero_vk.vert", v450.Vertex, []string{"-V"}},
			{"hero_vk.frag", v450.Fragment, []string{"-V"}},
			{"hero_vk_mrt.frag", v450.SpecularMRT.Fragment, []string{"-V"}},
		}
		spirvVal, _ := exec.LookPath("spirv-val")
		for _, tc := range files {
			p := filepath.Join(tmp, tc.name)
			_ = os.WriteFile(p, []byte(tc.src), 0o600)
			args := append([]string{"-S", strings.TrimPrefix(filepath.Ext(tc.name), ".")}, tc.args...)
			var spvOut string
			if len(tc.args) > 0 {
				spvOut = p + ".spv"
				args = append(args, "-o", spvOut)
			}
			args = append(args, p)
			if out, err := exec.Command(glslang, args...).CombinedOutput(); err != nil {
				t.Fatalf("glslangValidator rejected %s: %v\n%s\nSRC:\n%s", tc.name, err, string(out), tc.src)
			}
			if spvOut != "" && spirvVal != "" {
				if out, err := exec.Command(spirvVal, spvOut).CombinedOutput(); err != nil {
					t.Fatalf("spirv-val rejected %s: %v\n%s", spvOut, err, string(out))
				}
			}
		}
	}
}

func TestElioGatherProfileAndFrameGraphAliasing(t *testing.T) {
	// 1. Valid gather kernel emits #version 300 es fragment shader validated by glslangValidator.
	validGather := ComputeKernelIR{
		Name:          "tonemap_gather",
		WorkgroupSize: 64,
		Reads:         []string{"hdr_color"},
		Uniforms: []UniformField{
			{Name: "exposure", Type: STFloat},
			{Name: "gamma", Type: STFloat},
			{Name: "bias", Type: STFloat},
			{Name: "pad0", Type: STFloat},
		},
		Outputs: []GatherOutput{
			{Name: "ldr_out", Type: STVec4f, Format: GatherRGBA16F, Expr: "kd_fetch(hdr_color, hdr_color_w, kd_gid) * u_gather.exposure"},
		},
	}
	gl := LowerGatherKernel(validGather)
	if !gl.Qualifies || gl.Backend != "webgl2-gather-fragment" || gl.BytesPerPixel != 8 {
		t.Fatalf("expected qualifying gather kernel, got %+v", gl)
	}
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		p := filepath.Join(t.TempDir(), "gather.frag")
		_ = os.WriteFile(p, []byte(gl.FragmentShader), 0o600)
		if out, err := exec.Command(glslang, "-S", "frag", p).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator rejected gather shader: %v\n%s\n%s", err, string(out), gl.FragmentShader)
		}
	}

	// 2. Reject every non-gather rule (1..6) and route to Kuda CPU wasm32+simd128 fallback.
	badCases := []struct {
		name string
		rule int
		k    ComputeKernelIR
	}{
		{"shared", 1, ComputeKernelIR{Name: "k1", UsesSharedMem: true, Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
		{"barrier", 2, ComputeKernelIR{Name: "k2", UsesBarriers: true, Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
		{"atomic", 3, ComputeKernelIR{Name: "k3", UsesAtomics: true, Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
		{"scatter", 4, ComputeKernelIR{Name: "k4", WritesNonGID: true, Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
		{"alias_rw", 4, ComputeKernelIR{Name: "k4b", Reads: []string{"buf"}, Outputs: []GatherOutput{{Name: "buf", Type: STVec4f}}}},
		{"bw_limit", 5, ComputeKernelIR{Name: "k5", Outputs: []GatherOutput{
			{Name: "o1", Type: STVec4f, Format: GatherRGBA32F},
			{Name: "o2", Type: STVec4f, Format: GatherRGBA32F},
			{Name: "o3", Type: STVec4f, Format: GatherRGBA32F},
		}}},
		{"reserved", 6, ComputeKernelIR{Name: "sample", Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
		{"std140_drift", 6, ComputeKernelIR{Name: "k6b", Uniforms: []UniformField{{Name: "exposure", Type: STFloat}}, Outputs: []GatherOutput{{Name: "o1", Type: STVec4f}}}},
	}
	for _, bc := range badCases {
		res := LowerGatherKernel(bc.k)
		if res.Qualifies || res.Backend != "kuda-cpu-wasm32-simd128" {
			t.Fatalf("case %s should fall back to CPU wasm32+simd128, got %+v", bc.name, res)
		}
		found := false
		for _, d := range res.Diagnostics {
			if d.Rule == bc.rule {
				found = true
			}
		}
		if !found {
			t.Fatalf("case %s expected rule %d diagnostic, got %+v", bc.name, bc.rule, res.Diagnostics)
		}
	}

	// 3. Multi-pass FrameGraph DAG: topological sort, automatic gather/CPU routing, buffer aliasing!
	fg := NewFrameGraph("gosx_frame")
	_ = fg.AddBuffer(BufferDesc{Name: "skin_buf", SizeBytes: 1 << 20})
	_ = fg.AddBuffer(BufferDesc{Name: "bvh_buf", SizeBytes: 1 << 20})
	_ = fg.AddBuffer(BufferDesc{Name: "cull_buf", SizeBytes: 1 << 20})
	_ = fg.AddBuffer(BufferDesc{Name: "hdr_buf", SizeBytes: 1 << 20})
	_ = fg.AddBuffer(BufferDesc{Name: "backbuf", SizeBytes: 1 << 20, External: true})

	// Deliberately add passes out-of-order to verify topological sort.
	_ = fg.AddPass(PassDesc{Name: "present", Kind: PassRender, Reads: []string{"hdr_buf"}, Writes: []string{"backbuf"}})
	_ = fg.AddPass(PassDesc{Name: "tonemap", Kind: PassCompute, Reads: []string{"cull_buf"}, Writes: []string{"hdr_buf"}, Kernel: &validGather})
	atomicCull := ComputeKernelIR{Name: "frustum_cull", UsesAtomics: true, Outputs: []GatherOutput{{Name: "visible", Type: STVec4f}}}
	_ = fg.AddPass(PassDesc{Name: "cull", Kind: PassCompute, Reads: []string{"bvh_buf"}, Writes: []string{"cull_buf"}, Kernel: &atomicCull})
	_ = fg.AddPass(PassDesc{Name: "bvh_refit", Kind: PassCompute, Reads: []string{"skin_buf"}, Writes: []string{"bvh_buf"}})
	_ = fg.AddPass(PassDesc{Name: "skinning", Kind: PassCompute, Writes: []string{"skin_buf"}})

	cg, err := fg.Compile(true)
	if err != nil {
		t.Fatalf("FrameGraph.Compile: %v", err)
	}
	wantOrder := []string{"skinning", "bvh_refit", "cull", "tonemap", "present"}
	for i, w := range wantOrder {
		if cg.Passes[i].Name != w {
			t.Fatalf("pass[%d] = %q, want %q", i, cg.Passes[i].Name, w)
		}
	}
	if cg.Passes[2].Kind != PassCPUSimdFallback {
		t.Fatalf("atomic cull should route to CPU fallback, got %s", cg.Passes[2].Kind)
	}
	if cg.Passes[3].Kind != PassGatherFragment {
		t.Fatalf("tonemap should route to gather-fragment, got %s", cg.Passes[3].Kind)
	}
	if cg.SavedBytes == 0 || cg.AliasedBytes >= cg.UnaliasedBytes {
		t.Fatalf("expected buffer aliasing savings: unaliased=%d aliased=%d saved=%d",
			cg.UnaliasedBytes, cg.AliasedBytes, cg.SavedBytes)
	}
	if len(cg.SealedArtifactDigest) != 64 {
		t.Fatalf("invalid SealedArtifactDigest: %q", cg.SealedArtifactDigest)
	}
}

func TestPlan9GPUStreamMockAndLiveNodeCapBridge(t *testing.T) {
	// 1. Encode binary /gpu frame stream and verify against hermetic MockGPU.
	var enc GPUCommandEncoder
	enc.BeginComputePass()
	enc.Dispatch(256, 1, 1)
	enc.EndPass()
	enc.BeginRenderPass(1, 0, 0xFF101010)
	enc.SetPipeline(2)
	enc.SetBindGroup(0, 3)
	enc.SetVertexBuffer(0, 4, 0, 128)
	enc.Draw(36, 100, 0, 0)
	enc.EndPass()
	enc.Submit()

	stream := enc.Bytes()
	var mock MockGPU
	ops, err := mock.Execute(stream)
	if err != nil {
		t.Fatalf("MockGPU.Execute: %v", err)
	}
	if ops != 10 || mock.ComputePasses != 1 || mock.RenderPasses != 1 || mock.DrawCalls != 1 || mock.Dispatches != 1 || mock.Submissions != 1 {
		t.Fatalf("unexpected MockGPU stats: ops=%d %+v", ops, mock)
	}

	// 2. Verify byte-for-byte wire compatibility against emit/js's real Plan 9 /gpu Fid slab in Node v26!
	node := findNode()
	if node == "" {
		t.Skip("node unavailable")
	}
	mod := ir.NewModule("gfx3d_gpu_test")
	mod.Caps = append(mod.Caps, &ir.CapDecl{Name: "GpuTree", MountPath: "/gpu"})
	bridgeJS, err := jsbridge.EmitCapBridge(mod, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}

	tmp := t.TempDir()
	bridgePath := filepath.Join(tmp, "bridge.mjs")
	streamPath := filepath.Join(tmp, "cmd.bin")
	_ = os.WriteFile(bridgePath, bridgeJS, 0o600)
	_ = os.WriteFile(streamPath, stream, 0o600)

	realMJS := `
import fs from "node:fs";
import { createCapBridge } from "` + bridgePath + `";
const cmdBytes = fs.readFileSync("` + streamPath + `");
const log = { writes: 0, draws: 0, dispatches: 0, submits: 0, destroyed: 0 };
const dev = {
  queue: {
    writeBuffer(_buf, _off, ab, _ptr, len) {
      if (!(ab instanceof ArrayBuffer)) throw new Error("not zero-copy ArrayBuffer");
      log.writes++; if (len !== 128) throw new Error("bad write len " + len);
    },
    submit(cmds) { log.submits += cmds.length; },
  },
  createBuffer() { return { destroy() { log.destroyed++; } }; },
  createTexture() { return { createView() { return { destroy() { log.destroyed++; } }; } }; },
  createCommandEncoder() {
    return {
      beginRenderPass() {
        return {
          setPipeline() {}, setBindGroup() {}, setVertexBuffer() {},
          draw(v, inst) { log.draws++; if (v !== 36 || inst !== 100) throw new Error("bad draw " + v + "/" + inst); },
          end() {},
        };
      },
      beginComputePass() {
        return {
          dispatchWorkgroups(x) { log.dispatches++; if (x !== 256) throw new Error("bad dispatch " + x); },
          end() {},
        };
      },
      finish() { return {}; },
    };
  },
};
const mem = new WebAssembly.Memory({ initial: 1 });
const u8 = new Uint8Array(mem.buffer);
const dv = new DataView(mem.buffer);
// Pre-open Fid slots: 1=view, 2=pipeline, 3=bindGroup, 4=vertex/uniform buf, 5=cmdDev
const br = createCapBridge({ memory: mem, gpuDevice: dev });
// Desc for TextureView (kind=20)
dv.setUint32(64, 0, true); dv.setUint32(68, 1, true);
const fView = br.imports.p9_gpu.open(0, 20, 64, 8);
const fDev  = br.mountGPU(dev, []);
// Create uniform/vertex buffer via p9_gpu.open(kind=16) and write 128B zero-copy
dv.setUint32(80, 128, true); dv.setUint32(84, 0x48, true);
const fBuf = br.imports.p9_gpu.open(0, 16, 80, 8);
br.imports.p9_gpu.write(fBuf, 1024, 128, 0);
// Patch stream's viewFid/bufFid to allocated fView/fBuf
u8.set(cmdBytes, 256);
// cmd layout: [0]=comp,[1..4]=disp,[5]=end,[6..8]=beginRender(view@7),[9..10]=pipe,[11..12]=bg,[13..16]=vb(buf@14)
dv.setUint32(256 + 7 * 4, fView, true);
dv.setUint32(256 + 14 * 4, fBuf, true);
const executed = br.imports.p9_gpu.write(fDev, 256, cmdBytes.byteLength, 0);
if (executed !== 10 || log.writes !== 1 || log.dispatches !== 1 || log.draws !== 1 || log.submits !== 1) {
  throw new Error("unexpected gpu log: executed=" + executed + " " + JSON.stringify(log));
}
br.imports.p9_gpu.close(fBuf);
br.imports.p9_gpu.close(fView);
br.imports.p9_gpu.close(fDev);
if (br.stats().activeHandles !== 0 || log.destroyed !== 2) {
  throw new Error("handle leak: " + JSON.stringify(br.stats()) + " destroyed=" + log.destroyed);
}
console.log("NODE_GPU_BRIDGE_OK");
`
	runnerPath := filepath.Join(tmp, "run.mjs")
	_ = os.WriteFile(runnerPath, []byte(realMJS), 0o600)
	out, err := exec.Command(node, runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node /gpu bridge test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "NODE_GPU_BRIDGE_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}

func checkSnapshot(t *testing.T, a *SceneArena, visGo, expectedFrame uint32, snapPath string) {
	t.Helper()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	rdU32 := func(off, n int) ([]uint32, int) {
		out := make([]uint32, n)
		for i := 0; i < n; i++ {
			out[i] = binary.LittleEndian.Uint32(raw[off+i*4:])
		}
		return out, off + n*4
	}
	rdF32 := func(off, n int) ([]float32, int) {
		out := make([]float32, n)
		for i := 0; i < n; i++ {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[off+i*4:]))
		}
		return out, off + n*4
	}
	hdr, off := rdU32(0, 4)
	if hdr[0] != 0x534E4150 || hdr[1] != expectedFrame || hdr[2] != visGo {
		t.Fatalf("snapshot hdr mismatch: %v vs frame=%d vis=%d", hdr, expectedFrame, visGo)
	}
	vis := int(visGo)
	_, off = rdF32(off, 4)
	_, off = rdF32(off, 4)
	bvh, off := rdF32(off, NumBVHNodes*8)
	bits, off := rdU32(off, VisWords)
	ids, off := rdU32(off, vis)
	skin, off := rdF32(off, NumJoints*16)
	norm, off := rdF32(off, NumJoints*12)
	uni, off := rdF32(off, vis*UniformFloats)
	cmd, _ := rdU32(off, vis*4)
	assertU32Eq(t, "Native.VisBits", a.VisBits[:], bits)
	assertU32Eq(t, "Native.VisibleIDs", a.VisibleIDs[:vis], ids)
	assertU32Eq(t, "Native.DrawCmds", a.DrawCmds[:vis*4], cmd)
	assertF32Parity(t, "Native.BVHNodes", a.BVHNodes[:], bvh, parityEps)
	assertF32Parity(t, "Native.SkinMats", a.SkinMats[:], skin, parityEps)
	assertF32Parity(t, "Native.NormalMats", a.NormalMats[:], norm, parityEps)
	assertF32Parity(t, "Native.UniformArena", a.UniformArena[:vis*UniformFloats], uni, parityEps)
}

func assertU32Eq(t *testing.T, label string, a, b []uint32) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s len %d != %d", label, len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("%s[%d]: %d != %d", label, i, a[i], b[i])
		}
	}
}

func assertF32Parity(t *testing.T, label string, a, b []float32, eps float64) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s len %d != %d", label, len(a), len(b))
	}
	for i := range a {
		d := math.Abs(float64(a[i]) - float64(b[i]))
		if math.IsNaN(d) || d > eps {
			t.Fatalf("%s[%d]: %g vs %g (|diff|=%g > %g)", label, i, a[i], b[i], d, eps)
		}
	}
}

func BenchmarkGfx3DStepFrame(b *testing.B) {
	a := NewArena()
	a.Init(DefaultSeed)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.StepFrame(uint32(i % 500))
	}
}
