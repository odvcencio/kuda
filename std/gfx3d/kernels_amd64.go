//go:build amd64 && !race && !purego

package gfx3d

// BackendMode reports which dual-mode execution path is active at compile time.
func BackendMode() string {
	return "ftlc-amd64-plan9-asm"
}

//go:noescape
func bvhRefitAsm(nodes *float32, numInstances uintptr)

//go:noescape
func dot3AffineAsm(args *Dot3BatchArgs)

//go:noescape
func addDot3MinAsm(args *Dot3BatchArgs, minAcc *float32, isFirst uintptr)

//go:noescape
func rig64Asm(world, rigSkins, rigRoot, rigLocals, rigIBMs *float32, parents *int32)

//go:noescape
func skinNormalsAsm(args *NormalArgs)

// Kernel1BVHCull accelerates 32,767-node BVH refit, 6-plane Gribb-Hartmann frustum culling,
// and depth computation via NOSPLIT Plan 9 .s wrapping ftlc -O3 256-bit AVX2 leaf code.
func (a *SceneArena) Kernel1BVHCull(frameIdx uint32) uint32 {
	t := float32(frameIdx) * 0.016666668
	var planes, absPlanes [24]float32
	var viewRow2 [4]float32
	buildCameraVPAndPlanes(frameIdx, &planes, &absPlanes, &viewRow2)
	a.updateLeavesSoA(gosxSinf(t*1.70), gosxCosf(t*1.70), gosxSinf(t*2.30), gosxCosf(t*2.30))

	bvhRefitAsm(&a.BVHNodes[0], NumInstances)
	for p := 0; p < 6; p++ {
		po := p * 4
		cArgs := Dot3BatchArgs{
			Out: &a.PlaneTmp[0], X: &a.CurCX[0], Y: &a.CurCY[0], Z: &a.CurCZ[0],
			Count: NumInstances, KX: planes[po+0], KY: planes[po+1], KZ: planes[po+2], KW: planes[po+3],
		}
		dot3AffineAsm(&cArgs)
		eArgs := Dot3BatchArgs{
			Out: &a.PlaneTmp[0], X: &a.InstHalfX[0], Y: &a.InstHalfY[0], Z: &a.InstHalfZ[0],
			Count: NumInstances, KX: absPlanes[po+0], KY: absPlanes[po+1], KZ: absPlanes[po+2],
		}
		isFirst := uintptr(0)
		if p == 0 {
			isFirst = 1
		}
		addDot3MinAsm(&eArgs, &a.FrustumMinD[0], isFirst)
	}
	dArgs := Dot3BatchArgs{
		Out: &a.InstDepth[0], X: &a.CurCX[0], Y: &a.CurCY[0], Z: &a.CurCZ[0],
		Count: NumInstances, KX: -viewRow2[0], KY: -viewRow2[1], KZ: -viewRow2[2], KW: -viewRow2[3],
	}
	dot3AffineAsm(&dArgs)
	return a.compactVisibleBitset()
}

// Kernel2SkeletalSkin accelerates 32,768 mat4x4 multiplies and 16,384 cofactor normal packs
// via NOSPLIT Plan 9 .s wrapping ftlc -O3 SIMD leaf code.
func (a *SceneArena) Kernel2SkeletalSkin(frameIdx uint32) {
	t := float32(frameIdx) * 0.016666668
	a.composeLocalTRS(gosxSinf(t*2.10), gosxCosf(t*2.10))
	for r := 0; r < NumRigs; r++ {
		baseJ := r * BonesPerRig * 16
		rig64Asm(&a.WorldScratch[0], &a.SkinMats[baseJ], &a.RigRoots[r*16], &a.LocalMats[baseJ], &a.InvBindMats[baseJ], &a.BoneParent[0])
	}
	nArgs := NormalArgs{NormalMats: &a.NormalMats[0], SkinMats: &a.SkinMats[0], JointCount: NumJoints, One: 1.0, Zero: 0.0}
	skinNormalsAsm(&nArgs)
}

func (a *SceneArena) Kernel3DrawSortPack(frameIdx uint32) uint32 {
	return a.Kernel3DrawSortPackPureGo(frameIdx)
}

func (a *SceneArena) StepFrame(frameIdx uint32) uint32 {
	a.Kernel1BVHCull(frameIdx)
	a.Kernel2SkeletalSkin(frameIdx)
	return a.Kernel3DrawSortPack(frameIdx)
}
