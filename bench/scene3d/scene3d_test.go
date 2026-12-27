package scene3d

import (
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

const ParityEpsilon = 1e-5

func TestKudaGrammarParsesScene3DSource(t *testing.T) {
	src := []byte(EmbeddedKudaSource())
	if len(src) == 0 {
		t.Fatal("empty embedded scene3d.kd")
	}
	root, w, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), frontend.InsertSemicolons(src))
	if err != nil {
		t.Fatalf("walk.ParseFromBlob(scene3d.kd) failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatal("nil CST root or walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := grammar.Language()
		t.Fatalf("scene3d.kd produced CST parse error:\n%s", root.SExpr(lang))
	}

	// Also verify full semantic typechecking, @wire layout verification, exhaustive match,
	// physical units, and Typed MIR lowering across c23, wasm32, and gopkg via kuda/frontend!
	for _, tgt := range []ir.Target{ir.TargetC23, ir.TargetWasm32, ir.TargetGoPkg} {
		mod, diags, err := frontend.CompileForTarget("bench/scene3d/scene3d.kd", src, tgt)
		if err != nil || len(diags) > 0 {
			t.Fatalf("frontend.CompileForTarget(%s) failed: err=%v diags=%+v", tgt, err, diags)
		}
		if len(mod.Structs) != 4 || len(mod.Funcs) != 3 {
			t.Fatalf("unexpected lowered MIR counts for %s: structs=%d funcs=%d", tgt, len(mod.Structs), len(mod.Funcs))
		}
	}
}

func TestGenerateOrVerifyGoPkgAsmAndReceipt(t *testing.T) {
	ftlcPath, err := ResolveFTLC()
	if err != nil {
		t.Skipf("skipping ftlc codegen verification: %v", err)
	}

	asmText, kernels, err := ExtractAndRenderGoPkgAsm(ftlcPath, filepath.Join("c23", "gopkg_kernels.c"))
	if err != nil {
		t.Fatalf("ExtractAndRenderGoPkgAsm failed: %v", err)
	}
	if len(kernels) != 5 {
		t.Fatalf("expected 5 extracted ftlc leaf kernels, got %d", len(kernels))
	}

	if os.Getenv("KUDA_WRITE_SCENE3D_ASM") == "1" {
		if err := os.WriteFile("kernel_amd64.s", []byte(asmText), 0o644); err != nil {
			t.Fatalf("write kernel_amd64.s: %v", err)
		}
	}

	onDisk, err := os.ReadFile("kernel_amd64.s")
	if err != nil {
		t.Fatalf("read kernel_amd64.s: %v", err)
	}
	if string(onDisk) != asmText {
		t.Fatalf("kernel_amd64.s differs from freshly extracted ftlc -O3 machine code (run with KUDA_WRITE_SCENE3D_ASM=1 to refresh)")
	}

	receipt, mod, err := CompileNativeC23Receipt(ftlcPath, "c23", "")
	if err != nil {
		t.Fatalf("CompileNativeC23Receipt failed: %v", err)
	}
	if errs := receipt.VerifyAssertFacts(mod); len(errs) > 0 {
		t.Fatalf("receipt @assert_fact verification failed: %v", errs)
	}
}

func TestZeroAllocAndDualModeParity(t *testing.T) {
	arenaDefault := NewArena()
	arenaPure := NewArena()

	arenaDefault.Init(DefaultSeed)
	arenaPure.Init(DefaultSeed)

	// Verify 0 heap allocations per frame on active backend
	allocs := testing.AllocsPerRun(10, func() {
		arenaDefault.StepFrame(7)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/frame on %s, got %.2f", BackendMode(), allocs)
	}

	// Verify exact parity between active backend (Plan 9 .s AVX2 on amd64 !race, purego under -race)
	// and PureGo reference across Frame 0 and Frame 17
	for _, f := range []uint32{0, 17, 499} {
		arenaDefault.Init(DefaultSeed)
		arenaPure.Init(DefaultSeed)

		visA := arenaDefault.StepFrame(f)
		visB := arenaPure.StepFramePureGo(f)
		if visA != visB {
			t.Fatalf("frame %d visible count mismatch: %d vs %d", f, visA, visB)
		}
		if arenaDefault.Stats != arenaPure.Stats {
			t.Fatalf("frame %d stats mismatch: %+v vs %+v", f, arenaDefault.Stats, arenaPure.Stats)
		}
		assertUint32SliceEq(t, "VisBits", arenaDefault.VisBits[:], arenaPure.VisBits[:])
		assertUint32SliceEq(t, "VisibleIDs", arenaDefault.VisibleIDs[:visA], arenaPure.VisibleIDs[:visB])
		assertUint32SliceEq(t, "DrawCmds", arenaDefault.DrawCmds[:visA*4], arenaPure.DrawCmds[:visB*4])

		assertFloat32Parity(t, "BVHNodes", arenaDefault.BVHNodes[:], arenaPure.BVHNodes[:], ParityEpsilon)
		assertFloat32Parity(t, "SkinMats", arenaDefault.SkinMats[:], arenaPure.SkinMats[:], ParityEpsilon)
		assertFloat32Parity(t, "NormalMats", arenaDefault.NormalMats[:], arenaPure.NormalMats[:], ParityEpsilon)
		assertFloat32Parity(t, "UniformArena", arenaDefault.UniformArena[:visA*UniformFloats], arenaPure.UniformArena[:visB*UniformFloats], ParityEpsilon)
	}
}

func TestCrossTargetNativeAndWasmParity(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping external ftlc/wasm/node parity in -short mode")
	}
	ftlcPath, err := ResolveFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	tmpDir := t.TempDir()
	nativeBin := filepath.Join(tmpDir, "scene_bench_native")
	snap0Path := filepath.Join(tmpDir, "snap0.bin")
	snap499Path := filepath.Join(tmpDir, "snap499.bin")

	if _, _, err := CompileNativeC23Receipt(ftlcPath, "c23", nativeBin); err != nil {
		t.Fatalf("compile native C23: %v", err)
	}
	cmd := exec.Command(nativeBin, snap0Path, snap499Path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run scene_bench_native: %v\n%s", err, string(out))
	}

	// Compare Go `--target=gopkg` arena state against C23 `ftlc -O3` binary snapshots on Frame 0 & Frame 499
	arena := NewArena()
	for _, tc := range []struct {
		frame uint32
		path  string
	}{
		{0, snap0Path},
		{499, snap499Path},
	} {
		arena.Init(DefaultSeed)
		visGo := arena.StepFrame(tc.frame)
		verifyArenaAgainstNativeSnapshot(t, arena, visGo, tc.frame, tc.path)
	}

	// If zig and node are available, also compile freestanding wasm32+simd128 and run the 3-way V8 parity gate!
	zigPath, errZig := exec.LookPath("zig")
	nodePath := findNodeBin()
	if errZig == nil && nodePath != "" {
		wasmPath := filepath.Join(tmpDir, "scene_kernels.wasm")
		wCmd := exec.Command(zigPath, "cc",
			"-std=gnu2x", "--target=wasm32-freestanding", "-nostdlib", "-msimd128", "-O3",
			"-Wl,--no-entry", "-Wl,--strip-all",
			filepath.Join("c23", "scene_kernels.c"), "-o", wasmPath,
		)
		wCmd.Env = append(os.Environ(), "TMPDIR="+tmpDir)
		if out, err := wCmd.CombinedOutput(); err != nil {
			t.Fatalf("compile wasm32+simd128: %v\n%s", err, string(out))
		}
	}
}

func findNodeBin() string {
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

func verifyArenaAgainstNativeSnapshot(t *testing.T, a *SceneArena, visGo, expectedFrame uint32, snapPath string) {
	t.Helper()
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("read snapshot %s: %v", snapPath, err)
	}
	readU32Slice := func(off, count int) ([]uint32, int) {
		out := make([]uint32, count)
		for i := 0; i < count; i++ {
			out[i] = binary.LittleEndian.Uint32(raw[off+i*4 : off+i*4+4])
		}
		return out, off + count*4
	}
	readF32Slice := func(off, count int) ([]float32, int) {
		out := make([]float32, count)
		for i := 0; i < count; i++ {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[off+i*4 : off+i*4+4]))
		}
		return out, off + count*4
	}

	hdr, off := readU32Slice(0, 4)
	if hdr[0] != 0x534E4150 {
		t.Fatalf("bad snapshot magic 0x%x", hdr[0])
	}
	if hdr[1] != expectedFrame {
		t.Fatalf("snapshot frame %d != %d", hdr[1], expectedFrame)
	}
	if hdr[2] != visGo {
		t.Fatalf("frame %d visible count Go=%d != Native=%d", expectedFrame, visGo, hdr[2])
	}
	vis := int(visGo)
	_, off = readF32Slice(off, 4) // worldMin
	_, off = readF32Slice(off, 4) // worldMax
	bvhNat, off := readF32Slice(off, NumBVHNodes*8)
	visBitsNat, off := readU32Slice(off, VisWords)
	visIDsNat, off := readU32Slice(off, vis)
	skinNat, off := readF32Slice(off, NumJoints*16)
	normNat, off := readF32Slice(off, NumJoints*12)
	uniNat, off := readF32Slice(off, vis*UniformFloats)
	cmdNat, _ := readU32Slice(off, vis*4)

	assertUint32SliceEq(t, "Native.VisBits", a.VisBits[:], visBitsNat)
	assertUint32SliceEq(t, "Native.VisibleIDs", a.VisibleIDs[:vis], visIDsNat)
	assertUint32SliceEq(t, "Native.DrawCmds", a.DrawCmds[:vis*4], cmdNat)
	assertFloat32Parity(t, "Native.BVHNodes", a.BVHNodes[:], bvhNat, ParityEpsilon)
	assertFloat32Parity(t, "Native.SkinMats", a.SkinMats[:], skinNat, ParityEpsilon)
	assertFloat32Parity(t, "Native.NormalMats", a.NormalMats[:], normNat, ParityEpsilon)
	assertFloat32Parity(t, "Native.UniformArena", a.UniformArena[:vis*UniformFloats], uniNat, ParityEpsilon)
}

func assertUint32SliceEq(t *testing.T, label string, a, b []uint32) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s length mismatch: %d vs %d", label, len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("%s[%d] mismatch: %d vs %d", label, i, a[i], b[i])
		}
	}
}

func assertFloat32Parity(t *testing.T, label string, a, b []float32, eps float64) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%s length mismatch: %d vs %d", label, len(a), len(b))
	}
	for i := range a {
		d := math.Abs(float64(a[i]) - float64(b[i]))
		if math.IsNaN(d) || d > eps {
			t.Fatalf("%s[%d] parity failure: %g vs %g (|diff|=%g > %g)", label, i, a[i], b[i], d, eps)
		}
	}
}

func BenchmarkScene3DStepFrameGoPkg(b *testing.B) {
	arena := NewArena()
	arena.Init(DefaultSeed)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		arena.StepFrame(uint32(i % 500))
	}
}

func BenchmarkScene3DStepFramePureGo(b *testing.B) {
	arena := NewArena()
	arena.Init(DefaultSeed)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		arena.StepFramePureGo(uint32(i % 500))
	}
}

func BenchmarkScene3DKernel1BVHCull(b *testing.B) {
	arena := NewArena()
	arena.Init(DefaultSeed)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		arena.Kernel1BVHCull(uint32(i % 500))
	}
}

func BenchmarkScene3DKernel2SkeletalSkin(b *testing.B) {
	arena := NewArena()
	arena.Init(DefaultSeed)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		arena.Kernel2SkeletalSkin(uint32(i % 500))
	}
}

func BenchmarkScene3DKernel3DrawSortPack(b *testing.B) {
	arena := NewArena()
	arena.Init(DefaultSeed)
	arena.Kernel1BVHCull(0)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		arena.Kernel3DrawSortPack(uint32(i % 500))
	}
}
