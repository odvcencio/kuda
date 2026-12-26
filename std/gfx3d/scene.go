package gfx3d

import "fmt"

// SceneGraph is a flat, arena-indexed (zero-pointer-chase) hierarchy of 3D nodes.
type SceneNode struct {
	Name   string
	Parent int32 // -1 for root
	Local  Transform
	World  Mat4f
	MeshID uint16
	MatID  uint16
}

// SceneGraph manages flat topological nodes with zero per-frame allocations.
type SceneGraph struct {
	Nodes []SceneNode
}

// AddNode appends a node whose parent index must precede it (or be -1 for a root).
func (sg *SceneGraph) AddNode(name string, parent int32, local Transform, meshID, matID uint16) (int32, error) {
	if parent < -1 || int(parent) >= len(sg.Nodes) {
		return -1, fmt.Errorf("gfx3d: node %q invalid parent index %d", name, parent)
	}
	id := int32(len(sg.Nodes))
	sg.Nodes = append(sg.Nodes, SceneNode{
		Name:   name,
		Parent: parent,
		Local:  local,
		World:  IdentityMat4(),
		MeshID: meshID,
		MatID:  matID,
	})
	return id, nil
}

// UpdateWorldMatrices propagates local TRS transforms to World matrices in topological order.
func (sg *SceneGraph) UpdateWorldMatrices() {
	for i := range sg.Nodes {
		local := sg.Nodes[i].Local.ToMat4()
		p := sg.Nodes[i].Parent
		if p < 0 {
			sg.Nodes[i].World = local
		} else {
			sg.Nodes[i].World = sg.Nodes[p].World.Mul(local)
		}
	}
}

// Frame-engine constants matching c23/scene_kernels.h and bench/scene3d.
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

// SceneArena holds the complete pre-allocated zero-GC state for the 3-stage frame pipeline:
//  1. BVH Refit & 6-plane Gribb-Hartmann frustum culling (16,384 dynamic instances)
//  2. Skeletal hierarchy & inverse-bind skinning + normal cofactors (256 x 64 = 16,384 joints)
//  3. 64-bit LSD radix-sorted draw plan & 128B uniform arena packing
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

// NewArena allocates a reusable zero-GC SceneArena.
func NewArena() *SceneArena {
	return &SceneArena{}
}
