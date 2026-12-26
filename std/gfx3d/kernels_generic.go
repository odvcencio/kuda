//go:build race || !amd64 || purego

package gfx3d

// BackendMode reports which dual-mode execution path is active at compile time.
func BackendMode() string {
	return "mir-purego"
}

func (a *SceneArena) Kernel1BVHCull(frameIdx uint32) uint32 {
	return a.Kernel1BVHCullPureGo(frameIdx)
}

func (a *SceneArena) Kernel2SkeletalSkin(frameIdx uint32) {
	a.Kernel2SkeletalSkinPureGo(frameIdx)
}

func (a *SceneArena) Kernel3DrawSortPack(frameIdx uint32) uint32 {
	return a.Kernel3DrawSortPackPureGo(frameIdx)
}

func (a *SceneArena) StepFrame(frameIdx uint32) uint32 {
	return a.StepFramePureGo(frameIdx)
}
