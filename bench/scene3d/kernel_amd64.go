//go:build amd64 && !race && !purego

package scene3d

// BackendMode reports which dual-mode `--target=gopkg` path is active.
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

// Kernel1BVHCull executes Kernel 1 accelerating the 32,767-node BVH refit, 6-plane
// Gribb-Hartmann frustum signed-extent evaluation, and camera-depth pass via
// `NOSPLIT` Plan 9 `.s` wrapping `ftlc -O3` 256-bit AVX2 machine code.
func (a *SceneArena) Kernel1BVHCull(frameIdx uint32) uint32 {
	t := float32(frameIdx) * 0.016666668
	s1, c1 := gosxSinf(t*1.70), gosxCosf(t*1.70)
	s2, c2 := gosxSinf(t*2.30), gosxCosf(t*2.30)

	var planes, absPlanes [24]float32
	var viewRow2 [4]float32
	buildCameraVPAndPlanes(frameIdx, &planes, &absPlanes, &viewRow2)
	a.updateLeavesSoAPureGo(s1, c1, s2, c2)

	// 128-bit SIMD bottom-up BVH hierarchy refit (32,767 nodes)
	bvhRefitAsm(&a.BVHNodes[0], NumInstances)

	// 256-bit AVX2 8-wide 6-plane frustum culling across 16,384 dynamic AABBs
	for p := 0; p < 6; p++ {
		po := p * 4
		centerArgs := Dot3BatchArgs{
			Out:   &a.PlaneTmp[0],
			X:     &a.CurCX[0],
			Y:     &a.CurCY[0],
			Z:     &a.CurCZ[0],
			Count: NumInstances,
			KX:    planes[po+0],
			KY:    planes[po+1],
			KZ:    planes[po+2],
			KW:    planes[po+3],
		}
		dot3AffineAsm(&centerArgs)

		extArgs := Dot3BatchArgs{
			Out:   &a.PlaneTmp[0],
			X:     &a.InstHalfX[0],
			Y:     &a.InstHalfY[0],
			Z:     &a.InstHalfZ[0],
			Count: NumInstances,
			KX:    absPlanes[po+0],
			KY:    absPlanes[po+1],
			KZ:    absPlanes[po+2],
		}
		isFirst := uintptr(0)
		if p == 0 {
			isFirst = 1
		}
		addDot3MinAsm(&extArgs, &a.FrustumMinD[0], isFirst)
	}

	// 256-bit AVX2 camera-space depth evaluation: depth = -(r2 . c + r2w)
	depthArgs := Dot3BatchArgs{
		Out:   &a.InstDepth[0],
		X:     &a.CurCX[0],
		Y:     &a.CurCY[0],
		Z:     &a.CurCZ[0],
		Count: NumInstances,
		KX:    -viewRow2[0],
		KY:    -viewRow2[1],
		KZ:    -viewRow2[2],
		KW:    -viewRow2[3],
	}
	dot3AffineAsm(&depthArgs)

	return a.compactVisibleBitset()
}

// Kernel2SkeletalSkin executes Kernel 2 accelerating all 32,768 parent-child &
// inverse-bind `mat4x4` multiplies and all 16,384 `3x4` cofactor normal matrices
// via `NOSPLIT` Plan 9 `.s` `ftlc -O3` SIMD machine code.
func (a *SceneArena) Kernel2SkeletalSkin(frameIdx uint32) {
	t := float32(frameIdx) * 0.016666668
	sAnim, cAnim := gosxSinf(t*2.10), gosxCosf(t*2.10)
	a.composeLocalTRSPureGo(sAnim, cAnim)

	for r := 0; r < NumRigs; r++ {
		baseJ := r * BonesPerRig * 16
		rig64Asm(
			&a.WorldScratch[0],
			&a.SkinMats[baseJ],
			&a.RigRoots[r*16],
			&a.LocalMats[baseJ],
			&a.InvBindMats[baseJ],
			&a.BoneParent[0],
		)
	}

	nrmArgs := NormalArgs{
		NormalMats: &a.NormalMats[0],
		SkinMats:   &a.SkinMats[0],
		JointCount: NumJoints,
		One:        1.0,
		Zero:       0.0,
	}
	skinNormalsAsm(&nrmArgs)
}

func (a *SceneArena) Kernel3DrawSortPack(frameIdx uint32) uint32 {
	return a.Kernel3DrawSortPackPureGo(frameIdx)
}

func (a *SceneArena) StepFrame(frameIdx uint32) uint32 {
	a.Kernel1BVHCull(frameIdx)
	a.Kernel2SkeletalSkin(frameIdx)
	return a.Kernel3DrawSortPack(frameIdx)
}
