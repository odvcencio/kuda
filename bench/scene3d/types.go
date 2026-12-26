// Package scene3d implements the GoSX 3D scene engine per-frame benchmark and
// differential parity suite (16,384 dynamic BVH instances + 16,384 skeletal
// joints + ~11,339 64-bit radix-sorted draw calls) across Kuda's backends:
//   - `--target=c23`   -> `ftlc -std=gnu23 -O3 -march=native --facts`
//   - `--target=wasm32` -> freestanding `wasm32 + simd128` (`0` imports, `0` V8 GCs)
//   - `--target=gopkg`  -> `CGO_ENABLED=0` dual-mode Go package (`NOSPLIT` Plan 9 `.s`
//                          wrapping `ftlc -O3` AVX2 leaf machine code + `-race` pure-Go twin)
package scene3d

import (
	_ "embed"
	"unsafe"

	"github.com/odvcencio/kuda/ir"
)

//go:embed scene3d.kd
var embeddedKudaSource string

// EmbeddedKudaSource returns the canonical `scene3d.kd` source file verified
// against `kuda/grammar` (`kuda.bin`).
func EmbeddedKudaSource() string {
	return embeddedKudaSource
}

const (
	NumInstances  = 16384
	NumBVHNodes   = 32768 // 1..16383 interior, 16384..32767 leaves
	VisWords      = 512   // 16384 / 32
	NumRigs       = 256
	BonesPerRig   = 64
	NumJoints     = 16384 // 256 * 64
	NumMaterials  = 64
	UniformFloats = 32 // 128-byte per-draw uniform slab
	DefaultSeed   = 0x474F5358
)

// SceneFrameStats matches `@wire(size = 48, align = 16) pub struct SceneFrameStats` in scene3d.kd.
type SceneFrameStats struct {
	VisibleCount     uint32
	PipelineSwitches uint32
	MaterialSwitches uint32
	Pad0             uint32
	WorldMin         [4]float32
	WorldMax         [4]float32
}

// BVHNode matches `@wire(size = 32, align = 16) pub struct BVHNode` in scene3d.kd & GoSX gpu-bvh-wgpu.ts.
type BVHNode struct {
	MinX  float32
	MinY  float32
	MinZ  float32
	Meta0 float32
	MaxX  float32
	MaxY  float32
	MaxZ  float32
	Meta1 float32
}

// DrawCmd matches `@wire(size = 16, align = 16) pub struct DrawCmd` in scene3d.kd.
type DrawCmd struct {
	InstanceID           uint32
	UniformByteOffset    uint32
	PipelineMaterialPack uint32
	BlendPass            uint32
}

// UniformSlab matches `@wire(size = 128, align = 16) pub struct UniformSlab` in scene3d.kd.
type UniformSlab struct {
	ModelMatrix    [16]float32
	NormalMatrix   [12]float32
	MaterialParams [4]float32
}

// Dot3BatchArgs matches `Dot3BatchArgs` in c23/gopkg_kernels.c (size = 56B on 64-bit).
type Dot3BatchArgs struct {
	Out   *float32
	X     *float32
	Y     *float32
	Z     *float32
	Count uintptr
	KX    float32
	KY    float32
	KZ    float32
	KW    float32
}

// NormalArgs matches `NormalArgs` in c23/gopkg_kernels.c (size = 32B on 64-bit).
type NormalArgs struct {
	NormalMats *float32
	SkinMats   *float32
	JointCount uintptr
	One        float32
	Zero       float32
}

// Bidirectional compile-time `@wire` / `@repr(c)` byte-layout identity proofs.
const (
	_ = uint(unsafe.Sizeof(SceneFrameStats{}) - 48)
	_ = uint(48 - unsafe.Sizeof(SceneFrameStats{}))
	_ = uint(unsafe.Offsetof(SceneFrameStats{}.WorldMin) - 16)
	_ = uint(16 - unsafe.Offsetof(SceneFrameStats{}.WorldMin))
	_ = uint(unsafe.Offsetof(SceneFrameStats{}.WorldMax) - 32)
	_ = uint(32 - unsafe.Offsetof(SceneFrameStats{}.WorldMax))

	_ = uint(unsafe.Sizeof(BVHNode{}) - 32)
	_ = uint(32 - unsafe.Sizeof(BVHNode{}))
	_ = uint(unsafe.Offsetof(BVHNode{}.MaxX) - 16)
	_ = uint(16 - unsafe.Offsetof(BVHNode{}.MaxX))

	_ = uint(unsafe.Sizeof(DrawCmd{}) - 16)
	_ = uint(16 - unsafe.Sizeof(DrawCmd{}))

	_ = uint(unsafe.Sizeof(UniformSlab{}) - 128)
	_ = uint(128 - unsafe.Sizeof(UniformSlab{}))
	_ = uint(unsafe.Offsetof(UniformSlab{}.NormalMatrix) - 64)
	_ = uint(64 - unsafe.Offsetof(UniformSlab{}.NormalMatrix))
	_ = uint(unsafe.Offsetof(UniformSlab{}.MaterialParams) - 112)
	_ = uint(112 - unsafe.Offsetof(UniformSlab{}.MaterialParams))
)

// SceneArena holds the complete zero-GC pre-allocated frame state for all 3 GoSX scene3d kernels.
type SceneArena struct {
	Stats SceneFrameStats

	MatRoughness [NumMaterials]float32
	MatMetalness [NumMaterials]float32
	MatOpacity   [NumMaterials]float32

	InstBaseX    [NumInstances]float32
	InstBaseY    [NumInstances]float32
	InstBaseZ    [NumInstances]float32
	InstHalfX    [NumInstances]float32
	InstHalfY    [NumInstances]float32
	InstHalfZ    [NumInstances]float32
	InstInvHX    [NumInstances]float32
	InstInvHY    [NumInstances]float32
	InstInvHZ    [NumInstances]float32
	InstPhase    [NumInstances]float32
	InstPass     [NumInstances]uint8
	InstPipeline [NumInstances]uint8
	InstMaterial [NumInstances]uint8
	InstMesh     [NumInstances]uint16

	CurCX       [NumInstances]float32
	CurCY       [NumInstances]float32
	CurCZ       [NumInstances]float32
	CurOsc      [NumInstances]float32
	LeafMinX    [NumInstances]float32
	LeafMinY    [NumInstances]float32
	LeafMinZ    [NumInstances]float32
	LeafMaxX    [NumInstances]float32
	LeafMaxY    [NumInstances]float32
	LeafMaxZ    [NumInstances]float32
	PlaneTmp    [NumInstances]float32
	FrustumMinD [NumInstances]float32
	InstDepth   [NumInstances]float32

	BVHNodes   [NumBVHNodes * 8]float32
	VisBits    [VisWords]uint32
	VisibleIDs [NumInstances]uint32

	BoneParent   [BonesPerRig]int32
	JointRestTX  [NumJoints]float32
	JointRestTY  [NumJoints]float32
	JointRestTZ  [NumJoints]float32
	JointFreq    [NumJoints]float32
	JointPhase   [NumJoints]float32
	RigRoots     [NumRigs * 16]float32
	InvBindMats  [NumJoints * 16]float32
	LocalMats    [NumJoints * 16]float32
	WorldScratch [BonesPerRig * 16]float32

	SkinMats   [NumJoints * 16]float32
	NormalMats [NumJoints * 12]float32

	SortKeysA    [NumInstances]uint64
	SortKeysB    [NumInstances]uint64
	RadixHist    [8][256]uint32
	UniformArena [NumInstances * UniformFloats]float32
	DrawCmds     [NumInstances * 4]uint32
}

// NewArena allocates a single reusable zero-GC SceneArena.
func NewArena() *SceneArena {
	return &SceneArena{}
}

// BuildIRModule constructs the frozen Kuda Typed MIR contract representation
// of the GoSX scene3d module, verifying all `@wire` struct sizes/offsets and
// attaching `@assert_fact(allocates == none)` and `@assert_fact(vectorized == true)`
// constraints verified against `ftlc --facts`.
func BuildIRModule() (*ir.Module, error) {
	mod := ir.NewModule("gosx::scene3d")
	mod.SourceFile = "bench/scene3d/scene3d.kd"
	mod.MemoryPages = 192 // 12 MiB linear-memory frame arena

	structs := []*ir.StructDef{
		{
			Name:      "SceneFrameStats",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  48,
			WireAlign: 16,
			Fields: []ir.FieldLayout{
				{Name: "visible_count", Pub: true, Type: ir.TyU32LE},
				{Name: "pipeline_switches", Pub: true, Type: ir.TyU32LE},
				{Name: "material_switches", Pub: true, Type: ir.TyU32LE},
				{Name: "pad0", Pub: true, Type: ir.TyU32LE},
				{Name: "world_min", Pub: true, Type: ir.ArrayOf(ir.TyF32, 4)},
				{Name: "world_max", Pub: true, Type: ir.ArrayOf(ir.TyF32, 4)},
			},
		},
		{
			Name:      "BVHNode",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  32,
			WireAlign: 16,
			Fields: []ir.FieldLayout{
				{Name: "min_x", Pub: true, Type: ir.TyF32},
				{Name: "min_y", Pub: true, Type: ir.TyF32},
				{Name: "min_z", Pub: true, Type: ir.TyF32},
				{Name: "meta0", Pub: true, Type: ir.TyF32},
				{Name: "max_x", Pub: true, Type: ir.TyF32},
				{Name: "max_y", Pub: true, Type: ir.TyF32},
				{Name: "max_z", Pub: true, Type: ir.TyF32},
				{Name: "meta1", Pub: true, Type: ir.TyF32},
			},
		},
		{
			Name:      "DrawCmd",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  16,
			WireAlign: 16,
			Fields: []ir.FieldLayout{
				{Name: "instance_id", Pub: true, Type: ir.TyU32LE},
				{Name: "uniform_byte_offset", Pub: true, Type: ir.TyU32LE},
				{Name: "pipeline_material_pack", Pub: true, Type: ir.TyU32LE},
				{Name: "blend_pass", Pub: true, Type: ir.TyU32LE},
			},
		},
		{
			Name:      "UniformSlab",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  128,
			WireAlign: 16,
			Fields: []ir.FieldLayout{
				{Name: "model_matrix", Pub: true, Type: ir.ArrayOf(ir.TyF32, 16)},
				{Name: "normal_matrix", Pub: true, Type: ir.ArrayOf(ir.TyF32, 12)},
				{Name: "material_params", Pub: true, Type: ir.ArrayOf(ir.TyF32, 4)},
			},
		},
	}

	stMap := make(map[string]*ir.StructDef, len(structs))
	for _, s := range structs {
		if err := s.ComputeLayout(8, stMap, nil); err != nil {
			return nil, err
		}
		stMap[s.Name] = s
		mod.Structs = append(mod.Structs, s)
	}

	targets := ir.TargetC23 | ir.TargetWasm32 | ir.TargetGoPkg
	noAlloc := ir.AssertFact{Field: "allocates", Op: "==", Value: "none"}
	vecTrue := ir.AssertFact{Field: "vectorized", Op: "==", Value: "true"}

	fnSpecs := []struct {
		name string
		pub  bool
		vec  bool
	}{
		{"scene_init", true, true},
		{"kernel1_bvh_cull", true, false},
		{"kernel2_skeletal_skin", true, false},
		{"kernel3_draw_sort_pack", true, true},
		{"bvh_update_leaves_soa", false, true},
		{"bvh_refit_hierarchy", false, false},
		{"bvh_frustum_eval_soa", false, true},
		{"skin_compose_local_trs", false, false},
		{"skin_hierarchy_and_invbind", false, false},
		{"skin_pack_normal_cofactors", false, false},
	}
	for _, sp := range fnSpecs {
		facts := []ir.AssertFact{noAlloc}
		if sp.vec {
			facts = append(facts, vecTrue)
		}
		mod.Funcs = append(mod.Funcs, &ir.Func{
			Name:        sp.name,
			Pub:         sp.pub,
			Targets:     targets,
			Ret:         ir.TyU32,
			AssertFacts: facts,
		})
	}
	return mod, nil
}
